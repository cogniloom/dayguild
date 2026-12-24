package studio

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cogniloom/dayguild/internal/winutil"
	"golang.org/x/sys/windows"
)

func terminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}

func privateDirectory(path string) error { return winutil.PrivateDirectory(path) }

// Compare the actual long name so a DOS alias cannot hide a private file.
func unsafeComponent(path string) bool {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return true
	}
	var info windows.Win32finddata
	handle, err := windows.FindFirstFile(name, &info)
	if err != nil {
		return !os.IsNotExist(err)
	}
	defer windows.FindClose(handle)
	return info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || !strings.EqualFold(filepath.Base(path), windows.UTF16ToString(info.FileName[:]))
}

// Accept drive-qualified paths or local relative names. Windows can silently
// trim trailing dots and spaces, and a colon may select an alternate stream.
func validPath(path string) bool {
	if filepath.IsAbs(path) {
		vol := filepath.VolumeName(path)
		if len(vol) != 2 || vol[1] != ':' {
			return false
		}
		drive, err := windows.UTF16PtrFromString(vol + `\`)
		if err != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
			return false
		}
		path = path[3:]
	}
	if strings.ContainsAny(path, `*?"<>|`) || !filepath.IsLocal(path) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part != "." && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
			return false
		}
	}
	return true
}

func startServer(cmd *exec.Cmd, root string) (func(), error) {
	home := filepath.Join(root, "home")
	if err := winutil.PrepareEnvironment(home); err != nil {
		return nil, err
	}
	cmd.Env = winutil.Environment(home)
	cmd.Dir = filepath.Join(root, "work")
	return winutil.Start(cmd)
}
