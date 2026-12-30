package httpapi

import (
	"bytes"
	"encoding/base64"
	"github.com/cogniloom/dayguild/internal/core"
	"image"
	"image/png"
	"testing"
)

func TestMCPTaskFiles(t *testing.T) {
	s, token := fixture(t)
	call := func(op string, input any) map[string]any {
		result := sharedMCP(t, s, token, op, input)
		if result["isError"] != false {
			t.Fatal(result["structuredContent"])
		}
		return result["structuredContent"].(map[string]any)["data"].(map[string]any)
	}
	base := call("bases.create", map[string]string{"name": "Design", "kind": "project", "prefix": "DES"})["id"].(string)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	u := core.TaskUpload{Token: "1234567890abcdef", Name: "Current capture.png", Alt: "Synthetic square", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}
	r := core.Record{BaseID: base, Kind: "task", Status: "backlog", Priority: "normal", Title: "Review", Description: "**Review** [[asset:" + u.Token + "]]"}
	id := call("records.save", core.TaskSave{Record: r, Uploads: []core.TaskUpload{u}})["id"].(string)
	meta := call("records.get", core.TaskRead{ID: id})
	file := meta["files"].([]any)[0].(map[string]any)
	if meta["data"] != nil || file["media"] != "image/png" || file["alt"] != u.Alt || file["name"] != u.Name {
		t.Fatal("metadata mismatch")
	}
	got := call("records.get", core.TaskRead{ID: id, File: u.Token})
	if got["data"] != u.Data || got["record"].(map[string]any)["description"] != r.Description {
		t.Fatal("file mismatch")
	}
}
