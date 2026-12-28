package codex

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The executable is a local trust decision. Pin its bytes at configuration
// and run a private copy to close the gap between hashing and invocation.
func packagerBytes(name string) ([]byte, error) {
	if !filepath.IsAbs(name) || filepath.Clean(name) != name {
		return nil, errPublisher
	}
	canonical, err := filepath.EvalSymlinks(name)
	if err != nil || canonical != name {
		return nil, errPublisher
	}
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return nil, errPublisher
	}
	defer root.Close()
	file, info, err := openResult(root, filepath.Base(name), 64<<20)
	if err != nil {
		return nil, errPublisher
	}
	defer file.Close()
	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".exe" && ext != ".ps1" {
			return nil, errPublisher
		}
	} else if info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0 {
		return nil, errPublisher
	}
	contents, err := io.ReadAll(io.LimitReader(file, info.Size()+1))
	if err != nil || int64(len(contents)) != info.Size() || !unchangedResult(root, filepath.Base(name), file, info) {
		return nil, errPublisher
	}
	return contents, nil
}

// Give the trusted tool exactly two arguments, a full Git commit and an
// empty output directory. It must independently authorize and materialize
// that commit in its own build environment. Never pass a project command,
// executable path, source folder, lease, upload link or worker credential.
func (q *resultQueue) packageBuild(parent context.Context, dir string, p ResultPublisher) error {
	m := &q.Manifest
	if !gitSnapshot.MatchString(m.Snapshot) || len(m.Files) >= 64 || p.Packager == "" {
		return errExport
	}
	binary, err := packagerBytes(p.Packager)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(binary)) != p.Digest {
		return errExport
	}
	temp, err := os.MkdirTemp("", "dayguild-build-")
	if err != nil {
		return errExport
	}
	defer os.RemoveAll(temp)
	program := filepath.Join(temp, "packager")
	if runtime.GOOS == "windows" {
		program += strings.ToLower(filepath.Ext(p.Packager))
	}
	out := filepath.Join(temp, "out")
	if os.WriteFile(program, binary, 0700) != nil || os.Mkdir(out, 0700) != nil {
		return errExport
	}
	root, err := os.OpenRoot(out)
	if err != nil {
		return errExport
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(parent, 6*time.Hour)
	defer cancel()
	if runPackager(ctx, program, m.Snapshot, out) != nil {
		return errExport
	}
	var report struct {
		Snapshot, SHA256, Tests, Platform, Engine string
		Launched                                  bool
	}
	if readResultJSON(root, "verified.json", &report, 8192) != nil || !report.Launched || report.Snapshot != m.Snapshot ||
		len(report.SHA256) != 64 || strings.TrimSpace(report.Tests) == "" || len(report.Tests) > 2000 ||
		strings.TrimSpace(report.Platform) == "" || len(report.Platform) > 160 || strings.TrimSpace(report.Engine) == "" || len(report.Engine) > 160 {
		return errExport
	}
	item := ResultFile{Name: "build.zip", Kind: "build", Verified: true, Label: "Playable build"}
	budget := maxResultTotal
	for _, f := range m.Files {
		budget -= f.Size
	}
	if stageResult(ctx, root, dir, len(m.Files), &item, budget) != nil || item.SHA256 != report.SHA256 {
		return errExport
	}
	m.Tests, m.Platform, m.Engine = report.Tests, report.Platform, report.Engine
	m.Files = append(m.Files, item)
	return nil
}

// A failed or interrupted build does not hide independently valid media.
// Keep this note generic. Build logs and local paths stay on the worker.
func withoutBuild(m ResultManifest) ResultManifest {
	const note = "Playable build unavailable. Packaging or launch verification did not complete."
	if len(m.Tests)+len(note)+1 <= 2000 && m.Tests != "" {
		m.Tests += "\n" + note
	} else {
		m.Tests = note
	}
	return m
}
