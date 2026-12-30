package codex

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEvidenceFile(t *testing.T, workspace, key, raw string) string {
	t.Helper()
	dir := filepath.Join(workspace, ".dayguild-evidence", key, fmt.Sprintf("%x", sha256.Sum256([]byte(raw))))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEvidenceManifest(t *testing.T) {
	const key = "DEMO-123"
	dir := canonicalTempDir(t)
	exact := "{}" + strings.Repeat(" ", (1<<20)-2)
	if digest, err := evidenceDigest(key, testEvidenceFile(t, dir, key, exact)); err != nil || digest != fmt.Sprintf("%x", sha256.Sum256([]byte(exact))) {
		t.Fatal("expected SHA-256 of exact file bytes", err)
	}
	for _, invalid := range []string{"", "null", "[]", "true", "1", `"text"`, `{} {}`, "{", "{\"x\":\"\xff\"}", exact + " "} {
		if _, err := evidenceDigest(key, testEvidenceFile(t, dir, key, invalid)); err == nil {
			t.Error("accepted invalid or oversized manifest")
		}
	}
	path := testEvidenceFile(t, dir, key, "{}")
	if _, err := evidenceDigest("OTHER-1", path); err == nil {
		t.Fatal("accepted mismatched key directory")
	}
	digest := filepath.Base(filepath.Dir(path))
	for _, bad := range []string{
		filepath.Join(dir, key, digest, "manifest.json"),
		filepath.Join(dir, ".dayguild-evidence", key, digest, "other.json"),
		filepath.Join(dir, ".dayguild-evidence", key, strings.ToUpper(digest), "manifest.json"),
		filepath.Join(dir, ".dayguild-evidence", key, digest[:15], "manifest.json"),
	} {
		if err := os.MkdirAll(filepath.Dir(bad), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bad, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := evidenceDigest(key, bad); err == nil {
			t.Error("accepted invalid evidence layout")
		}
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := evidenceDigest(key, path); err == nil {
		t.Fatal("accepted changed manifest")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := evidenceDigest(key, path); err == nil {
		t.Fatal("accepted a directory")
	}
}

func TestEvidenceRejectsSymlinks(t *testing.T) {
	for _, directory := range []bool{false, true} {
		const key = "A-1"
		path := testEvidenceFile(t, canonicalTempDir(t), key, "{}")
		link := path
		if directory {
			link = filepath.Dir(path)
		}
		if err := os.Rename(link, link+".real"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link+".real", link); err != nil {
			t.Skip("symlinks unavailable")
		}
		if _, err := evidenceDigest(key, path); err == nil {
			t.Fatal("accepted symlink")
		}
	}
}

func TestVerifyEvidenceGatesAndReplies(t *testing.T) {
	ctx := context.Background()
	w := Worker{URL: "https://example.test/", Mode: "byos", State: canonicalTempDir(t), Token: "worker.private",
		Execution: Execution{Mode: "auto_review", Root: canonicalTempDir(t), Autonomy: true, Parallel: 1}}
	if _, err := ensureInstallationID(w.State); err != nil {
		t.Fatal(err)
	}
	key := "A" + strings.Repeat("_", 30) + "-12345678901234"
	path := testEvidenceFile(t, w.Execution.Root, key, "{}")
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = mockHTTP(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid request reached the gateway")
		return nil, nil
	})
	for _, setup := range []func(*Worker){
		func(v *Worker) { v.Mode = "byok" },
		func(v *Worker) { v.Execution = Execution{} },
		func(v *Worker) { v.Execution.Autonomy = false },
		func(v *Worker) { v.Execution.Parallel = MaxParallelism + 1 },
		func(v *Worker) { v.State = canonicalTempDir(t) },
		func(v *Worker) { v.Token = "" },
		func(v *Worker) { v.URL = "http://example.test" },
		func(v *Worker) { v.URL = "https://example.test/private" },
		func(v *Worker) { v.URL = "https://private@example.test" },
	} {
		invalid := w
		setup(&invalid)
		if _, err := invalid.VerifyEvidence(ctx, key, 1, path); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("failed to reject invalid configuration safely")
		}
	}
	for _, bad := range []string{"DEMO", "demo-1", "_KEY-1", "2-1", "A--1", "A-12x", "Z" + key, key + "5"} {
		if _, err := w.VerifyEvidence(ctx, bad, 1, testEvidenceFile(t, w.Execution.Root, bad, "{}")); err == nil {
			t.Fatal("invalid issue key")
		}
	}
	if _, err := w.VerifyEvidence(ctx, key, 0, path); err == nil {
		t.Fatal("invalid record version")
	}
	for _, test := range []struct {
		status     int
		body, want string
	}{
		{200, `{"state":"queued"}`, "queued"},
		{200, `{"state":"running"}`, "running"},
		{200, `{"state":"done"}`, "done"},
		{200, `{"state":"private"}`, ""},
		{200, `{"state":"queued"}{}`, ""},
		{200, `{"state":"queued"}` + strings.Repeat(" ", 4096), ""},
		{204, "", ""},
		{307, "", ""},
		{401, "private", ""},
		{403, "private", ""},
		{409, "private", ""},
		{500, "private", ""},
		{0, "private", ""},
	} {
		calls := 0
		http.DefaultTransport = mockHTTP(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != "https://example.test/guild/worker/evidence" || calls != 1 {
				t.Fatal("unexpected redirect or retry")
			}
			if test.status == 0 {
				return nil, errors.New(test.body)
			}
			headers := http.Header{"Location": {"https://other.example.test/"}}
			return &http.Response{StatusCode: test.status, Header: headers, Body: io.NopCloser(strings.NewReader(test.body))}, nil
		})
		state, err := w.VerifyEvidence(ctx, key, 1, path)
		if calls != 1 || state != test.want || (err == nil) != (test.want != "") || err != nil && strings.Contains(err.Error(), "private") {
			t.Fatalf("unexpected handling of status %d", test.status)
		}
	}
}
