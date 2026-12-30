package core

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskFilesPermissionsAndRollback(t *testing.T) {
	s, b, other, p, policy := accessFixture(t)
	r := rec(t, s, b, "Review", 1)
	hidden := rec(t, s, other, "Private", 1)
	u := TaskUpload{Token: "abcdef0123456789", Name: "Review notes – 01.txt", Data: "aGVsbG8="}
	read := TaskRead{r.ID, u.Token}
	reject(t, s, admin, "records.save", TaskSave{*r, []TaskUpload{u}}, 400)
	r.Description = "Legacy\n**Review** [[asset:" + u.Token + "]]"
	reject(t, s, admin, "records.save", r, 400)
	saved := as(t, s, admin, "records.save", TaskSave{*r, []TaskUpload{u}}).(*Record)
	reject(t, s, admin, "records.save", r, 409)
	hidden.Description = r.Description
	as(t, s, admin, "records.save", TaskSave{*hidden, []TaskUpload{u}})
	reject(t, s, p, "records.get", TaskRead{hidden.ID, u.Token}, 404)
	check := func() {
		result := as(t, s, p, "records.get", read).(map[string]any)
		if result["data"] != u.Data || !strings.Contains(string(mustJSON(result["files"])), u.Name) {
			t.Fatal("missing file")
		}
	}
	check()
	changed := *saved
	changed.Description = "[[asset:1111111111111111]]"
	bad := u
	bad.Token = "1111111111111111"
	bad.Alt = "Broken image"
	reject(t, s, admin, "records.save", TaskSave{changed, []TaskUpload{bad}}, 400)
	check()
	policy.FieldRules = []FieldRule{{ID: "read-only-description", Name: "Read-only description", Kind: "record", BaseID: b.ID, UserID: p.ID, Field: "description", Effect: "deny", Actions: []string{"write"}}}
	policy = savePolicy(t, s, policy)
	reject(t, s, p, "records.save", TaskSave{*saved, []TaskUpload{u}}, 403)
	check()
	policy.FieldRules = []FieldRule{{ID: "hide-description", Name: "Hidden description", Kind: "record", BaseID: b.ID, UserID: p.ID, Field: "description", Effect: "deny", Actions: []string{"read"}}}
	policy = savePolicy(t, s, policy)
	reject(t, s, p, "records.get", read, 404)
	if as(t, s, p, "records.get", TaskRead{ID: r.ID}).(map[string]any)["files"] != nil {
		t.Fatal("metadata leak")
	}
	policy.FieldRules = nil
	policy.Grants = nil
	savePolicy(t, s, policy)
	reject(t, s, p, "records.get", read, 404)
	saved.Description = "Legacy"
	as(t, s, admin, "records.save", saved)
	reject(t, s, admin, "records.get", read, 404)
	if err := s.Store.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query("SELECT token FROM task_files WHERE record=?", r.ID)
		if len(rows) != 0 {
			t.Fatal("orphaned upload")
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTaskFilesReload(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Reload", 1)
	r.Description = "  *literal* <img onerror=alert()>\nlegacy\n"
	r = call(t, s, "records.save", r).(*Record)
	before := r.Description
	r.Title = "Unrelated edit"
	r = call(t, s, "records.save", r).(*Record)
	if r.Description != before {
		t.Fatal("legacy text changed")
	}
	files := []TaskUpload{{Token: "fedcba9876543210", Name: "Review notes – 01.txt", Data: "aGVsbG8="}}
	if dir := os.Getenv("TASK_TEST_FIXTURES"); dir != "" {
		for i, color := range []string{"red", "green", "blue"} {
			files = append(files, TaskUpload{Token: fmt.Sprintf("%016x", i), Name: "synthetic-" + color + ".png", Alt: color + " gradient"})
		}
		for i, f := range files {
			raw, err := os.ReadFile(filepath.Join(dir, f.Name))
			if err != nil {
				t.Fatal(err)
			}
			files[i].Data = base64.StdEncoding.EncodeToString(raw)
		}
	}
	for _, f := range files {
		r.Description += "[[asset:" + f.Token + "]]"
	}
	req := TaskSave{*r, files}
	const key = "tracked-attachments-0001"
	saved := tracked(t, s, admin, key, "records.save", req)
	if saved.Replayed || !tracked(t, s, admin, key, "records.save", req).Replayed {
		t.Fatal("receipt replay")
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	if err := s.Store.Backup(path); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restored := &Service{Store: reopened}
	for i, f := range files {
		result := as(t, restored, admin, "records.get", TaskRead{r.ID, f.Token}).(map[string]any)
		meta := result["files"].([]sqlite.Row)[i]
		if result["data"] != f.Data || meta["alt"] != f.Alt || meta["name"] != f.Name || meta["token"] != f.Token {
			t.Fatal("restored file mismatch")
		}
	}
	t.Logf("verified %d synthetic files after database reopen", len(files))
}

func TestTaskFilesLegacyMarkers(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Existing notes", 1)
	// Model literal references persisted before task files existed.
	r.Description = strings.Repeat("Documentation: [[asset:0000000000000001]]\n", 16)
	raw := mustJSON(r)
	if err := s.Store.db.With(func(c *sqlite.Conn) error {
		return c.Exec("UPDATE entities SET json=? WHERE kind='record' AND id=?", string(raw), r.ID)
	}); err != nil {
		t.Fatal(err)
	}
	s.Store.docs["record"][r.ID] = raw
	r.Title = "Existing notes updated"
	saved := call(t, s, "records.save", r).(*Record)
	if saved.Description != r.Description {
		t.Fatal("legacy description changed")
	}
	reject(t, s, admin, "records.get", TaskRead{r.ID, "0000000000000001"}, 404)
	u := TaskUpload{Token: "1111111111111111", Name: "Notes.pdf", Data: "YQ=="}
	saved.Description += "[[asset:" + u.Token + "]]"
	saved = call(t, s, "records.save", TaskSave{*saved, []TaskUpload{u}}).(*Record)
	saved.Description += "[[asset:2222222222222222]]"
	reject(t, s, admin, "records.save", saved, 400)
}

func TestTaskFilesRetainedLimits(t *testing.T) {
	for _, test := range []string{"bytes", "pixels", "repeated"} {
		t.Run(test, func(t *testing.T) {
			s, b := setup(t)
			r := rec(t, s, b, "Files", 1)
			first := TaskUpload{Token: "0000000000000001", Name: "first.txt", Data: "YQ=="}
			switch test {
			case "bytes":
				first.Data = base64.StdEncoding.EncodeToString(make([]byte, 1<<19+1))
			case "pixels":
				var buf bytes.Buffer
				if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2500, 2500))); err != nil {
					t.Fatal(err)
				}
				first.Name, first.Alt, first.Data = "a.png", "Blank square", base64.StdEncoding.EncodeToString(buf.Bytes())
			}
			r.Description = "[[asset:" + first.Token + "]]"
			r = call(t, s, "records.save", TaskSave{*r, []TaskUpload{first}}).(*Record)
			if test == "repeated" {
				r.Description += r.Description
				reject(t, s, admin, "records.save", r, 400)
				return
			}
			second := first
			second.Token = "0000000000000002"
			ref := "[[asset:" + second.Token + "]]"
			r.Description += ref
			reject(t, s, admin, "records.save", TaskSave{*r, []TaskUpload{second}}, 400)
			if got := call(t, s, "records.get", TaskRead{r.ID, first.Token}).(map[string]any)["data"]; got != first.Data {
				t.Fatal("rejecting an oversized task removed an existing file")
			}
			// A replacement releases the removed file's quota in the same commit.
			r.Description = ref
			call(t, s, "records.save", TaskSave{*r, []TaskUpload{second}})
			reject(t, s, admin, "records.get", TaskRead{r.ID, first.Token}, 404)
		})
	}
}

func TestTaskFilesShareProjectQuota(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Upload", 1)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.put(SharedEntityKind, &SharedItem{BaseID: b.ID, Kind: "assetRevision", Payload: mustJSON(map[string]int{"size": SharedMaxBaseAssetBytes - 1})})
	}); err != nil {
		t.Fatal(err)
	}
	u := TaskUpload{Token: "bbbbbbbbbbbbbbbb", Name: "one.txt", Data: "YWI="}
	r.Description = "[[asset:" + u.Token + "]]"
	reject(t, s, admin, "records.save", TaskSave{*r, []TaskUpload{u}}, 400)
	u.Data = "YQ=="
	r = call(t, s, "records.save", TaskSave{*r, []TaskUpload{u}}).(*Record)
	s.SecurityKey = make([]byte, 32)
	doc := call(t, s, "assets.save", SharedWriteInput{BaseID: b.ID, Payload: mustJSON(map[string]string{"title": "Notes", "kind": "document"})}).(SharedView)
	rev := SharedWriteInput{BaseID: b.ID, ParentID: doc.ID, Version: doc.Version, Content: "A", Payload: mustJSON(map[string]string{})}
	reject(t, s, admin, "assets.revise", rev, 400)
	r.Description = ""
	call(t, s, "records.save", r)
	call(t, s, "assets.revise", rev)
}

func TestTaskFilesEscapedStorage(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Escaped reference", 1)
	u := TaskUpload{Token: "bbbbbbbbbbbbbbbb", Name: "one.txt", Data: "YQ=="}
	r.Description = "[[asset:" + u.Token + "]]"
	r = call(t, s, "records.save", TaskSave{*r, []TaskUpload{u}}).(*Record)
	// Model an older JSON serializer escaping a character in a file marker.
	raw := bytes.ReplaceAll(mustJSON(r), []byte("[["), []byte(`\u005b\u005b`))
	if err := s.Store.db.With(func(c *sqlite.Conn) error {
		return c.Exec("UPDATE entities SET json=? WHERE kind='record' AND id=?", string(raw), r.ID)
	}); err != nil {
		t.Fatal(err)
	}
	s.Store.docs["record"][r.ID] = raw
	r.Description = "No attachments"
	call(t, s, "records.save", r)
	if err := s.Store.db.With(func(c *sqlite.Conn) error {
		rows, err := c.Query("SELECT token FROM task_files WHERE record=?", r.ID)
		if len(rows) != 0 {
			t.Fatal("orphaned escaped attachment")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
