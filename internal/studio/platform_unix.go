//go:build linux || darwin

package studio

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

func terminal(f *os.File) bool {
	var term syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(ttyMode), uintptr(unsafe.Pointer(&term)))
	return errno == 0
}

func privateDirectory(path string) error {
	if e := os.MkdirAll(path, 0700); e != nil {
		return e
	}
	fi, e := os.Lstat(path)
	if e != nil || !fi.IsDir() || fi.Mode().Perm()&0077 != 0 || fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return errors.New("Studio requires private owned directories (0700)")
	}
	return nil
}
func validPath(string) bool { return true }
func unsafeComponent(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return !os.IsNotExist(err)
	}
	return fi.Mode()&os.ModeSymlink != 0
}
func startServer(cmd *exec.Cmd, root string) (func(), error) {
	home := filepath.Join(root, "home")
	cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + filepath.Join(home, "codex"), "TMPDIR=" + filepath.Join(root, "temp"), "PATH=/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin", "LANG=C.UTF-8"}
	cmd.Dir = filepath.Join(root, "work")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, nil
}
