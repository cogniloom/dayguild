package studio

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var reserved = map[string]string{
	"initialize":                         "Managed by Studio at startup.",
	"thread/shellCommand":                "This method is unsandboxed. Use sandboxed command/exec.",
	"thread/approveGuardianDeniedAction": "Guardian decisions cannot be overridden here.",
}
var reads = map[string]bool{}

func init() {
	for _, k := range strings.Fields("thread/list thread/read thread/goal/get thread/attachment/list thread/attachmentOwner/list thread/loaded/list thread/turns/list thread/items/list threadSection/list skills/list hooks/list plugin/list plugin/installed plugin/read plugin/skill/read plugin/share/list app/list app/read app/installed fs/getMetadata fs/readDirectory model/list modelProvider/list modelProvider/capabilities/read account/read account/gatewayOAuth/read account/securitySetup/read account/rateLimits/read account/usage/read account/workspaceMessages/read experimentalFeature/list permissionProfile/list mcpServerStatus/list windowsSandbox/readiness config/read configRequirements/read externalAgentConfig/import/readHistories fuzzyFileSearch") {
		reads[k] = true
	}
}
func mode(name string) string {
	if reserved[name] != "" {
		return "managed"
	}
	if reads[name] {
		return "inspect"
	}
	return "confirm"
}

var secretKey = regexp.MustCompile("(?i)(api.?key|access.?key|authorization|credential|password|secret|private.?key|auth.?token|refresh.?token|access.?token|id.?token|bearer|cookie|headers|encrypted|raw.?reason|chain.?of.?thought|authjson)")
var secretText = regexp.MustCompile("(?i)(sk-[a-z0-9_-]{8,}|(?:api.?key|access.?token|refresh.?token|client.?secret|authorization|password)[\\x22' :\\t=]+[^\\s]+|bearer[ \\t]+[^\\s]+|eyJ[a-z0-9_-]+\\.[a-z0-9_-]+\\.[a-z0-9_-]+|-----BEGIN [^-]+PRIVATE KEY-----|https?://[^/\\s]+@[^\\s]+|https?://[^\\s?]+\\?[^\\s]+)")
var privatePath = regexp.MustCompile("(?i)(^|/)(\\.env[^/]*|auth\\.json|credentials?[^/]*|\\.git|\\.codex|\\.ssh|\\.aws|\\.gnupg|\\.netrc|id_rsa|[^/]+\\.(pem|key|p12))(/|$)")

func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, text)
}
func redacted(v any) any {
	switch x := v.(type) {
	case obj:
		typ := strings.ToLower(str(x["type"]))
		if strings.Contains(typ, "reasoning") || strings.Contains(typ, "chainofthought") {
			return "[private item]"
		}
		d := obj{}
		for k, val := range x {
			low := strings.ToLower(k)
			if secretKey.MatchString(k) || strings.Contains(low, "reasoning") || strings.Contains(low, "base64") || low == "env" || low == "token" || low == "auth" || low == "usercode" || low == "raw" || low == "loginid" || low == "environment" || low == "layers" {
				continue
			}
			d[clean(k)] = redacted(val)
		}
		return d
	case []any:
		a := make([]any, len(x))
		for i, y := range x {
			a[i] = redacted(y)
		}
		return a
	case string:
		return secretText.ReplaceAllString(clean(x), "[redacted]")
	default:
		return v
	}
}
func blocked(v any) bool {
	switch a := v.(type) {
	case obj:
		for k, v := range a {
			if secretKey.MatchString(k) || strings.EqualFold(k, "token") || strings.EqualFold(k, "env") || strings.EqualFold(k, "reasoning") || blocked(v) {
				return true
			}
		}
	case []any:
		for _, v := range a {
			if blocked(v) {
				return true
			}
		}
	case string:
		return secretText.MatchString(a) || a != clean(a) || strings.Contains(strings.ToLower(a), "reasoning_content") || strings.EqualFold(a, "reasoning")
	}
	return false
}

var unsafeInput = errors.New("request includes sensitive, private or unsupported input")

func inside(root, path string) bool {
	r, e := filepath.Rel(root, path)
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator))
}
func (s *session) path(raw string, write bool) (string, error) {
	if raw == "" || raw != clean(raw) || !validPath(raw) {
		return "", unsafeInput
	}
	name := raw
	if !filepath.IsAbs(name) {
		name = filepath.Join(s.dir, name)
	}
	name = filepath.Clean(name)
	relative, err := filepath.Rel(s.dir, name)
	if err != nil || !filepath.IsLocal(relative) || privatePath.MatchString(filepath.ToSlash(name)) || write && (relative == "." || !s.edit) {
		return "", errors.New("choose a path inside the selected project, with project-write for edits")
	}
	// Start from the selected directory even if the request changed its case.
	name = s.dir
	if relative != "." {
		for _, part := range strings.Split(relative, string(os.PathSeparator)) {
			name = filepath.Join(name, part)
			if unsafeComponent(name) {
				return "", unsafeInput
			}
		}
	}
	return name, nil
}
func (s *session) check(name string, v any) error {
	m, ok := s.cat[client].Methods[name]
	if !ok {
		return errors.New("unknown stable method")
	}
	if reserved[name] != "" {
		return errors.New(reserved[name])
	}
	c := s.cat[client]
	d := c.resolve(m.Params)
	if v == nil {
		if str(d["type"]) == "null" {
			return nil
		}
		for _, x := range variants(d) {
			if str(as(x)["type"]) == "null" {
				return nil
			}
		}
		return errors.New("expected JSON object")
	}
	p := as(v)
	if p == nil || blocked(p) {
		return unsafeInput
	}
	if name == "account/login/start" {
		if len(p) != 1 || p["type"] != "chatgptDeviceCode" {
			return errors.New("use login for interactive device authentication")
		}
		return nil
	}
	if a := variants(d); len(a) > 0 {
		d = c.resolve(a[0])
	}
	props := as(d["properties"])
	if str(d["type"]) == "null" {
		return errors.New("this method takes null")
	}
	for k := range p {
		if _, ok := props[k]; !ok {
			return errors.New("unknown field, see help " + name)
		}
	}
	for _, f := range array(d["required"]) {
		if _, ok := p[str(f)]; !ok {
			return fmt.Errorf("required field %s", str(f))
		}
	}
	for _, k := range []string{"config", "sandbox", "sandboxPolicy", "approvalPolicy", "approvalsReviewer", "filePath", "env", "clientRegistration", "toolOutput", "turnTrigger", "disableOutputCap", "disableTimeout"} {
		if _, ok := p[k]; ok {
			return errors.New("policy or environment override unavailable")
		}
	}
	if name == "thread/inject_items" {
		for _, item := range array(p["items"]) {
			x := as(item)
			if x["type"] != "message" || x["role"] != "user" {
				return unsafeInput
			}
		}
	}
	if name == "config/value/write" || name == "config/batchWrite" {
		changes := []any{p}
		if name == "config/batchWrite" {
			changes = array(p["edits"])
		}
		for _, change := range changes {
			switch str(as(change)["keyPath"]) {
			case "model", "model_reasoning_effort", "personality", "service_tier", "verbosity":
			default:
				return errors.New("only model, effort, personality, service tier and verbosity preferences are editable")
			}
		}
	}
	if name == "experimentalFeature/enablement/set" {
		for _, enabled := range as(p["enablement"]) {
			if enabled != false {
				return errors.New("experimental features may only be disabled in stable mode")
			}
		}
	}
	if name == "externalAgentConfig/detect" {
		p["includeHome"] = false
	}
	if strings.HasPrefix(name, "feedback/") && (p["includeLogs"] == true || len(array(p["extraLogFiles"])) > 0) {
		return errors.New("logs and extra files are excluded from feedback")
	}
	if name == "feedback/upload" || name == "feedback/save" {
		p["includeLogs"] = false
	}
	if name == "fs/copy" && p["recursive"] == true {
		return errors.New("copy individual files only")
	}
	for _, k := range []string{"path", "sourcePath", "destinationPath", "savePath", "marketplacePath", "pluginPath", "cwd"} {
		if p[k] == nil || k == "cwd" && name == "thread/list" && array(p[k]) != nil {
			continue
		}
		write := k == "destinationPath" || k == "savePath" || k == "path" && (name == "fs/remove" || name == "fs/createDirectory" || name == "fs/writeFile")
		clean, e := s.path(str(p[k]), write)
		if e != nil {
			return e
		}
		p[k] = clean
	}
	for _, k := range []string{"cwd", "cwds", "roots", "extraRoots"} {
		for i, val := range array(p[k]) {
			path, e := s.path(str(val), false)
			if e != nil {
				return e
			}
			array(p[k])[i] = path
		}
	}
	if _, ok := props["cwds"]; ok && p["cwds"] == nil {
		p["cwds"] = []any{s.dir}
	}
	if _, ok := props["cwd"]; ok && p["cwd"] == nil && name != "thread/list" {
		p["cwd"] = s.dir
	}
	for _, item := range array(p["input"]) {
		x := as(item)
		if x["path"] != nil && str(x["type"]) != "mention" {
			path, e := s.path(str(x["path"]), false)
			if e != nil {
				return e
			}
			x["path"] = path
		}
	}
	if _, ok := props["approvalPolicy"]; ok {
		p["approvalPolicy"] = "on-request"
	}
	if _, ok := props["sandbox"]; ok {
		p["sandbox"] = "read-only"
		if s.edit {
			p["sandbox"] = "workspace-write"
		}
	}
	if _, ok := props["sandboxPolicy"]; ok {
		policy := obj{"type": "readOnly", "networkAccess": false}
		if s.edit {
			policy = obj{"type": "workspaceWrite", "networkAccess": false, "writableRoots": []string{s.dir}, "excludeSlashTmp": true, "excludeTmpdirEnvVar": true}
		}
		p["sandboxPolicy"] = policy
	}
	if name == "command/exec" && p["tty"] == true {
		return errors.New("terminal passthrough is disabled")
	}
	for _, k := range []string{"deltaBase64", "dataBase64"} {
		if p[k] != nil {
			b, e := base64.StdEncoding.DecodeString(str(p[k]))
			if e != nil || blocked(string(b)) {
				return unsafeInput
			}
		}
	}
	return nil
}
