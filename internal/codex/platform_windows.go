package codex

import (
	"errors"
	"github.com/cogniloom/dayguild/internal/winutil"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func resolveExecutable(name string) (string, error) { return winutil.ResolveExecutable(name) }

func (w *Worker) startProcess(c *exec.Cmd) (func(), error) {
	if w.profileHome != "" {
		native := c.Env
		c.Env = append([]string{}, "HOME="+w.profileHome, "USERPROFILE="+w.profileHome, "CODEX_HOME="+filepath.Join(w.profileHome, ".codex"))
		for _, key := range []string{"SystemRoot", "WINDIR", "APPDATA", "LOCALAPPDATA", "PATH", "TEMP", "TMP"} {
			if v := os.Getenv(key); v != "" {
				c.Env = append(c.Env, key+"="+v)
			}
		}
		// Per-turn TEMP and TMP take precedence over the shared desktop profile.
		c.Env = append(c.Env, native...)
	} else {
		c.Env = append(winutil.Environment(w.State), c.Env...)
	}
	return winutil.Start(c)
}

func lockState(state, fingerprint string) (*os.File, error) {
	if winutil.PrivateDirectory(state) != nil {
		return nil, stateErr
	}
	entries, err := os.ReadDir(state)
	if err != nil {
		return nil, stateErr
	}
	marker := filepath.Join(state, ".dayguild")
	mode := uint32(windows.OPEN_EXISTING)
	if len(entries) == 0 {
		mode = windows.CREATE_NEW
	} else if !winutil.PrivatePath(marker) {
		return nil, stateErr
	}
	name, err := windows.UTF16PtrFromString(marker)
	if err != nil {
		return nil, stateErr
	}
	// Deny other writers and deletion for the lifetime of the pairing lock.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, mode, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, errors.New("State directory already in use or inaccessible")
	}
	lock := os.NewFile(uintptr(h), marker)
	valid := false
	defer func() {
		if !valid {
			lock.Close()
		}
	}()
	if !winutil.PrivatePath(marker) {
		return nil, stateErr
	}
	if mode == windows.CREATE_NEW {
		if _, err := lock.WriteString(fingerprint); err != nil {
			return nil, stateErr
		}
	} else if data, err := os.ReadFile(marker); err != nil || string(data) != fingerprint {
		return nil, stateErr
	}
	if winutil.PrepareEnvironment(state) != nil {
		return nil, stateErr
	}
	valid = true
	return lock, nil
}
