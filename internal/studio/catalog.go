// Package studio provides the local-only interactive App Server console.
package studio

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

//go:generate go run ./generate -schema $STUDIO_SCHEMA
//go:embed protocol.json.gz
var compressed []byte

type obj = map[string]any
type operation struct {
	Description string
	Params      any
}
type collection struct {
	Definitions obj
	Methods     map[string]operation
}
type catalog map[string]collection

const (
	client = "ClientRequest"
	server = "ServerRequest"
	notice = "ServerNotification"
)

func load() (catalog, error) {
	r, e := gzip.NewReader(bytes.NewReader(compressed))
	if e != nil {
		return nil, e
	}
	defer r.Close()
	var cat catalog
	e = json.NewDecoder(r).Decode(&cat)
	return cat, e
}
func as(v any) obj      { d, _ := v.(obj); return d }
func str(v any) string  { s, _ := v.(string); return s }
func array(v any) []any { a, _ := v.([]any); return a }
func contains(a []any, k string) bool {
	for _, v := range a {
		if str(v) == k {
			return true
		}
	}
	return false
}
func keys[T any](m map[string]T) []string {
	a := make([]string, 0, len(m))
	for k := range m {
		a = append(a, k)
	}
	sort.Strings(a)
	return a
}
func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }
func ref(d obj) string      { return strings.TrimPrefix(str(d["$ref"]), "#/definitions/") }
func (c collection) resolve(v any) obj {
	d := as(v)
	for i := 0; i < 8; i++ {
		if k := ref(d); k != "" {
			d = as(c.Definitions[k])
			continue
		}
		if a := array(d["allOf"]); len(a) == 1 {
			d = as(a[0])
			continue
		}
		break
	}
	return d
}
func variants(d obj) []any {
	for _, k := range []string{"oneOf", "anyOf"} {
		if a := array(d[k]); len(a) > 0 {
			return a
		}
	}
	return nil
}
func typeName(v any) string {
	d := as(v)
	if k := ref(d); k != "" {
		return k
	}
	if e := array(d["enum"]); len(e) > 0 {
		return jsonText(e)
	}
	if a := variants(d); len(a) > 0 {
		var names []string
		for _, item := range a {
			names = append(names, typeName(item))
		}
		return strings.Join(names, " | ")
	}
	if items, ok := d["items"]; ok {
		return "list of " + typeName(items)
	}
	if t := str(d["type"]); t != "" {
		return t
	}
	if d["type"] != nil {
		return jsonText(d["type"])
	}
	if d["allOf"] != nil {
		return typeName(array(d["allOf"])[0])
	}
	return "JSON"
}
func (c collection) sample(v any, n int) any {
	if n > 7 {
		return nil
	}
	d := c.resolve(v)
	if a := variants(d); len(a) > 0 {
		return c.sample(a[0], n+1)
	}
	if a := array(d["enum"]); len(a) > 0 {
		return a[0]
	}
	if def, ok := d["default"]; ok {
		return def
	}
	t := str(d["type"])
	if a := array(d["type"]); len(a) > 0 {
		t = str(a[0])
	}
	switch t {
	case "null":
		return nil
	case "object":
		r := obj{}
		for _, k := range array(d["required"]) {
			name := str(k)
			r[name] = c.sample(as(d["properties"])[name], n+1)
			if r[name] == "" {
				r[name] = "<" + name + ">"
			}
		}
		return r
	case "array":
		return []any{c.sample(d["items"], n+1)}
	case "boolean":
		return false
	case "number", "integer":
		if d["minimum"] != nil {
			return d["minimum"]
		}
		return 1
	default:
		return ""
	}
}
func (c collection) fields(v any) string {
	d := c.resolve(v)
	var out strings.Builder
	if a := variants(d); len(a) > 0 {
		for _, x := range a {
			fmt.Fprintf(&out, "  %s\n%s", typeName(x), c.fields(x))
		}
		return out.String()
	}
	for _, k := range keys(as(d["properties"])) {
		p := as(d["properties"])[k]
		need := "optional"
		if contains(array(d["required"]), k) {
			need = "required"
		}
		desc := strings.Fields(str(as(p)["description"]))
		if len(desc) > 24 {
			desc = append(desc[:24], "…")
		}
		fmt.Fprintf(&out, "  %-22s %-9s %-20s %s\n", k, need, typeName(p), strings.Join(desc, " "))
	}
	return out.String()
}
func (s *session) describe(name string) {
	for _, kind := range []string{client, server, notice} {
		c := s.cat[kind]
		if m, ok := c.Methods[name]; ok {
			d := c.resolve(m.Params)
			desc := m.Description
			if desc == "" {
				desc = str(d["description"])
			}
			s.say("%s   %s   %s\n%s\n", name, kind, typeName(m.Params), clean(desc))
			if name == "account/login/start" {
				s.say("  type  required  chatgptDeviceCode  (interactive device sign-in only)\n")
			} else {
				s.say("%s", clean(c.fields(m.Params)))
			}
			if kind == client {
				if why := reserved[name]; why != "" {
					s.say("  %s\n", why)
					return
				}
				v := c.sample(m.Params, 0)
				if name == "account/login/start" {
					v = obj{"type": "chatgptDeviceCode"}
				}
				if name == "turn/start" {
					v = obj{"threadId": "<threadId>", "input": []any{obj{"type": "text", "text": "<prompt>"}}}
				}
				s.say("  %s   call %s %s\n", mode(name), name, jsonText(v))
			}
			return
		}
		if d, ok := c.Definitions[name]; ok {
			s.say("%s   %s\n%s\n%s", kind, typeName(d), clean(str(as(d)["description"])), clean(c.fields(d)))
			return
		}
	}
	s.say("No matching method or type. Try find <word>.\n")
}
func (s *session) palette(kind, filter string) {
	last := ""
	for _, name := range keys(s.cat[kind].Methods) {
		if !strings.Contains(strings.ToLower(name), strings.ToLower(filter)) {
			continue
		}
		group, _, _ := strings.Cut(name, "/")
		if group != last {
			s.say("\n%s\n", group)
			last = group
		}
		if kind == client {
			s.say("  %-11s %s\n", mode(name), name)
		} else {
			s.say("  %s\n", name)
		}
	}
	if last == "" {
		s.say("No matches.\n")
	}
}
