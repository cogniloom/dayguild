package codex

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestConnectInstallationAcrossUpgrades(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := Worker{Mode: "byos", State: filepath.Join(t.TempDir(), "state"), URL: "https://example.test", Token: "personal", Executable: exe}
	// A pre-inventory profile has a binding marker and no installation ID.
	marker := fmt.Sprintf("%x", sha256.Sum256([]byte("https://example.test\nbyos\npersonal")))
	lock, err := lockState(w.State, marker)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
	if id, err := InstallationID(w.State); id != "" || err != nil {
		t.Fatal("read-only check created an ID")
	}

	start := func(worker Worker) string {
		t.Helper()
		lock, err := worker.prepare()
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		id, err := InstallationID(worker.State)
		if err != nil || !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(id) || id != worker.installationID {
			t.Fatal("invalid or inaccessible ID while the service was running", err)
		}
		if runtime.GOOS != "windows" {
			if info, err := os.Stat(filepath.Join(worker.State, installationFile)); err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("installation ID should be private")
			}
		}
		return id
	}
	id := start(w)
	if start(w) != id {
		t.Fatal("ID changed on restart")
	}
	w.State = filepath.Join(t.TempDir(), "other")
	if start(w) == id {
		t.Fatal("another local installation shared the same ID")
	}
	if err := os.WriteFile(filepath.Join(w.State, installationFile), []byte(strings.Repeat("!", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.prepare(); err != errInstallation {
		t.Fatal("accepted invalid installation data", err)
	}
}

func TestConnectInstallationOnlyOnPersonalClaims(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(ConnectVersion()) {
		t.Fatal("invalid Connect release number")
	}
	w := Worker{URL: "https://example.test", Token: "personal", BundledCodexVersion: "0.180.0", installationID: strings.Repeat("a", 32)}
	for _, mode := range []string{"byos", "byok"} {
		w.Mode = mode
		for _, path := range []string{"claim", "host/claim", "event", "recovery"} {
			w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") != "Bearer personal" {
					t.Fatal("missing authentication")
				}
				for key, expected := range map[string]string{
					"X-Dayguild-Installation":    w.installationID,
					"X-Dayguild-Platform":        runtime.GOOS + "-" + runtime.GOARCH,
					"X-Dayguild-Connect-Version": ConnectVersion(),
					"X-Dayguild-Codex-Version":   w.BundledCodexVersion,
				} {
					if mode != "byos" || path != "claim" {
						expected = ""
					}
					if r.Header.Get(key) != expected {
						t.Errorf("unexpected %s on %s %s", key, mode, path)
					}
				}
				return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
			})}
			if err := w.post(context.Background(), path, object{}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
}
