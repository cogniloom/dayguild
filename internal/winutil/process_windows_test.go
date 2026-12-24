package winutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestPrivateEnvironment(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private state")
	if err := PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	if err := PrepareEnvironment(root); err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(filepath.Join(root, "codex"), "state")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if !PrivatePath(f.Name()) || PrivatePath(`\\server\share`) {
		t.Fatal("unexpected access control")
	}
	shim := filepath.Join(root, "codex.cmd")
	if err := os.WriteFile(shim, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveExecutable(shim); err == nil {
		t.Fatal("accepted shell shim")
	}
}

func TestProcessTree(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestProcessTree$")
	switch os.Getenv("DAYGUILD_TEST_CHILD") {
	case "leaf":
		time.Sleep(30 * time.Second)
		return
	case "parent":
		cmd.Env = []string{"DAYGUILD_TEST_CHILD=leaf"}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		fmt.Println(cmd.Process.Pid)
		_ = cmd.Wait()
		return
	}
	cmd.Env = append(Environment(t.TempDir()), "DAYGUILD_TEST_CHILD=parent")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stop, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if stop != nil {
			stop()
		}
		_ = cmd.Wait()
	}()
	var pid uint32
	if _, err := fmt.Fscanln(out, &pid); err != nil {
		t.Fatal(err)
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(child)
	stop()
	stop = nil
	if status, err := windows.WaitForSingleObject(child, 5000); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatal("descendant not stopped", status, err)
	}
}

func TestNativeNPMExecutable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "codex.cmd"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveExecutable("codex"); err == nil {
		t.Fatal("shell-only installation accepted")
	}
	pkg, arch := "codex-win32-x64", "x86_64"
	if runtime.GOARCH == "arm64" {
		pkg, arch = "codex-win32-arm64", "aarch64"
	}
	exe := filepath.Join(dir, "node_modules", "@openai", "codex", "node_modules", "@openai", pkg, "vendor", arch+"-pc-windows-msvc", "bin", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveExecutable("codex"); err != nil || got != exe {
		t.Fatalf("native package executable: %q, %v", got, err)
	}
}
