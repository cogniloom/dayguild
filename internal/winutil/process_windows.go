package winutil

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ResolveExecutable selects only native binaries. Never run npm shell shims.
func ResolveExecutable(name string) (string, error) {
	if name == "" || name == "codex" {
		if exe, err := exec.LookPath("codex.exe"); err == nil {
			name = exe
		} else if shim, err := exec.LookPath("codex.cmd"); err == nil {
			arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
			pkg := filepath.Join(filepath.Dir(shim), "node_modules", "@openai", "codex")
			for _, base := range []string{filepath.Join(pkg, "node_modules", "@openai", "codex-win32-"+map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]), pkg} {
				exe := filepath.Join(base, "vendor", arch+"-pc-windows-msvc", "bin", "codex.exe")
				if _, err := os.Stat(exe); err == nil {
					name = exe
					break
				}
			}
		}
	}
	if filepath.IsAbs(name) && strings.EqualFold(filepath.Ext(name), ".exe") {
		if info, err := os.Stat(name); err == nil && info.Mode().IsRegular() {
			return name, nil
		}
	}
	return "", errors.New("install native Codex CLI for Windows")
}

func PrepareEnvironment(state string) error {
	for _, name := range []string{"work", "codex", "scratch", "AppData", `AppData\Local`, `AppData\Roaming`} {
		if err := PrivateDirectory(filepath.Join(state, name)); err != nil {
			return err
		}
	}
	return nil
}

// Environment intentionally omits the parent PATH, tokens and profile.
func Environment(state string) []string {
	root, _ := windows.GetSystemWindowsDirectory()
	system, _ := windows.GetSystemDirectory()
	temp := filepath.Join(state, "scratch")
	return []string{"SystemRoot=" + root, "WINDIR=" + root, "PATH=" + system + ";" + root, "HOME=" + state, "USERPROFILE=" + state,
		"APPDATA=" + filepath.Join(state, "AppData", "Roaming"), "LOCALAPPDATA=" + filepath.Join(state, "AppData", "Local"),
		"TEMP=" + temp, "TMP=" + temp, "CODEX_HOME=" + filepath.Join(state, "codex"), "LANG=C.UTF-8"}
}

// Start assigns a suspended child to a kill-on-close job before any child code
// can spawn descendants. The caller must call stop once and then Wait.
func Start(c *exec.Cmd) (stop func(), err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			windows.CloseHandle(job)
		}
	}()
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return nil, err
	}
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW
	if err = c.Start(); err != nil {
		return nil, err
	}
	if err = attach(job, uint32(c.Process.Pid)); err != nil {
		_ = c.Process.Kill()
		_ = c.Wait()
		return nil, err
	}
	return func() { _ = windows.CloseHandle(job) }, nil
}

func attach(job windows.Handle, pid uint32) error {
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	if err = windows.AssignProcessToJobObject(job, process); err != nil {
		return err
	}
	// os/exec closes the initial thread handle. A suspended process has one thread.
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(thread)
		_, err = windows.ResumeThread(thread)
		return err
	}
	return err
}
