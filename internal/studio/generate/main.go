// Command generate compacts the three stable App Server schemas without network access.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	source := flag.String("schema", "", "directory containing pinned generated schemas")
	out := flag.String("out", "protocol.json.gz", "manifest output")
	flag.Parse()
	if *source == "" {
		panic("specify -schema")
	}
	all := map[string]any{}
	for _, name := range []string{"ClientRequest", "ServerRequest", "ServerNotification"} {
		data, err := os.ReadFile(filepath.Join(*source, name+".json"))
		if err != nil {
			panic(err)
		}
		var source struct {
			Definitions map[string]any
			OneOf       []struct {
				Description string
				Properties  struct {
					Method struct{ Enum []string }
					Params any
				}
			}
		}
		if err = json.Unmarshal(data, &source); err != nil {
			panic(err)
		}
		methods := map[string]any{}
		for _, m := range source.OneOf {
			if len(m.Properties.Method.Enum) != 1 {
				panic("unexpected method")
			}
			key := m.Properties.Method.Enum[0]
			if _, exists := methods[key]; exists {
				panic("duplicate method")
			}
			methods[key] = map[string]any{"params": m.Properties.Params, "description": m.Description}
		}
		all[name] = map[string]any{"definitions": source.Definitions, "methods": methods}
		fmt.Println(name, len(methods))
	}
	data, err := json.Marshal(all)
	if err != nil {
		panic(err)
	}
	var b bytes.Buffer
	writer := gzip.NewWriter(&b)
	if _, err = writer.Write(data); err != nil {
		panic(err)
	}
	if err = writer.Close(); err != nil {
		panic(err)
	}
	if err = os.WriteFile(*out, b.Bytes(), 0644); err != nil {
		panic(err)
	}
}
