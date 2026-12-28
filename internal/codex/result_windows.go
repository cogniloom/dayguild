package codex

import (
	"context"
	"github.com/cogniloom/dayguild/internal/winutil"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
)

const resultOpenFlags = 0

func singleLink(f *os.File, _ os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1 && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func runPackager(ctx context.Context, program, snapshot, out string) error {
	cmd := exec.Command(program, snapshot, out)
	if filepath.Ext(program) == ".ps1" {
		system, err := windows.GetSystemDirectory()
		if err != nil {
			return err
		}
		cmd = exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-File", program, snapshot, out)
	}
	cmd.Dir = filepath.Dir(program)
	if err := winutil.PrepareEnvironment(cmd.Dir); err != nil {
		return err
	}
	cmd.Env = winutil.Environment(cmd.Dir)
	stop, err := winutil.Start(cmd)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		stop()
		return err
	case <-ctx.Done():
		stop()
		<-done
		return ctx.Err()
	}
}
