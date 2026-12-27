package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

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

// Use a noninteractive task under the pairing account. No user password,
// worker token or shell command is included in the action. The boot trigger
// and unlimited execution time keep the worker independent of logon sessions.
const taskScript = `
$ErrorActionPreference = 'Stop'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$name = 'Dayguild Connect ' + $identity.User.Value
if ($env:DAYGUILD_SERVICE_ACTION -eq 'start') {
    $task = Get-ScheduledTask -TaskPath '\' | Where-Object { $_.TaskName -eq $name }
    if ($task -and $task.State -eq 'Running' -and $task.Actions.Execute -eq $env:DAYGUILD_SERVICE_EXE) { exit 0 }
}
$manage = {
param($sid, $mode, $pathData)
$ErrorActionPreference = 'Stop'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
if ($identity.User.Value -ne $sid) { throw 'Use the same account that paired Connect.' }
$name = 'Dayguild Connect ' + $sid
$task = Get-ScheduledTask -TaskPath '\' | Where-Object { $_.TaskName -eq $name }
if ($task) {
    Stop-ScheduledTask -InputObject $task
    if ($mode -eq 'disable') {
        Unregister-ScheduledTask -InputObject $task -Confirm:$false
    }
}
if ($mode -eq 'disable') { exit 0 }
$principal = New-ScheduledTaskPrincipal -UserId $identity.Name -LogonType S4U -RunLevel Limited
$exe = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($pathData))
$action = New-ScheduledTaskAction -Execute $exe -Argument 'background'
$trigger = New-ScheduledTaskTrigger -AtStartup
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName $name -TaskPath '\' -Action $action -Principal $principal -Trigger $trigger -Settings $settings -Force | Out-Null
Start-ScheduledTask -TaskName $name -TaskPath '\'
}
# Only registration needs elevation. Pass the file name as data, and check
# that the account approving the system prompt is the pairing account.
$mode = $env:DAYGUILD_SERVICE_ACTION
$pathData = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes([string]$env:DAYGUILD_SERVICE_EXE))
if ((New-Object Security.Principal.WindowsPrincipal($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    & $manage $identity.User.Value $mode $pathData
} else {
    $arguments = '-NoProfile -NonInteractive -Command "& {' + $manage.ToString() + '} ' + $identity.User.Value + ' ' + $mode + ' ' + $pathData + '"'
    $child = Start-Process -FilePath (Join-Path $PSHOME 'powershell.exe') -ArgumentList $arguments -Verb RunAs -Wait -PassThru
    exit $child.ExitCode
}
`

func manageService(ctx context.Context, self string, refresh bool) error {
	action := "start"
	if self == "" {
		action = "disable"
	} else if !filepath.IsAbs(self) || strings.ContainsAny(self, "\r\n\x00\"%") {
		return usage
	} else if refresh {
		action = "restart"
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// Migrate the old sign-in supervisor, which observes deletion of its Run value.
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err == nil {
		defer key.Close()
		err = key.DeleteValue("Dayguild Connect")
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", taskScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Env = append(os.Environ(), "DAYGUILD_SERVICE_ACTION="+action, "DAYGUILD_SERVICE_EXE="+self)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Windows Task Scheduler requires permission to create a startup task and log on as a batch job. Retry from an administrator PowerShell under the same Windows account: %w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func processAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	status, err := windows.WaitForSingleObject(handle, 0)
	return err == nil && status == uint32(windows.WAIT_TIMEOUT)
}
