package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestExecutionVerifyUsesOnlyCurrentPairing(t *testing.T) {
	testEvidenceSubmission(t, "verify", "evidence", "{\n  \"notes\": \"private test material\"\n}\n")
}

func TestExecutionSupplyUsesOnlyCurrentPairing(t *testing.T) {
	raw := fmt.Sprintf(`{"issue":"TEST_1-012","recordVersion":9223372036854775807,"revision":"%s","sha256":{"source/directory/private.go":"%s"}}`,
		strings.Repeat("a", 40), strings.Repeat("b", 64))
	testEvidenceSubmission(t, "supply", "supply", raw)
}

func testEvidenceSubmission(t *testing.T, action, route, raw string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "LocalAppData", "PATH"} {
		t.Setenv(k, home)
	}
	for _, k := range []string{"MODE", "PROJECT_ID", "PROJECT_PATH", "PROJECT_FILES"} {
		t.Setenv("DAYGUILD_"+k, "")
	}
	root, err := profileRoot()
	if err != nil {
		t.Fatal(err)
	}
	// No local CLI, service, network or live profile is needed to submit.
	for _, label := range []string{"previous", "current"} {
		if _, err := store(root, "https://"+label+".test", "worker."+label); err != nil {
			t.Fatal(err)
		}
	}
	w, err := load(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := configureExecution(&w, []string{"approve-for-me", "2"}); err != nil {
		t.Fatal(err)
	}
	workspace, err := w.ProjectDirectory("project")
	if err != nil {
		t.Fatal(err)
	}
	const key = "TEST_1-012"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	name := filepath.Join(".dayguild-evidence", key, digest, "manifest.json")
	if err := os.MkdirAll(filepath.Join(workspace, filepath.Dir(name)), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	if err := os.WriteFile(name, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	const installation = "1234567890abcdef1234567890abcdef"
	calls := 0
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = roundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "POST" || req.URL.String() != "https://current.test/guild/worker/"+route ||
			req.Header.Get("Authorization") != "Bearer worker.current" || req.Header.Get("Content-Type") != "application/json" ||
			req.Header.Get("X-Dayguild-Installation") != installation || req.Header.Get("X-Dayguild-Connect-Version") != codex.ConnectVersion() ||
			req.Header.Get("X-Dayguild-Platform") != codex.ConnectPlatform || req.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("unexpected evidence request")
		}
		defer req.Body.Close()
		body, err := io.ReadAll(req.Body)
		want := map[string]string{"key": `"` + key + `"`, "version": "9223372036854775807", "digest": `"` + digest + `"`}
		var got map[string]json.RawMessage
		if err != nil || json.Unmarshal(body, &got) != nil || len(got) != len(want) {
			t.Fatal("unexpected evidence payload")
		}
		for k, v := range want {
			if string(got[k]) != v {
				t.Fatal("wrong value for", k)
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"state":"queued"}`))}, nil
	})
	submit := func(args ...string) error {
		return run(context.Background(), append([]string{"execution", action}, args...))
	}
	if submit(key, "9223372036854775807", name) == nil || calls != 0 {
		t.Fatal("verification implicitly created an installation")
	}
	if err := os.Mkdir(w.State, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.State, ".dayguild-installation"), []byte(installation), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string][32]byte {
		files := map[string][32]byte{}
		if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			files[path] = sha256.Sum256(data)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return files
	}
	before := snapshot()
	for _, args := range [][]string{{}, {key, "1"}, {key, "1", name, "extra"}, {key, "-1", name}, {key, "0", name}, {key, "1.5", name}, {key, "9223372036854775808", name}} {
		if submit(args...) == nil || calls != 0 {
			t.Fatal("accepted invalid verification arguments")
		}
	}
	if err := submit(key, "9223372036854775807", name); err != nil || calls != 1 {
		t.Fatal("expected exactly one verification request", err)
	}
	if !maps.Equal(before, snapshot()) {
		t.Fatal("verification changed the local profile")
	}
	if err := configureExecution(&w, []string{"autonomy", "off"}); err != nil {
		t.Fatal(err)
	}
	if submit(key, "9223372036854775807", name) == nil || calls != 1 {
		t.Fatal("verification ignored disabled autonomy")
	}
}
