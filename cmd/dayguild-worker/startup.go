package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
	"github.com/cogniloom/dayguild/internal/studio"
)

// Filled from the same package manifest as the pinned CLI digest. Only
// advertise the bundled version after both executables have been verified.
var bundledCodexVersion string

// The service manager calls only background. Revocation and missing profiles
// exit successfully so crash recovery cannot initiate a new browser session.
func run(ctx context.Context, args []string) error {
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Printf("Dayguild Connect %s (%s)\n", codex.ConnectVersion(), codex.ConnectPlatform)
		state := ""
		switch os.Getenv("DAYGUILD_MODE") {
		case "byos":
			state = os.Getenv("DAYGUILD_STATE")
		case "":
			if root, err := profileRoot(); err == nil {
				if w, err := load(root, ""); err == nil {
					state = w.State
				}
			}
		}
		if filepath.IsAbs(state) {
			id, err := codex.InstallationID(state)
			if err != nil {
				return err
			}
			if id != "" {
				fmt.Println("Installation", id)
			}
		}
		return nil
	}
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
		switch args[1] {
		case "enable":
			args = []string{"resume"}
		case "disable":
			if err := manageService(ctx, "", false); err != nil {
				return err
			}
			fmt.Println("Dayguild Connect service stopped and disabled.")
			return nil
		default:
			return usage
		}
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
	case len(args) > 1 && (args[0] == "execution" || args[0] == "tools"):
		w, err = load(root, "")
		if err != nil {
			return err
		}
		if args[0] == "execution" && (args[1] == "verify" || args[1] == "supply") {
			return submitExecutionEvidence(ctx, w, args[1], args[2:])
		}
	case auto || background:
		if _, err := os.Stat(filepath.Join(root, "current")); err == nil {
			w, err = load(root, "")
			if err != nil {
				return err
			}
		} else if background && os.IsNotExist(err) {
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
	var exe string
	if background && bundledDigest == "" {
		// The service manager may have a different PATH from the pairing shell.
		path, e := os.ReadFile(filepath.Join(root, "codex-path"))
		if e != nil {
			return e
		}
		exe = string(path)
	} else {
		exe, err = executable()
		if err != nil {
			return errors.New("Codex is missing or damaged. Reinstall Dayguild Connect")
		}
	}
	if origin != "" {
		w, err = newLinker(headless).connect(ctx, root, origin)
		if err != nil {
			return err
		}
	}
	w.Executable = exe
	if bundledDigest != "" {
		w.RuntimeReady = bundleHealth(exe)
		w.BundledCodexVersion = bundledCodexVersion
	}
	// The profile choice is local to this pairing. Cloud workers and
	// standalone containers cannot borrow a desktop login.
	if os.Getenv("DAYGUILD_CONTAINER") != "1" {
		if err := profileChoice(&w, args); err != nil {
			return err
		}
		if len(args) == 2 && args[0] == "tools" && args[1] == "status" {
			ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
			defer cancel()
			return showTools(ctx, w)
		}
	}
	settings := len(args) > 1 && args[0] == "execution"
	if err := loadExecution(&w); err != nil && !(settings && args[1] == "off") {
		return err
	}
	if settings {
		if len(args) == 3 && args[1] == "status" {
			dir, err := w.ProjectDirectory(args[2])
			if err != nil {
				return err
			}
			if dir == "" {
				return errors.New("No local execution folder configured")
			}
			fmt.Println(dir)
			return nil
		}
		if len(args) == 2 && args[1] == "status" {
			executionStatus(w.Execution)
			return nil
		}
		if err := configureExecution(&w, args[1:]); err != nil {
			return err
		}
		executionStatus(w.Execution)
	}
	// Docker owns the worker lifecycle in the official container image.
	container := os.Getenv("DAYGUILD_CONTAINER") == "1"
	if !background && !container {
		if len(args) == 2 && args[0] == "resume" {
			if err := writePrivate(filepath.Join(root, "current"), []byte(args[1])); err != nil {
				return err
			}
		}
		return startService(ctx, root, w)
	}
	if background {
		err = serveBackground(ctx, root, w)
	} else {
		w.Project = project()
		fmt.Println("Dayguild Connect is running.")
		err = w.Serve(ctx)
	}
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
	err := run(ctx, args)
	if err == nil || ctx.Err() != nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, err)
	if len(args) == 0 && os.Getenv("DAYGUILD_MODE") == "" && os.Getenv("DAYGUILD_HEADLESS") != "1" {
		dialog(err.Error())
	}
	return 1
}

// Only the selected profile, executable paths and optional one-launch grant
// cross the service boundary. Never copy the caller's environment or token.
type serviceRecord struct {
	UseCodexProfile      bool   `json:",omitempty"`
	ExecutionID          string `json:",omitempty"`
	PID                  int
	Worker, State, Codex string
	Project              codex.Project
}

func serviceIdentity(w codex.Worker) (serviceRecord, error) {
	self, err := os.Executable()
	if err != nil {
		return serviceRecord{}, err
	}
	self, err = filepath.EvalSymlinks(self)
	return serviceRecord{UseCodexProfile: w.UseCodexProfile, ExecutionID: executionIdentity(w.Execution), Worker: self, State: w.State, Codex: w.Executable, Project: w.Project}, err
}

func startService(ctx context.Context, root string, w codex.Worker) error {
	w.Project = project()
	if err := w.ValidateExecution(); err != nil {
		return err
	}
	want, err := serviceIdentity(w)
	if err != nil {
		return err
	}
	if bundledDigest == "" {
		if !filepath.IsAbs(w.Executable) {
			return errors.New("Use an absolute PATH for Codex")
		}
		if err := writePrivate(filepath.Join(root, "codex-path"), []byte(w.Executable)); err != nil {
			return err
		}
	}
	marker := filepath.Join(root, "service-ready")
	ready := func() bool {
		data, err := os.ReadFile(marker)
		var record serviceRecord
		if err != nil || json.Unmarshal(data, &record) != nil || record.PID <= 0 {
			return false
		}
		pid := record.PID
		record.PID = 0
		return record == want && processAlive(pid)
	}
	refresh := !ready()
	if refresh {
		if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	grant := filepath.Join(filepath.Dir(w.State), "pending-project")
	if w.Project != (codex.Project{}) {
		data, err := json.Marshal(w.Project)
		if err != nil {
			return err
		}
		if err := writePrivate(grant, data); err != nil {
			return err
		}
		defer os.Remove(grant)
	} else if err := os.Remove(grant); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := manageService(ctx, want.Worker, refresh); err != nil {
		return fmt.Errorf("Dayguild Connect service setup failed. Pairing saved. Fix the problem and run resume: %w", err)
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		case <-timeout.C:
			return errors.New("Dayguild Connect service did not confirm startup. Check the service and stop any old terminal worker before running resume")
		}
	}
	fmt.Println("Dayguild Connect is running in the background. You can close this terminal. Use autostart disable to stop the service.")
	return nil
}

func serveBackground(ctx context.Context, root string, w codex.Worker) error {
	grant := filepath.Join(filepath.Dir(w.State), "pending-project")
	if data, err := os.ReadFile(grant); err == nil {
		if err := os.Remove(grant); err != nil {
			return err
		}
		if err := json.Unmarshal(data, &w.Project); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	marker := filepath.Join(root, "service-ready")
	return w.ServeReady(ctx, func() error {
		record, err := serviceIdentity(w)
		if err != nil {
			return err
		}
		record.PID = os.Getpid()
		data, err := json.Marshal(record)
		if err != nil {
			return err
		}
		return writePrivate(marker, data)
	})
}
