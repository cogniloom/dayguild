package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cogniloom/dayguild/internal/winutil"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const codexName = "codex.exe"
const workerCommand = `& ".\Dayguild Connect.exe"`

func workerSignals() []os.Signal { return []os.Signal{os.Interrupt, syscall.SIGTERM} }

func findCodex() (string, error) { return winutil.ResolveExecutable("codex") }

func privateDirectory(root string) error { return winutil.PrivateDirectory(root) }

func privatePath(path string, _ os.FileInfo) bool { return winutil.PrivatePath(path) }

func profileRoot() (string, error) {
	dir, err := os.UserCacheDir() // LocalAppData on Windows
	if err != nil || !filepath.IsAbs(dir) {
		return "", errors.New("Cannot locate LocalAppData")
	}
	if defaultOrigin == productionOrigin {
		return filepath.Join(dir, "Dayguild.com"), nil
	}
	if defaultOrigin == "https://app.dev.teraniq.com" {
		return filepath.Join(dir, "Dayguild Preview"), nil
	}
	return filepath.Join(dir, "Dayguild"), nil
}

func pairingToken(ctx context.Context) (string, error) {
	tty, err := os.Open("CONIN$")
	if err != nil {
		return "", errors.New("Pair from an interactive terminal")
	}
	defer tty.Close()
	handle := windows.Handle(tty.Fd())
	var mode uint32
	if windows.GetConsoleMode(handle, &mode) != nil || windows.SetConsoleMode(handle, (mode|windows.ENABLE_LINE_INPUT)&^windows.ENABLE_ECHO_INPUT) != nil {
		return "", errors.New("Unable to hide input")
	}
	defer windows.SetConsoleMode(handle, mode)
	fmt.Print("Paste the pairing token (hidden) and press Enter: ")
	defer fmt.Println()
	return readLine(ctx, tty)
}

func openBrowser(link string) {
	target, err := windows.UTF16PtrFromString(link)
	if err == nil {
		err = windows.ShellExecute(0, nil, target, nil, nil, windows.SW_SHOWNORMAL)
	}
	if err != nil {
		fmt.Println("Open the link above in your browser.")
	}
}

func messageBox(message string, flags uint32) int32 {
	title, _ := windows.UTF16PtrFromString("Dayguild Connect")
	body, err := windows.UTF16PtrFromString(message)
	if err != nil {
		return 0
	}
	result, _ := windows.MessageBox(0, body, title, flags)
	return result
}

func dialog(message string) { messageBox(message, windows.MB_OK) }

func confirmStartup(ctx context.Context) bool {
	const idYes = 6
	return ctx.Err() == nil && messageBox("Dayguild linked. Return to Dayguild in your browser to finish Codex sign-in. Keep this window open while working.\n\nStart Dayguild Connect whenever you sign in to Windows? Authorized work can use your Codex allowance in the background. Keep this folder in place.", windows.MB_YESNO|windows.MB_DEFBUTTON2) == idYes
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runName = "Dayguild Connect"

func loginCommand(self string) (string, error) {
	if !filepath.IsAbs(self) || strings.ContainsAny(self, "\r\n\x00\"") {
		return "", usage
	}
	command := `"` + self + `" login`
	if len(windows.StringToUTF16(command)) > 260 {
		return "", errors.New("Move Dayguild Connect to a shorter path before enabling startup")
	}
	return command, nil
}

func startup(action string) error {
	switch action {
	case "enable":
		root, err := profileRoot()
		if err != nil {
			return err
		}
		if _, err := load(root, ""); err != nil {
			return err
		}
		self, err := os.Executable()
		if err != nil {
			return err
		}
		command, err := loginCommand(self)
		if err != nil {
			return err
		}
		key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer key.Close()
		if err := key.SetStringValue(runName, command); err != nil {
			return err
		}
		fmt.Println("Automatic startup enabled at your next login.")
	case "disable":
		key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err == nil {
			defer key.Close()
			err = key.DeleteValue(runName)
		}
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		fmt.Println("Automatic startup disabled. Stop any foreground worker separately.")
	default:
		return usage
	}
	return nil
}

func startupEnabled(self string) bool {
	want, err := loginCommand(self)
	if err != nil {
		return false
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetStringValue(runName)
	return err == nil && strings.EqualFold(value, want)
}

func hidden(self, arg string) *exec.Cmd {
	cmd := exec.Command(self, arg)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}

// The short-lived login command releases the desktop console. The supervisor
// retries crashes but exits on clean shutdown, revocation or a missing pairing.
func platformLaunch(ctx context.Context, args []string) (bool, int) {
	if len(args) != 1 {
		return false, 0
	}
	switch args[0] {
	case "supervised":
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		// The supervisor owns the write end. EOF stops the worker even if it crashes.
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); cancel() }()
		return true, launch(ctx, []string{"background"})
	case "login", "supervise":
		self, err := os.Executable()
		if err != nil {
			return true, 1
		}
		if args[0] == "login" {
			if !startupEnabled(self) {
				return true, 0
			}
			cmd := hidden(self, "supervise")
			if cmd.Start() != nil {
				return true, 1
			}
			_ = cmd.Process.Release()
			return true, 0
		}
		for ctx.Err() == nil && startupEnabled(self) {
			if superviseOnce(ctx, self) == nil {
				return true, 0
			}
			select {
			case <-ctx.Done():
				return true, 0
			case <-time.After(30 * time.Second):
			}
		}
		return true, 0
	}
	return false, 0
}

func superviseOnce(ctx context.Context, self string) error {
	cmd := hidden(self, "supervised")
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer pipe.Close()
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-ticker.C:
			if startupEnabled(self) {
				continue
			}
		case <-ctx.Done():
		}
		_ = pipe.Close()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		return nil
	}
}
