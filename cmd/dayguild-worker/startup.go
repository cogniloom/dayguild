package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
	"github.com/cogniloom/dayguild/internal/studio"
)

func startupFile(platform, home, self string) (string, string, error) {
	if !filepath.IsAbs(self) || strings.ContainsAny(self, "\n\r\x00") {
		return "", "", usage
	}
	switch platform {
	case "darwin":
		var path strings.Builder
		if err := xml.EscapeText(&path, []byte(self)); err != nil {
			return "", "", err
		}
		return filepath.Join(home, "Library", "LaunchAgents", "com.teraniq.dayguild.connect.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>com.teraniq.dayguild.connect</string>
<key>ProgramArguments</key><array><string>` + path.String() + `</string><string>background</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>30</integer>
</dict></plist>`, nil
	case "linux":
		path := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "%", "%%", "$", "$$").Replace(self)
		return filepath.Join(home, ".config", "systemd", "user", "dayguild-connect.service"), `[Unit]
Description=Dayguild Connect
[Service]
ExecStart="` + path + `" background
Restart=on-failure
RestartSec=30
[Install]
WantedBy=default.target
`, nil
	}
	return "", "", usage
}

// The service manager calls only background. Revocation and missing profiles
// exit successfully so crash recovery cannot initiate a new browser session.
func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "studio" {
		root, err := profileRoot()
		if err != nil {
			return err
		}
		exe, err := executable()
		if err != nil {
			return err
		}
		exe, err = filepath.Abs(exe)
		if err != nil {
			return err
		}
		// Studio may be the first application to create the shared profile root.
		if err := privateDirectory(root); err != nil {
			return err
		}
		return studio.Run(ctx, exe, filepath.Join(root, "studio"))
	}
	if len(args) == 2 && args[0] == "autostart" {
		return startup(args[1])
	}
	if len(args) == 0 && os.Getenv("DAYGUILD_MODE") != "" {
		w := configured()
		w.Project = project()
		return w.Serve(ctx)
	}
	headless := os.Getenv("DAYGUILD_HEADLESS") == "1"
	var clean []string
	for _, arg := range args {
		if arg == "--headless" {
			headless = true
		} else {
			clean = append(clean, arg)
		}
	}
	args = clean
	root, err := profileRoot()
	if err != nil {
		return err
	}
	background := len(args) == 1 && args[0] == "background"
	auto := len(args) == 0
	var w codex.Worker
	var origin string
	switch {
	case auto || background:
		if _, err := os.Stat(filepath.Join(root, "current")); err == nil {
			w, err = load(root, "")
			if err != nil {
				return err
			}
		} else if background {
			return nil
		} else if os.IsNotExist(err) {
			origin = defaultOrigin
		} else {
			return err
		}
	case args[0] == "connect" && len(args) <= 2:
		origin = defaultOrigin
		if len(args) == 2 {
			origin = args[1]
		}
	default:
		w, err = interactive(ctx, args)
		if err != nil {
			return err
		}
	}
	exe, err := executable()
	if err != nil {
		return errors.New("Codex is missing or damaged. Reinstall Dayguild Connect")
	}
	if origin != "" {
		w, err = newLinker(headless).connect(ctx, root, origin)
		if err != nil {
			return err
		}
	}
	if origin != "" && !headless {
		go offerStartup(ctx)
	}
	w.Executable = exe
	w.Project = project()
	fmt.Println("Dayguild Connect is running.")
	err = w.Serve(ctx)
	if errors.Is(err, codex.ErrRevoked) {
		current := filepath.Join(root, "current")
		if data, e := os.ReadFile(current); e == nil && string(data) == filepath.Base(filepath.Dir(w.State)) {
			_ = os.Remove(current)
		}
		if background {
			return nil
		}
	}
	return err
}

func project() codex.Project {
	return codex.Project{ID: os.Getenv("DAYGUILD_PROJECT_ID"), Path: os.Getenv("DAYGUILD_PROJECT_PATH"), Files: os.Getenv("DAYGUILD_PROJECT_FILES")}
}

func launch(ctx context.Context, args []string) int {
	if handled, code := platformLaunch(ctx, args); handled {
		return code
	}
	err := run(ctx, args)
	if err == nil || ctx.Err() != nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, err)
	if len(args) == 0 && os.Getenv("DAYGUILD_MODE") == "" && os.Getenv("DAYGUILD_HEADLESS") != "1" {
		dialog(err.Error())
	}
	if len(args) == 1 && args[0] == "background" {
		// Avoid restarting an invalid or already-running profile in a tight loop.
		if strings.Contains(err.Error(), "in use") {
			return 0
		}
		time.Sleep(time.Second)
	}
	return 1
}

func offerStartup(ctx context.Context) {
	// This is separate from the website's device pairing consent. A dismissed
	// dialog or missing desktop UI always leaves automatic startup disabled.
	if confirmStartup(ctx) && ctx.Err() == nil {
		if err := startup("enable"); err != nil {
			dialog("Could not enable automatic startup. You can still open Dayguild Connect manually.")
		}
	}
}
