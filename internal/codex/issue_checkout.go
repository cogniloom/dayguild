package codex

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var errIssueCheckout = errors.New("Check that Git is installed and the linked source is a clean, complete local Git checkout. Existing issue copies have been preserved")

// Git receives only OS necessities, never the worker's inherited repository,
// credentials, SSH agent, config or template directory. Local transfer only.
func localGit(ctx context.Context, dir string, args ...string) *exec.Cmd {
	git := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "credential.helper="}, args...)...)
	git.Dir = dir
	git.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=file", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_LFS_SKIP_SMUDGE=1"}
	if runtime.GOOS == "windows" {
		git.Env = append(git.Env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	return git
}

func checkoutGit(ctx context.Context, dir string, args ...string) (string, error) {
	git := localGit(ctx, dir, args...)
	out, err := git.Output()
	if err != nil {
		return "", errIssueCheckout
	}
	return strings.TrimSpace(string(out)), nil
}

// Refuse linked worktrees, shared object stores and repositories with
// executable filters. Never initialize submodules or fetch on the owner's behalf.
func standaloneRepository(source string) bool {
	meta := filepath.Join(source, ".git")
	if !realWorkspace(meta) || !realWorkspace(filepath.Join(meta, "objects")) {
		return false
	}
	for _, name := range []string{"objects/info/alternates", "commondir", "shallow", "config.worktree"} {
		if _, err := os.Lstat(filepath.Join(meta, name)); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

func cleanIssueSource(ctx context.Context, source string) (string, error) {
	if !standaloneRepository(source) {
		return "", errIssueCheckout
	}
	keys, err := checkoutGit(ctx, source, "config", "--local", "--no-includes", "--name-only", "--list")
	if err != nil {
		return "", err
	}
	for _, key := range strings.Split(strings.ToLower(keys), "\n") {
		if strings.HasPrefix(key, "filter.") || strings.HasPrefix(key, "include") || strings.HasSuffix(key, ".promisor") || key == "extensions.partialclone" || key == "core.worktree" || key == "core.sparsecheckout" {
			return "", errIssueCheckout
		}
	}
	head, err := checkoutGit(ctx, source, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	status, err := checkoutGit(ctx, source, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=all")
	if err != nil || status != "" {
		return "", errIssueCheckout
	}
	return head, nil
}

func (w *Worker) issueRoot(j Job) string {
	key := sha256.Sum256([]byte(j.WorkspaceSourceID + "\n" + j.RecordID))
	return filepath.Join(w.Execution.Root, fmt.Sprintf("issue-%x", key))
}

// A receipt outside the agent's writable checkout distinguishes an initialized
// issue from an existing unrelated directory. Never reset a resumed checkout.
func (w *Worker) issueCheckout(j Job) (string, error) {
	root := w.issueRoot(j)
	path := filepath.Join(root, "checkout")
	if !realWorkspace(root) || !realWorkspace(path) || !realWorkspace(filepath.Join(path, ".git")) {
		return "", errIssueCheckout
	}
	if st, err := os.Stat(root); err != nil || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return "", errIssueCheckout
	}
	marker := filepath.Join(root, "identity")
	st, err := os.Lstat(marker)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 128 {
		return "", errIssueCheckout
	}
	b, err := os.ReadFile(marker)
	if err != nil || string(b) != filepath.Base(root) {
		return "", errIssueCheckout
	}
	return path, nil
}

func (w *Worker) prepareIssueCheckout(parent context.Context, j Job) error {
	source, err := w.managedWorkspace(j)
	if err != nil || !j.Isolated {
		return errExecution
	}
	root := w.issueRoot(j)
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		_, err = w.issueCheckout(j)
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	head, err := cleanIssueSource(ctx, source)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(w.Execution.Root, ".issue-")
	if err != nil {
		return errIssueCheckout
	}
	defer os.RemoveAll(tmp)
	if _, err = checkoutGit(ctx, tmp, "clone", "--local", "--no-hardlinks", "--no-checkout", "--no-recurse-submodules", "--template=", "--", source, "checkout"); err != nil {
		return err
	}
	dir := filepath.Join(tmp, "checkout")
	if _, err = checkoutGit(ctx, dir, "remote", "remove", "origin"); err != nil {
		return err
	}
	if latest, err := cleanIssueSource(ctx, source); err != nil || latest != head {
		return errIssueCheckout
	}
	if _, err = checkoutGit(ctx, dir, "checkout", "--detach", "--quiet", head); err != nil {
		return err
	}
	if os.WriteFile(filepath.Join(tmp, "identity"), []byte(filepath.Base(root)), 0600) != nil || os.Rename(tmp, root) != nil {
		return errIssueCheckout
	}
	_, err = w.issueCheckout(j)
	return err
}
