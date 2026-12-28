package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

var githubSource = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}/[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}$`)

// Only a local command may add folders. The gateway gets labels and
// installation-specific identifiers, never paths or credentials.
func addCheckout(x *codex.Execution, label, folder string) error {
	path, err := filepath.Abs(folder)
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	for name, old := range x.Sources {
		if strings.EqualFold(name, label) && (name != label || path != old) {
			return errors.New("Source label already in use. Remove it first or choose a different label")
		}
	}
	x.Sources[label] = path
	return nil
}

// Never pull, reset, change remotes, or reuse an unknown folder. Each clone
// has its own Git metadata and can diverge from an existing developer checkout.
func cloneSources(x *codex.Execution, repos []string) error {
	if x.Root == "" || len(x.Sources)+len(repos) > 256 {
		return errors.New("Choose up to 256 sources with project execution enabled")
	}
	labels := map[string]bool{}
	for name := range x.Sources {
		labels[strings.ToLower(name)] = true
	}
	for _, name := range repos {
		if labels[strings.ToLower(name)] {
			return fmt.Errorf("%s is already registered or repeated", name)
		}
		labels[strings.ToLower(name)] = true
		if !githubSource.MatchString(name) || strings.HasSuffix(strings.ToLower(name), ".git") || strings.HasSuffix(name, ".") {
			return errors.New("Specify GitHub repositories as OWNER/REPO without credentials or URLs")
		}
	}
	dir := x.Root + "-sources"
	if err := privateDirectory(dir); err != nil {
		return err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || !privatePath(dir, st) {
		return errors.New("Expected a private sources directory")
	}
	for _, name := range repos {
		dst, err := os.MkdirTemp(dir, "checkout-")
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		cmd := exec.CommandContext(ctx, "git", "clone", "--quiet", "--", "https://github.com/"+name+".git", dst)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		fmt.Println("Preparing", name)
		err = cmd.Run()
		cancel()
		if err != nil {
			return fmt.Errorf("Could not clone %s. Check Git installation, authentication and repository access. No sources registered", name)
		}
		if err := addCheckout(x, name, dst); err != nil {
			return err
		}
	}
	return nil
}
