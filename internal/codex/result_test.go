package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const resultTestOrigin = "https://project.example.workers.dev"

func resultFixture(t *testing.T) (*Worker, Job, *os.Root) {
	t.Helper()
	w := catalogWorker(t)
	label := "owner/project"
	j := Job{ID: "job", Lease: "lease", Kind: "task", ProjectID: "project", RecordID: "record", ExecutionAllowed: true, PublishResults: true, WorkspaceSourceID: w.sourceID(label, w.Execution.Sources[label])}
	w.catalogReady = true
	w.managed = map[string]string{j.ProjectID: j.WorkspaceSourceID}
	p, err := NewResultPublisher(resultTestOrigin, "", false)
	if err != nil {
		t.Fatal(err)
	}
	w.Execution.Publishers = map[string]ResultPublisher{j.ProjectID: p}
	w.client = &http.Client{Transport: mockHTTP(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected network activity")
		return nil, errTransfer
	})}
	root, err := os.OpenRoot(canonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return w, j, root
}

func TestResultExportRequiresBothGrants(t *testing.T) {
	w, j, root := resultFixture(t)
	if !w.exportAllowed(j) || w.ValidateExecution() != nil {
		t.Fatal("expected eligible managed task")
	}
	for _, change := range []func(*Job){
		func(j *Job) { j.Kind = "chat" }, func(j *Job) { j.PublishResults = false }, func(j *Job) { j.ProjectID = "different" }, func(j *Job) { j.ReviewOnly = true },
		func(j *Job) { j.WorkspaceSourceID = "" }, func(j *Job) { j.ExecutionAllowed = false }, func(j *Job) { j.RecordID = "" },
	} {
		other := j
		change(&other)
		if w.exportAllowed(other) {
			t.Fatal("ineligible task may export")
		}
	}
	ctx := context.Background()
	if queued, err := w.queueExport(ctx, j, "", root); queued || err != nil {
		t.Fatal("no manifest must stay silent")
	}
	for _, bad := range []string{"http://project.example.workers.dev", "https://secret@project.example.workers.dev", resultTestOrigin + "?url=http://any", resultTestOrigin + "/path", "https://app.dayguild.com", resultTestOrigin + ":8443", resultTestOrigin + ".invalid"} {
		if _, err := NewResultPublisher(bad, "", false); err == nil {
			t.Error("allowed storage origin", bad)
		}
	}
	w.Mode = "byok"
	if w.exportAllowed(j) {
		t.Fatal("hosted worker may export")
	}
	w.Mode = "byos"
	delete(w.Execution.Publishers, j.ProjectID)
	if w.exportAllowed(j) {
		t.Fatal("claim enrolled this computer")
	}
}

func resultWrite(t *testing.T, root *os.Root, name string, body []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root.Name(), name), body, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestResultRejectsUndeclaredOrUnsafeFiles(t *testing.T) {
	w, j, root := resultFixture(t)
	ctx := context.Background()
	resultWrite(t, root, "preview.png", []byte("PK\x03\x04not an image"))
	resultWrite(t, root, "source.zip", []byte("PK\x03\x04private"))
	resultWrite(t, root, "source.diff", []byte("source"))
	resultWrite(t, root, "large.png", []byte("\x89PNG\r\n\x1a\n"))
	if err := os.Truncate(filepath.Join(root.Name(), "large.png"), maxResultFile+1); err != nil {
		t.Skip("requires sparse files")
	}
	outside := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(outside, []byte("\x89PNG\r\n\x1a\nimage"), 0600); err != nil {
		t.Fatal(err)
	}
	os.Symlink(outside, filepath.Join(root.Name(), "link.png"))
	os.Link(outside, filepath.Join(root.Name(), "hard.png"))
	for _, file := range []string{
		`{"kind":"image","name":"../photo.png"}`, `{"kind":"image","name":"archive:photo.png"}`, `{"kind":"image","name":"link.png"}`,
		`{"kind":"image","name":"hard.png"}`, `{"kind":"source","name":"source.zip"}`, `{"kind":"diff","name":"source.diff"}`,
		`{"kind":"image","name":"preview.png"}`, `{"kind":"image","name":"large.png"}`, `{"kind":"build","name":"source.zip","verified":true}`,
		`{"kind":"source","name":"source.zip","url":"https://example.test"}`,
	} {
		resultWrite(t, root, "manifest.json", []byte(`{"title":"Test","files":[`+file+`]}`))
		if queued, err := w.queueExport(ctx, j, "", root); queued || err != errExport {
			t.Errorf("accepted %s", file)
		}
	}
	p := w.Execution.Publishers[j.ProjectID]
	p.Source = true
	valid := exportRequest{ResultManifest: ResultManifest{Title: "Source", Files: []ResultFile{{Name: "source.zip", Kind: "source"}}}}
	if !validExport(valid, p) {
		t.Fatal("source opt-in ignored")
	}
	valid.Files = append(valid.Files, ResultFile{Name: "SOURCE.zip", Kind: "source"})
	if validExport(valid, p) {
		t.Fatal("duplicate case-insensitive name")
	}
	// Reader must stay bound to the initial directory even if its path moves.
	if runtime.GOOS != "windows" {
		old := root.Name()
		if err := os.Rename(old, old+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(outside), old); err != nil {
			t.Fatal(err)
		}
		if file, _, err := openResult(root, "photo.png", 1024); err == nil {
			file.Close()
			t.Fatal("substituted export root")
		}
	}
}

func resultReply(status int, v any) (*http.Response, error) {
	body, _ := json.Marshal(v)
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}, nil
}

func TestResultResumePartsAndLostReceipts(t *testing.T) {
	w, j, root := resultFixture(t)
	ctx := context.Background()
	preview := []byte("\x89PNG\r\n\x1a\nfixture")
	sound := make([]byte, resultPartSize+12)
	copy(sound, "RIFF----WAVE")
	copy(sound[resultPartSize:], "last-section")
	resultWrite(t, root, "preview.png", preview)
	resultWrite(t, root, "take.wav", sound)
	resultWrite(t, root, "not-listed.txt", []byte("private file"))
	resultWrite(t, root, "manifest.json", []byte(`{"title":"Preview","files":[{"name":"preview.png","kind":"image"},{"name":"take.wav","kind":"audio"}],"changes":[{"path":"Content/Scene.umap","status":"modified"}]}`))
	var reserve, starts, finish, small, creates, part1, part2, complete int
	signed := func(tag string) string { return resultTestOrigin + "/v1/file?t=" + tag + "." + strings.Repeat("a", 64) }
	w.client.Transport = mockHTTP(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		if r.URL.Host == "example.test" {
			if r.Header.Get("Authorization") != "Bearer "+w.Token || r.Header.Get("X-Dayguild-Installation") != w.installationID || r.URL.Path != "/guild/worker/results" || r.Method != "POST" {
				t.Fatal("wrong control route or authorization")
			}
			var req struct {
				Op, ID, Lease, Ticket string
				Manifest              ResultManifest
				Receipts              []string
			}
			if json.Unmarshal(raw, &req) != nil || strings.Contains(string(raw), "last-section") || strings.Contains(string(raw), root.Name()) || bytes.Contains(raw, preview) {
				t.Fatal("file or path sent to Dayguild")
			}
			if req.Op != "reserve" && (req.Ticket != "ticket" || req.Lease != "") {
				t.Fatal("lease persisted or ticket missing")
			}
			switch req.Op {
			case "reserve":
				if req.ID != j.ID || req.Lease != j.Lease {
					t.Fatal("wrong lease")
				}
				reserve++
				return resultReply(200, object{"ticket": "ticket"})
			case "start":
				starts++
				if len(req.Manifest.Files) != 2 || req.Manifest.Files[1].SHA256 != fmt.Sprintf("%x", sha256.Sum256(sound)) || req.Manifest.Files[1].Size != int64(len(sound)) || len(req.Manifest.Changes) != 1 {
					t.Fatal("wrong frozen manifest")
				}
				return resultReply(200, object{"urls": []string{signed("small"), signed("large")}})
			case "finish":
				finish++
				if strings.Join(req.Receipts, " ") != "one two" {
					t.Fatal("out-of-order receipts")
				}
				if finish == 1 {
					return resultReply(425, object{})
				}
				return resultReply(200, object{"ok": true})
			default:
				t.Fatalf("unexpected control operation: %s", req.Op)
			}
		}
		if r.URL.Host != "project.example.workers.dev" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Dayguild-Installation") != "" {
			t.Fatal("wrong destination or worker metadata forwarded")
		}
		query := r.URL.Query()
		switch query.Get("action") {
		case "status":
			if r.Method != "POST" {
				t.Fatal("status method")
			}
			if complete > 0 {
				return resultReply(200, object{"receipt": "two"})
			}
			return resultReply(200, object{"receipt": ""})
		case "":
			if r.Method != "PUT" || !bytes.Equal(raw, preview) {
				t.Fatal("stale or different image")
			}
			small++
			return resultReply(200, object{"receipt": "one"})
		case "create":
			creates++
			return resultReply(200, object{"uploadId": "private+upload/1"})
		case "part":
			if query.Get("uploadId") != "private+upload/1" || r.Method != "PUT" {
				t.Fatal("invalid part request")
			}
			switch query.Get("partNumber") {
			case "1":
				part1++
				if !bytes.Equal(raw, sound[:resultPartSize]) {
					t.Fatal("wrong first chunk")
				}
				return resultReply(200, object{"etag": "first"})
			case "2":
				part2++
				if !bytes.Equal(raw, sound[resultPartSize:]) {
					t.Fatal("wrong last chunk")
				}
				if part2 == 1 {
					return resultReply(503, object{})
				}
				return resultReply(200, object{"etag": strings.Repeat("x", 171)})
			}
		case "complete":
			complete++
			if string(raw) != `{"parts":[{"partNumber":1,"etag":"first"},{"partNumber":2,"etag":"`+strings.Repeat("x", 171)+`"}]}` {
				t.Fatal("wrong multipart receipt list")
			}
			// Remote object exists but the reply was lost.
			return resultReply(502, object{})
		}
		t.Fatal("unrecognized gateway request")
		return nil, errTransfer
	})
	if ok, err := w.queueExport(ctx, j, "", root); !ok || err != nil {
		t.Fatalf("queue: %v", err)
	}
	resultWrite(t, root, "preview.png", []byte("replaced after reservation"))
	dirs, _ := filepath.Glob(filepath.Join(w.State, "review-*"))
	if len(dirs) != 1 {
		t.Fatal("expected private queue entry")
	}
	for i := 0; i < 4; i++ {
		fresh := *w
		err := fresh.resumeExport(ctx, dirs[0])
		if i < 3 {
			if err != errTransfer {
				t.Fatalf("expected retry %d: %v", i, err)
			}
			saved, _ := os.ReadFile(filepath.Join(dirs[0], "queue.json"))
			if len(saved) == 0 || bytes.Contains(saved, []byte("workers.dev")) || bytes.Contains(saved, []byte("lease")) {
				t.Fatal("missing journal or URL/lease persisted")
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if reserve != 1 || starts != 3 || small != 1 || creates != 1 || part1 != 1 || part2 != 2 || complete != 1 || finish != 2 {
		t.Fatalf("unexpected replay %d %d %d %d %d %d %d %d", reserve, starts, small, creates, part1, part2, complete, finish)
	}
	if _, err := os.Stat(dirs[0]); !os.IsNotExist(err) {
		t.Fatal("finished bytes retained")
	}
}

func TestResultURLPinAndNoRedirect(t *testing.T) {
	w, j, root := resultFixture(t)
	ctx := context.Background()
	p := w.Execution.Publishers[j.ProjectID]
	q := resultQueue{Manifest: ResultManifest{Files: []ResultFile{{Name: "pic.png", Kind: "image"}}}}
	suffix := "/v1/file?t=opaque." + strings.Repeat("b", 64)
	for _, link := range []string{resultTestOrigin + ".invalid" + suffix, resultTestOrigin + suffix + "&redirect=1", resultTestOrigin + "@invalid.example" + suffix, resultTestOrigin + "/other", "http://project.example.workers.dev" + suffix} {
		w.client.Transport = mockHTTP(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "example.test" {
				t.Fatal("contacted unapproved host")
			}
			return resultReply(200, object{"urls": []string{link}})
		})
		if w.transferResult(ctx, "", root, p, &q) != errRejected {
			t.Fatal("accepted foreign upload destination")
		}
	}
	w.client.Transport = mockHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "project.example.workers.dev" {
			t.Fatal("followed redirect")
		}
		redirect, _ := resultReply(307, object{})
		redirect.Header.Set("Location", "https://invalid.example/")
		return redirect, nil
	})
	if _, err := w.storageCall(ctx, resultTestOrigin+suffix, "", "", 0, []byte("file")); err == nil {
		t.Fatal("redirect treated as successful")
	}
}

func TestResultRevocationPreventsPackaging(t *testing.T) {
	w, j, root := resultFixture(t)
	p := w.Execution.Publishers[j.ProjectID]
	q := resultQueue{Grant: p.Grant, Project: j.ProjectID, Ticket: "ticket", Created: time.Now().Unix(), Build: true}
	dir := filepath.Join(w.State, "review-1")
	if os.Mkdir(dir, 0700) != nil || q.save(dir) != nil {
		t.Fatal("private queue setup")
	}
	delete(w.Execution.Publishers, j.ProjectID)
	var failed int
	w.client.Transport = mockHTTP(func(r *http.Request) (*http.Response, error) {
		var input struct{ Op string }
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Op != "fail" {
			t.Fatal("revocation allowed processing")
		}
		failed++
		return resultReply(200, object{"ok": true})
	})
	if w.resumeExport(context.Background(), dir) != nil || failed != 1 {
		t.Fatal("expected clean cancellation")
	}
	if _, err := root.Lstat("build.zip"); !os.IsNotExist(err) {
		t.Fatal("unexpected build")
	}
}

func TestResultPinnedPackager(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test fixture")
	}
	t.Setenv("DAYGUILD_SECRET", "never-inherit")
	ctx := context.Background()
	script := filepath.Join(canonicalTempDir(t), "packager")
	payload := []byte("PK\x03\x04test build")
	contents := fmt.Sprintf(`#!/bin/sh
set -eu
test -z "${%s:-}"
test "$#" -eq 2
printf 'PK\003\004test build' > "$2/build.zip"
printf '{"snapshot":"%%s","sha256":"%x","launched":true,"platform":"Linux","tests":"Fixture launch","engine":"UE"}' "$1" > "$2/verified.json"
`, "DAYGUILD_SECRET", sha256.Sum256(payload))
	if err := os.WriteFile(script, []byte(contents), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := NewResultPublisher(resultTestOrigin, script, false)
	if err != nil {
		t.Fatal(err)
	}
	q := resultQueue{Manifest: ResultManifest{Snapshot: strings.Repeat("a", 40)}}
	if err := q.packageBuild(ctx, canonicalTempDir(t), p); err != nil || len(q.Manifest.Files) != 1 || !q.Manifest.Files[0].Verified || q.Manifest.Tests != "Fixture launch" {
		t.Fatalf("trusted launch: %v", err)
	}
	if err := os.WriteFile(script, []byte(strings.Replace(contents, "true", "false", 1)), 0700); err != nil {
		t.Fatal(err)
	}
	if q.packageBuild(ctx, canonicalTempDir(t), p) == nil {
		t.Fatal("changed packager ran")
	}
	p, err = NewResultPublisher(resultTestOrigin, script, false)
	if err != nil || q.packageBuild(ctx, canonicalTempDir(t), p) == nil {
		t.Fatal("unlaunched build accepted")
	}
}

// Exercise the example with real Git and a stand-in for UAT. This validates
// the packaging contract, not engine compatibility or an actual game.
func TestResultUnrealExample(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux example")
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("Python 3.11+ required")
	}
	ctx := context.Background()
	_, _, repo := isolationFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "ExampleGame.uproject"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkoutGit(ctx, repo, "add", "ExampleGame.uproject"); err != nil {
		t.Fatal(err)
	}
	if _, err := checkoutGit(ctx, repo, "-c", "user.name=Tester", "-c", "user.email=test@example.test", "commit", "-m", "fixture"); err != nil {
		t.Fatal(err)
	}
	commit, err := checkoutGit(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	approved := canonicalTempDir(t)
	if err := os.Rename(repo, filepath.Join(approved, commit)); err != nil {
		t.Fatal(err)
	}
	volume, engine := canonicalTempDir(t), canonicalTempDir(t)
	batch := filepath.Join(engine, "Engine", "Build", "BatchFiles")
	if err := os.MkdirAll(batch, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(engine, "Engine", "Build", "Build.version"), []byte(`{"MajorVersion":5,"MinorVersion":0,"PatchVersion":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	stub := `#!/bin/sh
set -eu
stage=$(printf '%s\n' "$@" | sed -n 's/^-archivedirectory=//p')
test -n "$stage"
test -f ExampleGame.uproject
mkdir -p "$stage/Linux"
cat > "$stage/Linux/ExampleGame.sh" <<'GAME'
#!/bin/sh
log=$(printf '%s\n' "$@" | sed -n 's/^-abslog=//p')
printf 'LogLoad: Took 1s to LoadMap\n' > "$log"
GAME
chmod +x "$stage/Linux/ExampleGame.sh"
`
	uat := filepath.Join(batch, "RunUAT.sh")
	if err := os.WriteFile(uat, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../../scripts/package-unreal-linux.py")
	if err != nil {
		t.Fatal(err)
	}
	configured := strings.NewReplacer("/srv/review/approved", approved, "/srv/review/builds", volume, "/opt/UnrealEngine", engine).Replace(string(example))
	script := filepath.Join(canonicalTempDir(t), "packager")
	if err := os.WriteFile(script, []byte(configured), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := NewResultPublisher(resultTestOrigin, script, false)
	if err != nil {
		t.Fatal(err)
	}
	q := resultQueue{Manifest: ResultManifest{Snapshot: commit}}
	if err := q.packageBuild(ctx, canonicalTempDir(t), p); err != nil || len(q.Manifest.Files) != 1 || !q.Manifest.Files[0].Verified || q.Manifest.Platform != "Linux Development" {
		t.Fatalf("fixture launch: %v", err)
	}
	if err := os.WriteFile(uat, []byte(strings.ReplaceAll(stub, "LoadMap", "Failed")), 0700); err != nil {
		t.Fatal(err)
	}
	if q.packageBuild(ctx, canonicalTempDir(t), p) == nil {
		t.Fatal("missing launch marker accepted")
	}
	q.Manifest.Snapshot = strings.Repeat("a", 40)
	if q.packageBuild(ctx, canonicalTempDir(t), p) == nil {
		t.Fatal("unapproved revision accepted")
	}
}

func TestResultFromSuccessfulManagedTurn(t *testing.T) {
	w, j, _ := resultFixture(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w.Executable = exe
	j.Prompt = "Prepare review image"
	work := filepath.Join(w.State, "work")
	if os.Mkdir(work, 0700) != nil || os.WriteFile(filepath.Join(work, "scenario"), []byte("review-export"), 0600) != nil {
		t.Fatal("fixture setup")
	}
	var reservation int
	w.client.Transport = mockHTTP(func(r *http.Request) (*http.Response, error) {
		var input struct{ Op, ID, Lease string }
		if r.URL.Path != "/guild/worker/results" || json.NewDecoder(r.Body).Decode(&input) != nil || input.Op != "reserve" || input.ID != j.ID || input.Lease != j.Lease {
			t.Fatal("unexpected request during task")
		}
		reservation++
		return resultReply(200, object{"ticket": "reservation"})
	})
	var e Event
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := w.run(ctx, j, func(Event) error { return nil }, &e); err != nil {
		t.Fatal(err)
	}
	if reservation != 1 || e.Type != "result" || e.Outcome != "complete" || !strings.Contains(e.Text, "queued for private publishing") {
		t.Fatal("missing export on completed task")
	}
	dirs, _ := filepath.Glob(filepath.Join(w.State, "review-*"))
	if len(dirs) != 1 {
		t.Fatal("missing durable queue entry")
	}
	body, err := os.ReadFile(filepath.Join(dirs[0], stagedName(0)))
	if err != nil || !bytes.HasSuffix(body, []byte("preview")) {
		t.Fatal("no frozen review image after scratch cleanup")
	}
}
