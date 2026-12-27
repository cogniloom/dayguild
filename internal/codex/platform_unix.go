//go:build !windows

package codex

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func (w *Worker) startProcess(c *exec.Cmd) (func(), error) {
	path := "/usr/local/bin:/usr/bin:/bin"
	if node, err := exec.LookPath("node"); err == nil && filepath.IsAbs(node) {
		path += ":" + filepath.Dir(node)
	}
	if len(c.Env) > 0 {
		path += ":/usr/local/go/bin:/opt/homebrew/bin"
	}
	home, profile := w.State, filepath.Join(w.State, "codex")
	if w.profileHome != "" {
		home, profile = w.profileHome, filepath.Join(w.profileHome, ".codex")
		path += ":" + filepath.Join(home, ".local", "bin") + ":/opt/homebrew/bin"
		for _, key := range []string{"DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR"} {
			if v := os.Getenv(key); v != "" {
				c.Env = append(c.Env, key+"="+v)
			}
		}
	}
	c.Env = append([]string{"PATH=" + path, "HOME=" + home, "CODEX_HOME=" + profile, "LANG=C.UTF-8"}, c.Env...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if w.uid != 0 {
		c.SysProcAttr.Credential = &syscall.Credential{Uid: w.uid, Gid: w.uid}
		c.Env = append(c.Env, "TMPDIR="+filepath.Join(w.State, "scratch"))
	}

	if err := c.Start(); err != nil {
		return nil, err
	}
	// Keep the leader unreaped until after the signal so its PID cannot be reused.
	return func() { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }, nil
}
func resolveExecutable(name string) (string, error) {
	var err error
	if name == "" {
		name, err = exec.LookPath("codex")
	}
	if err != nil {
		return "", errors.New("Install Codex CLI")
	}
	if !filepath.IsAbs(name) {
		return "", errors.New("Use an absolute PATH for Codex")
	}
	return name, nil
}
func lockState(state, fingerprint string) (*os.File, error) {
	if os.MkdirAll(state, 0700) != nil {
		return nil, stateErr
	}
	stat, err := os.Lstat(state)
	if err != nil || !stat.IsDir() || stat.Mode().Perm()&0077 != 0 {
		return nil, stateErr
	}
	lock, err := os.Open(state)
	if err != nil {
		return nil, stateErr
	}
	valid := false
	defer func() {
		if !valid {
			lock.Close()
		}
	}()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil, errors.New("State directory already in use")
	}
	marker := filepath.Join(state, ".dayguild")
	if names, err := lock.Readdirnames(1); err == io.EOF && len(names) == 0 {
		if os.WriteFile(marker, []byte(fingerprint), 0600) != nil {
			return nil, stateErr
		}
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != fingerprint {
		return nil, stateErr
	}
	for _, name := range []string{"work", "codex"} {
		dir := filepath.Join(state, name)
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return nil, stateErr
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return nil, stateErr
		}
	}
	valid = true
	return lock, nil
}
