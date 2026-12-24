package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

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
