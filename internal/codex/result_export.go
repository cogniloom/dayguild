package codex

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Both the project owner and the operator of this pairing must enable exports.
// A new local grant cannot pick up a previous grant's queued files.
type ResultPublisher struct {
	Origin   string `json:"origin"`
	Grant    string `json:"grant"`
	Source   bool   `json:"source,omitempty"`
	Packager string `json:"packager,omitempty"`
	Digest   string `json:"digest,omitempty"`
}

var (
	errPublisher  = errors.New("Use a private HTTPS Workers origin and, optionally, a trusted absolute packager outside all project folders")
	errExport     = errors.New("Review export was not queued. Check the manifest, allowed files and local publishing settings before retrying")
	errReserve    = errors.New("Could not confirm the project storage reservation. Check the issue before repeating work")
	storageOrigin = regexp.MustCompile(`^https://[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.workers\.dev$`)
	exportName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,159}$`)
	gitSnapshot   = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

func NewResultPublisher(origin, packager string, source bool) (ResultPublisher, error) {
	p := ResultPublisher{Origin: strings.TrimSuffix(origin, "/"), Packager: packager, Source: source}
	if !storageOrigin.MatchString(p.Origin) {
		return ResultPublisher{}, errPublisher
	}
	if packager != "" {
		contents, err := packagerBytes(packager)
		if err != nil {
			return ResultPublisher{}, errPublisher
		}
		p.Digest = fmt.Sprintf("%x", sha256.Sum256(contents))
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ResultPublisher{}, err
	}
	p.Grant = hex.EncodeToString(id[:])
	return p, nil
}

func (x Execution) validatePublishers(reserved []string) error {
	if len(x.Publishers) > 256 {
		return errPublisher
	}
	for project, p := range x.Publishers {
		_, err := hex.DecodeString(p.Grant)
		if !identifier.MatchString(project) || err != nil || len(p.Grant) != 32 || !storageOrigin.MatchString(p.Origin) {
			return errPublisher
		}
		if p.Packager == "" && p.Digest == "" {
			continue
		}
		if !filepath.IsAbs(p.Packager) || filepath.Clean(p.Packager) != p.Packager || len(p.Digest) != 64 {
			return errPublisher
		}
		for _, dir := range reserved {
			if overlaps(p.Packager, dir) {
				return errPublisher
			}
		}
	}
	return nil
}

func (w *Worker) exportAllowed(j Job) bool {
	_, ok := w.Execution.Publishers[j.ProjectID]
	return ok && j.PublishResults && !j.ReviewOnly && j.Kind == "task" && j.ExecutionAllowed && w.Mode == "byos" &&
		w.Execution.Mode == "auto_review" && w.installationID != "" && identifier.MatchString(j.ID) && identifier.MatchString(j.RecordID) &&
		j.WorkspaceSourceID != "" && w.catalogReady && w.managed[j.ProjectID] == j.WorkspaceSourceID
}

// Pin a fresh, per-turn directory before the model runs. No discovery, globs
// or source-directory traversal. Only an explicit successful result opts in.
func (w *Worker) turnWithExports(ctx context.Context, s *server, j Job, send emit, e *Event) error {
	if !w.exportAllowed(j) {
		return w.turn(ctx, s, j, send, e)
	}
	if s.scratch == "" || s.workspace == "" {
		return errExport
	}
	dir := filepath.Join(s.scratch, "dayguild-review")
	if os.Mkdir(dir, 0700) != nil {
		return errExport
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errExport
	}
	defer root.Close()
	p := w.Execution.Publishers[j.ProjectID]
	j.Instructions += `
Project review exports are enabled for this task. Only when delivering reviewable work, copy the requested finished media to the fresh dayguild-review folder in TMPDIR (TEMP on Windows). Use simple ASCII basenames only. Write manifest.json there last, e.g.
{"title":"Scene review","summary":"Changes and limitations","snapshot":"exact revision or worktree description","engine":"engine version","platform":"target","tests":"checks actually run","files":[{"name":"scene.png","kind":"image","label":"Gameplay"}],"changes":[{"path":"Content/Scene.umap","status":"modified"}]}
Kinds: image (png/jpg/webp), video (mp4/webm), audio (mp3/wav/ogg/m4a). Changes: added, modified, removed. Do not include private paths, credentials, logs, project configuration or unrelated files. Do not put permissions, commands, URLs, hashes or verification flags into the file list. Never upload directly. Connect queues only listed files on completion. Do not claim a successful upload. Leave this folder empty for work with no results to share.`
	if p.Source {
		j.Instructions += "\nExplicitly requested source archives (kind source, zip or tar.gz) and text diffs (kind diff, diff/patch/txt) may also be included."
	}
	if p.Packager != "" {
		j.Instructions += `
For a requested playable build set "build":true at the manifest root and "snapshot" to the full Git HEAD hash of the requested, approved source revision. Do not commit or publish source without separate authority. The installed packager independently checks, builds and launches that revision. Do not include a build in files.`
	}
	if err := w.turn(ctx, s, j, send, e); err != nil || e.Type != "result" || e.Outcome != "complete" {
		return err
	}
	queued, err := w.queueExport(ctx, j, s.workspace, root)
	if queued {
		e.Text += "\nReview files queued for private publishing. Check the issue for availability."
	}
	return err
}

type exportRequest struct {
	ResultManifest
	Build bool `json:"build,omitempty"`
}

const (
	maxResultFile  int64 = 16 << 30
	maxResultTotal int64 = 32 << 30
	maxManifest          = 256 << 10
)

func validExportName(name string) bool {
	return exportName.MatchString(name) && filepath.IsLocal(name) && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ")
}

func validExport(req exportRequest, p ResultPublisher) bool {
	if strings.TrimSpace(req.Title) == "" || len(req.Title) > 180 || len(req.Summary) > 2000 || len(req.Tests) > 2000 || len(req.Snapshot) > 160 || len(req.Platform) > 160 || len(req.Engine) > 160 ||
		len(req.Changes) > 200 || len(req.Files) > 64 || !req.Build && len(req.Files) == 0 || req.Build && (p.Packager == "" || len(req.Files) >= 64 || !gitSnapshot.MatchString(req.Snapshot)) {
		return false
	}
	for _, c := range req.Changes {
		if strings.TrimSpace(c.Path) == "" || len(c.Path) > 300 || !filepath.IsLocal(c.Path) || strings.ContainsAny(c.Path, "\\:\x00\r\n") || path.Clean(c.Path) != c.Path || c.Path == "." || len(c.Summary) > 300 ||
			c.Status != "added" && c.Status != "modified" && c.Status != "removed" {
			return false
		}
	}
	seen := map[string]bool{"build.zip": true}
	for _, file := range req.Files {
		lower := strings.ToLower(file.Name)
		if !validExportName(file.Name) || len(file.Label) > 160 || seen[lower] || file.SHA256 != "" || file.Size != 0 || file.Verified || file.Kind == "build" ||
			!p.Source && (file.Kind == "source" || file.Kind == "diff") {
			return false
		}
		seen[lower] = true
	}
	return true
}

// Inspect the bytes from the same open file we hash and copy. A user-supplied
// MIME type or changed extension never turns an archive into a media preview.
func resultSignature(file ResultFile, head []byte) bool {
	name := strings.ToLower(file.Name)
	ext := path.Ext(name)
	mime := http.DetectContentType(head)
	switch file.Kind {
	case "image":
		return ext == ".png" && mime == "image/png" || (ext == ".jpg" || ext == ".jpeg") && mime == "image/jpeg" || ext == ".webp" && mime == "image/webp"
	case "video":
		return ext == ".webm" && mime == "video/webm" && bytes.Contains(head, []byte("webm")) || ext == ".mp4" && mime == "video/mp4"
	case "audio":
		return ext == ".mp3" && (mime == "audio/mpeg" || len(head) >= 4 && head[0] == 0xff && head[1]&0xe6 == 0xe2) ||
			ext == ".wav" && mime == "audio/wave" || ext == ".ogg" && mime == "application/ogg" ||
			ext == ".m4a" && len(head) >= 12 && string(head[4:8]) == "ftyp" && (string(head[8:12]) == "M4A " || mime == "video/mp4")
	case "build", "source":
		return ext == ".zip" && mime == "application/zip" || strings.HasSuffix(name, ".tar.gz") && mime == "application/x-gzip"
	case "diff":
		return (ext == ".diff" || ext == ".patch" || ext == ".txt") && strings.HasPrefix(mime, "text/plain")
	}
	return false
}

func openResult(root *os.Root, name string, limit int64) (*os.File, os.FileInfo, error) {
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > limit {
		return nil, nil, errExport
	}
	file, err := root.OpenFile(name, os.O_RDONLY|resultOpenFlags, 0)
	if err != nil {
		return nil, nil, errExport
	}
	if !unchangedResult(root, name, file, before) {
		file.Close()
		return nil, nil, errExport
	}
	return file, before, nil
}

func unchangedResult(root *os.Root, name string, f *os.File, before os.FileInfo) bool {
	current, err := f.Stat()
	entry, lookup := root.Lstat(name)
	return err == nil && lookup == nil && current.Mode().IsRegular() && os.SameFile(before, current) && os.SameFile(current, entry) &&
		current.Size() == before.Size() && current.ModTime() == before.ModTime() && singleLink(f, current)
}

func readResultJSON(root *os.Root, name string, value any, limit int64) error {
	file, info, err := openResult(root, name, limit)
	if err != nil {
		return errExport
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, info.Size()+1))
	if err != nil || int64(len(raw)) != info.Size() || !utf8.Valid(raw) || !unchangedResult(root, name, file, info) {
		return errExport
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(value) != nil || dec.Decode(new(any)) != io.EOF {
		return errExport
	}
	return nil
}

func stagedName(index int) string { return fmt.Sprintf("file-%03d", index) }

func stageResult(ctx context.Context, root *os.Root, dir string, index int, item *ResultFile, budget int64) error {
	file, info, err := openResult(root, item.Name, min(maxResultFile, budget))
	if err != nil {
		return errExport
	}
	defer file.Close()
	head := make([]byte, min(info.Size(), 512))
	if _, err := io.ReadFull(file, head); err != nil || !resultSignature(*item, head) {
		return errExport
	}
	out, err := os.OpenFile(filepath.Join(dir, stagedName(index)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errExport
	}
	defer out.Close()
	hash := sha256.New()
	dest := io.MultiWriter(hash, out)
	if _, err := dest.Write(head); err != nil {
		return errExport
	}
	n := int64(len(head))
	for n < info.Size() {
		if ctx.Err() != nil {
			return errExport
		}
		size := min(info.Size()-n, 4<<20)
		if _, err := io.CopyN(dest, file, size); err != nil {
			return errExport
		}
		n += size
	}
	if !unchangedResult(root, item.Name, file, info) || out.Sync() != nil || out.Close() != nil {
		return errExport
	}
	item.Size = n
	item.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return nil
}

func (w *Worker) queueExport(ctx context.Context, j Job, workspace string, root *os.Root) (bool, error) {
	if !w.exportAllowed(j) || !identifier.MatchString(j.ProjectID) {
		return false, errExport
	}
	if _, err := root.Lstat("manifest.json"); os.IsNotExist(err) {
		return false, nil
	}
	p := w.Execution.Publishers[j.ProjectID]
	var req exportRequest
	if readResultJSON(root, "manifest.json", &req, maxManifest) != nil || !validExport(req, p) {
		return false, errExport
	}
	if req.Build {
		head, err := checkoutGit(ctx, workspace, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil || head != req.Snapshot {
			if len(req.Files) == 0 {
				return false, errExport
			}
			req.Build = false
			req.ResultManifest = withoutBuild(req.ResultManifest)
		}
	}
	dir, err := os.MkdirTemp(w.State, ".staging-")
	if err != nil {
		return false, errExport
	}
	defer os.RemoveAll(dir)
	left := maxResultTotal
	for i := range req.Files {
		if stageResult(ctx, root, dir, i, &req.Files[i], left) != nil {
			return false, errExport
		}
		left -= req.Files[i].Size
	}
	q := resultQueue{Project: j.ProjectID, Grant: p.Grant, Manifest: req.ResultManifest, Build: req.Build, Created: time.Now().Unix()}
	if w.reserveExport(ctx, j, &q) != nil {
		return false, errReserve
	}
	if q.save(dir) != nil || os.Rename(dir, filepath.Join(w.State, "review-"+strings.TrimPrefix(filepath.Base(dir), ".staging-"))) != nil {
		w.ackResult(ctx, "fail", q.Ticket, nil)
		return false, errExport
	}
	return true, nil
}
