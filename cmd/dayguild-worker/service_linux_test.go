package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinuxServiceLifecycle(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config", "systemd", "user", unit)
	self := filepath.Join(home, "Connect $ test 100%", "dayguild-worker")
	linger := false
	var calls []string
	run := func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "loginctl" {
			switch args[0] {
			case "show-user":
				if linger {
					return "yes", nil
				}
				return "no", nil
			case "enable-linger":
				linger = true
			default:
				t.Fatal("unexpected account change", args)
			}
		}
		return "", nil
	}
	if err := linuxService(home, "1000", self, false, run); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `Connect $ test 100%%/dayguild-worker" background`) || !strings.Contains(string(data), "Restart=on-failure") {
		t.Fatal(err, string(data))
	}
	if !linger || !strings.Contains(strings.Join(calls, "\n"), "systemctl --user enable "+unit+"\nsystemctl --user restart "+unit+"\nsystemctl --user is-active --quiet "+unit) {
		t.Fatal(calls)
	}
	calls = nil
	if err := linuxService(home, "1000", self, false, run); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(calls, " "), "restart") || strings.Contains(strings.Join(calls, " "), "enable-linger") {
		t.Fatal(calls)
	}
	if err := linuxService(home, "1000", "", false, run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || !strings.Contains(strings.Join(calls, " "), "disable --now "+unit) {
		t.Fatal(err, calls)
	}
}

func TestLinuxServiceRejectsMissingManagerOrLinger(t *testing.T) {
	for _, failure := range []string{"show", "enable-linger", "no-linger", "enable", "restart", "is-active"} {
		t.Run(failure, func(t *testing.T) {
			home := t.TempDir()
			err := linuxService(home, "1000", "/example/worker", true, func(name string, args ...string) (string, error) {
				if name == "systemctl" {
					args = args[1:]
				}
				if args[0] == failure {
					return "", errors.New("denied")
				}
				if args[0] == "show-user" && failure != "enable-linger" && failure != "no-linger" {
					return "yes", nil
				}
				return "no", nil
			})
			if err == nil {
				t.Fatal("reported success without a persistent service")
			}
		})
	}
}

func TestBackgroundDoesNotPair(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := run(context.Background(), []string{"background"}); err != nil {
		t.Fatal(err)
	}
	root, _ := profileRoot()
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("created a new pairing")
	}
}

func TestHeadlessResumeFailsClosedWithoutUserBus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	t.Setenv("DAYGUILD_MODE", "")
	t.Setenv("DAYGUILD_CONTAINER", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(home, "no-bus"))
	t.Setenv("XDG_RUNTIME_DIR", home)
	if err := os.WriteFile(filepath.Join(home, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := profileRoot()
	if err != nil {
		t.Fatal(err)
	}
	id, err := store(root, "https://example.org", "worker.first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store(root, "https://example.org", "worker.second"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"resume", id, "--headless"}, {"--headless"}, {}, {"autostart", "enable"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := run(ctx, args)
		cancel()
		if err == nil || !strings.Contains(err.Error(), "systemd user session") {
			t.Fatalf("%v: %v", args, err)
		}
		current, err := load(root, "")
		if err != nil || current.Token != "worker.first" {
			t.Fatal("named profile was not selected", err)
		}
		if _, err := os.Stat(current.State); !os.IsNotExist(err) {
			t.Fatal("foreground worker initialized despite failed service setup")
		}
	}
}
