//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

const codexName = "codex"
const workerCommand = "./dayguild-worker"

func workerSignals() []os.Signal {
	syscall.Umask(0077)
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
}

func platformLaunch(context.Context, []string) (bool, int) { return false, 0 }

func findCodex() (string, error) { return exec.LookPath(codexName) }

func privateDirectory(root string) error { return os.MkdirAll(root, 0700) }

func privatePath(_ string, st os.FileInfo) bool { return st.Mode().Perm()&0077 == 0 }

func openBrowser(link string) {
	opener := "/usr/bin/xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "/usr/bin/open"
	}
	_ = exec.Command(opener, link).Run()
}

func profileRoot() (string, error) {
	home, err := os.UserHomeDir()
	folder := "dayguild"
	if defaultOrigin == productionOrigin {
		folder = "dayguild.com"
	} else if defaultOrigin == "https://app.dayguild.teraniq.com" {
		folder = "dayguild-production"
	}
	return filepath.Join(home, ".local", "share", folder), err
}

func dialog(message string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/osascript", "-e", `on run argv
display dialog (item 1 of argv) with title "Dayguild Connect" buttons {"OK"} default button 1 giving up after 600
end run`, message)
	case "linux":
		if _, err := os.Stat("/usr/bin/zenity"); err == nil {
			cmd = exec.Command("/usr/bin/zenity", "--info", "--no-markup", "--title=Dayguild Connect", "--text="+message)
		} else {
			args := []string{"Dayguild Connect", message}
			if self, err := os.Executable(); err == nil && bundledDigest != "" {
				args = append([]string{"--icon", filepath.Join(filepath.Dir(self), "dayguild.png")}, args...)
			}
			cmd = exec.Command("/usr/bin/notify-send", args...)
		}
	default:
		return
	}
	_ = cmd.Run()
}

func terminal(tty *os.File, args ...string) (string, error) {
	path := "/bin/stty"
	if _, err := os.Stat(path); err != nil {
		path = "/usr/bin/stty"
	}
	cmd := exec.Command(path, args...)
	cmd.Stdin = tty
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func pairingToken(ctx context.Context) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", errors.New("Pair from an interactive terminal")
	}
	defer tty.Close()
	saved, err := terminal(tty, "-g")
	if err != nil || saved == "" {
		return "", errors.New("Unable to read terminal settings")
	}
	if _, err := terminal(tty, "-echo"); err != nil {
		return "", errors.New("Unable to hide input")
	}
	defer func() { _, _ = terminal(tty, saved); fmt.Fprintln(tty) }()
	fmt.Fprint(tty, "Paste the pairing token (hidden) and press Return: ")
	return readLine(ctx, tty)
}

func startup(action string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return err
	}
	path, body, err := startupFile(runtime.GOOS, home, self)
	if err != nil {
		return err
	}
	switch action {
	case "enable":
		root, err := profileRoot()
		if err != nil {
			return err
		}
		if _, err := load(root, ""); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		file, err := os.CreateTemp(filepath.Dir(path), "dayguild-")
		if err != nil {
			return err
		}
		_, err = file.WriteString(body)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err := os.Rename(file.Name(), path); err != nil {
			return err
		}
		if runtime.GOOS == "linux" {
			if exec.Command("/usr/bin/systemctl", "--user", "daemon-reload").Run() != nil || exec.Command("/usr/bin/systemctl", "--user", "enable", "dayguild-connect.service").Run() != nil {
				_ = os.Remove(path)
				return errors.New("A per-user systemd session is required for automatic startup")
			}
		}
		fmt.Println("Automatic startup enabled at your next login.")
	case "disable":
		if runtime.GOOS == "linux" {
			_ = exec.Command("/usr/bin/systemctl", "--user", "disable", "--now", "dayguild-connect.service").Run()
		} else {
			_ = exec.Command("/bin/launchctl", "bootout", fmt.Sprintf("gui/%d/com.teraniq.dayguild.connect", os.Getuid())).Run()
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		fmt.Println("Automatic startup disabled. Stop any foreground worker separately.")
	default:
		return usage
	}
	return nil
}

func confirmStartup(ctx context.Context) bool {
	var prompt *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		prompt = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `display dialog "Start Dayguild Connect whenever you sign in to this Mac? This lets authorized work use your Codex allowance in the background. Keep the app in its current location." with title "Dayguild Connect" buttons {"Not now", "Start at login"} default button 1 cancel button 1`)
	case "linux":
		prompt = exec.CommandContext(ctx, "/usr/bin/zenity", "--question", "--title=Dayguild Connect", "--default-cancel", "--ok-label=Start at login", "--cancel-label=Not now", "--text=Start Dayguild Connect whenever you log in? Authorized work can use your Codex allowance in the background. Keep this folder in place.")
	default:
		return false
	}
	return prompt.Run() == nil
}
