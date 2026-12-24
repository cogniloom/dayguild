package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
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

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDesktopLink(t *testing.T) {
	for _, scenario := range []string{"success", "expired", "invalid", "denied"} {
		t.Run(scenario, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "profiles")
			id := strings.Repeat("a", 32)
			secret := strings.Repeat("b", 64)
			start := 0
			poll := 0
			shown := 0
			l := linker{delay: time.Millisecond, display: func(link, code string) {
				shown++
				if link != "https://example.org/#connect="+id || code != "00123456" || strings.Contains(link, secret) {
					t.Error("wrong display")
				}
			}}
			l.client = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				code := 200
				var body any
				if req.Method != "POST" || req.URL.Host != "example.org" || req.URL.RawQuery != "" {
					t.Error("unexpected request")
				}
				switch req.URL.Path {
				case "/guild/link/start":
					start++
					if req.Header.Get("Authorization") != "" {
						t.Error("unexpected credential")
					}
					if start == 1 {
						return nil, errors.New("offline")
					}
					body = map[string]any{"id": id, "secret": secret, "code": "00123456", "expiresIn": 600}
					if scenario == "invalid" {
						body = map[string]any{"id": "javascript:alert()"}
					}
				case "/guild/link/poll":
					poll++
					data, _ := io.ReadAll(req.Body)
					if string(data) != `{"id":"`+id+`"}` || req.Header.Get("Authorization") != "Bearer "+secret {
						t.Error("poll credentials")
					}
					switch poll {
					case 1:
						code = 204
					case 2:
						code = 503
					default:
						body = map[string]string{"token": "worker.example.token"}
					}
					if scenario == "expired" {
						code = 410
					}
					if scenario == "denied" {
						code = 401
					}
				default:
					t.Error("unknown endpoint")
				}
				raw, _ := json.Marshal(body)
				return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
			})}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			w, err := l.connect(ctx, root, "https://example.org/")
			if scenario == "success" {
				if err != nil || w.Token != "worker.example.token" || shown != 1 || poll != 3 || w.Mode != "byos" {
					t.Fatalf("link %v", err)
				}
				again, err := load(root, "")
				if err != nil || again.State != w.State {
					t.Fatal("resume")
				}
			} else {
				if err == nil || scenario == "expired" && err != errExpired || scenario == "invalid" && shown != 0 {
					t.Fatal("invalid handshake")
				}
				if _, err := os.Stat(filepath.Join(root, "current")); err == nil {
					t.Fatal("invalid persisted profile")
				}
			}
		})
	}
}

func TestStartupFiles(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		path, body, err := startupFile(platform, t.TempDir(), filepath.Join(t.TempDir(), "test & app", "dayguild-worker"))
		if err != nil || !strings.Contains(path, "dayguild") || !strings.Contains(body, "background") || strings.Contains(body, "Bearer ") {
			t.Fatal(platform)
		}
		if platform == "darwin" {
			if err := xml.Unmarshal([]byte(body), new(any)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBundledExecutable(t *testing.T) {
	dir := t.TempDir()
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	data := []byte("bundled fixture")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	if _, err := bundledExecutable(dir, digest); err == nil {
		t.Fatal("missing binary accepted")
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := bundledExecutable(dir, digest); err != nil || got != path {
		t.Fatal(got, err)
	}
	if _, err := bundledExecutable(dir, strings.Repeat("0", 64)); err == nil {
		t.Fatal("incorrect digest accepted")
	}
}
