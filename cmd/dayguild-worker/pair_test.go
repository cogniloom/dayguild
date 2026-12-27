package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestVersionDoesNotStartServiceOrPair(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LocalAppData", home)
	t.Setenv("PATH", home)
	t.Setenv("DAYGUILD_MODE", "")
	root, err := profileRoot()
	if err != nil {
		t.Fatal(err)
	}
	version := "Dayguild Connect " + codex.ConnectVersion() + " (" + codex.ConnectPlatform + ")\n"
	check := func(arg, want string) {
		t.Helper()
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		stdout := os.Stdout
		os.Stdout = writer
		err = run(context.Background(), []string{arg})
		os.Stdout = stdout
		writer.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(reader); err != nil || string(got) != want {
			t.Fatalf("unexpected %s output", arg)
		}
	}
	check("--version", version)
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("created a profile for --version")
	}
	id, err := store(root, "https://example.test", "worker.secret")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, id, "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	installation := strings.Repeat("b", 32)
	if err := os.WriteFile(filepath.Join(dir, ".dayguild-installation"), []byte(installation), 0600); err != nil {
		t.Fatal(err)
	}
	check("version", version+"Installation "+installation+"\n")
}

func TestProfiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "dayguild")
	first, err := store(root, "https://example.org", "worker.test1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store(root, "https://example.org", "worker.test2")
	if err != nil {
		t.Fatal(err)
	}
	a, err := load(root, first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := load(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if first == second || a.State == b.State || a.Token != "worker.test1" || b.Token != "worker.test2" || b.Mode != "byos" {
		t.Fatal("profile mismatch")
	}
	if _, err := load(root, "../bad"); err == nil {
		t.Fatal("path traversal")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(filepath.Join(root, first, "token"), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := load(root, first); err == nil {
			t.Fatal("accepted exposed token")
		}
	}
	for _, bad := range []string{"http://example.org", "https://user@example.org", "https://example.org/redirect"} {
		if _, err := interactive(context.Background(), []string{"pair", bad}); err == nil {
			t.Fatal("invalid origin")
		}
	}
}

func TestProductionProfileIsolation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LocalAppData", home)
	original := defaultOrigin
	defer func() { defaultOrigin = original }()
	rootFor := func(origin string) string {
		defaultOrigin = origin
		root, err := profileRoot()
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	const legacyOrigin = "https://app.dayguild.teraniq.com"
	legacy := rootFor(legacyOrigin)
	preview := rootFor("https://app.dev.teraniq.com")
	if _, err := store(legacy, legacyOrigin, "worker.legacy"); err != nil {
		t.Fatal(err)
	}
	production := rootFor(productionOrigin)
	if production == legacy || production == preview {
		t.Fatal("production must use its own pairing directory")
	}
	if _, err := load(production, ""); err == nil {
		t.Fatal("production resumed another site's pairing")
	}
	if _, err := store(production, productionOrigin, "worker.new"); err != nil {
		t.Fatal(err)
	}
	if w, err := load(legacy, ""); err != nil || w.URL != legacyOrigin || w.Token != "worker.legacy" {
		t.Fatal("legacy pairing changed")
	}
}
