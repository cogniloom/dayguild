//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const codexName = "codex"
const workerCommand = "./dayguild-worker"

func workerSignals() []os.Signal {
	syscall.Umask(0077)
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
}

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

func manageService(ctx context.Context, self string, refresh bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	uid := strconv.Itoa(os.Getuid())
	if runtime.GOOS == "darwin" {
		return macService(ctx, home, uid, self, refresh)
	}
	if runtime.GOOS != "linux" {
		return errors.New("Dayguild Connect requires Linux with systemd, macOS or Windows")
	}
	return linuxService(home, uid, self, refresh, func(program string, args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "/usr/bin/"+program, args...).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%s %s: %w (%s)", program, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	})
}

func linuxService(home, uid, self string, refresh bool, run func(string, ...string) (string, error)) error {
	ctl := func(args ...string) error {
		_, err := run("systemctl", append([]string{"--user"}, args...)...)
		return err
	}
	path := filepath.Join(home, ".config", "systemd", "user", unit)
	if self == "" {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return nil
		}
		if err := ctl("disable", "--now", unit); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		return ctl("daemon-reload")
	}
	_, body, err := startupFile("linux", home, self, "", uid)
	if err != nil {
		return err
	}
	if err := ctl("show", "--property=Version"); err != nil {
		return fmt.Errorf("a systemd user session is required. Check your SSH login or use the Docker runner: %w", err)
	}
	// A user unit alone is torn down on last logout. Lingering is account-wide,
	// so never revoke it when uninstalling this one service.
	linger := func() bool {
		value, err := run("loginctl", "show-user", uid, "--property=Linger", "--value")
		return err == nil && value == "yes"
	}
	if !linger() {
		fmt.Println("Enabling systemd lingering for this user so services survive logout.")
		if _, err := run("loginctl", "enable-linger", uid); err != nil || !linger() {
			return fmt.Errorf("ask an administrator to enable lingering with loginctl enable-linger %s", uid)
		}
	}
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if string(old) != body {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := writePrivate(path, []byte(body)); err != nil {
			return err
		}
		refresh = true
	}
	if err := ctl("daemon-reload"); err != nil {
		return err
	}
	if err := ctl("enable", unit); err != nil {
		return err
	}
	action := "start"
	if refresh {
		action = "restart"
	}
	if err := ctl(action, unit); err != nil {
		return err
	}
	return ctl("is-active", "--quiet", unit)
}

// The system domain survives both SSH and GUI logout. Only the fixed
// launchd configuration is installed as root. The worker runs as its owner.
func macService(ctx context.Context, home, uid, self string, refresh bool) error {
	account, err := user.Current()
	if err != nil {
		return err
	}
	if uid == "0" || account.Uid != uid || account.Username == "" || account.HomeDir != home {
		return errors.New("Run Dayguild Connect as your regular user with your normal home directory")
	}
	label := macLabel + "." + uid
	target := "system/" + label
	path := "/Library/LaunchDaemons/" + label + ".plist"
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// Retire the login-only agent from earlier installations.
	agent := filepath.Join(home, "Library", "LaunchAgents", macLabel+".plist")
	if _, err := os.Lstat(agent); err == nil {
		domain := "gui/" + uid + "/" + macLabel
		if exec.CommandContext(ctx, "/bin/launchctl", "print", domain).Run() == nil {
			if err := exec.CommandContext(ctx, "/bin/launchctl", "bootout", domain).Run(); err != nil {
				return err
			}
		}
		if err := os.Remove(agent); err != nil {
			return err
		}
	}
	// target and path contain only constants and the decimal OS uid.
	script := "set -e\nif /bin/launchctl print " + target + " >/dev/null 2>&1; then /bin/launchctl bootout " + target + "; fi\n"
	if self == "" {
		if old == nil {
			return nil
		}
		script += "/bin/rm -f " + path
	} else {
		_, body, err := startupFile("darwin", home, self, account.Username, uid)
		if err != nil {
			return err
		}
		if !refresh && string(old) == body && exec.CommandContext(ctx, "/bin/launchctl", "print", target).Run() == nil {
			return nil
		}
		// Avoid installing from a user-writable temporary path. The only
		// variable data in this shell literal is XML-escaped, including quotes.
		script += "tmp=$(/usr/bin/mktemp " + path + ".XXXXXXXX)\n" +
			"/usr/bin/printf '%s' '" + strings.ReplaceAll(body, "'", "'\\''") + "' > \"$tmp\"\n" +
			"/usr/bin/plutil -lint \"$tmp\" >/dev/null\n/bin/chmod 644 \"$tmp\"\n/bin/mv -f \"$tmp\" " + path + "\n" +
			"/bin/launchctl enable " + target + "\n/bin/launchctl bootstrap system " + path
	}
	var cmd *exec.Cmd
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("DAYGUILD_HEADLESS") == "1" {
		cmd = exec.CommandContext(ctx, "/usr/bin/sudo", "/bin/sh", "-c", script)
		cmd.Stdin = os.Stdin
	} else {
		cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `on run argv
do shell script (item 1 of argv) with administrator privileges
end run`, script)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("administrator approval is required to manage the Dayguild LaunchDaemon: %w", err)
	}
	return nil
}

func processAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }
