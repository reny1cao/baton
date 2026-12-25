package client

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/reny1cao/baton/assets"
)

func computerName() string { return hostName() }

func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == 259 // still active
}

// Windows shows a notification under a name and icon it finds in the registry. A
// place of our own there needs no admin rights. Without it, PowerShell's is used.
const registryKey = `HKCU:\Software\Classes\AppUserModelId\` + BundleID
const toast = `$ErrorActionPreference = 'Stop'
$id = '` + BundleID + `'
$k = '` + registryKey + `'
try {
  if (-not (Test-Path $k)) { [void](New-Item $k -Force) }
  Set-ItemProperty $k DisplayName 'Baton'
  Set-ItemProperty $k IconUri $env:BATON_ICON
} catch { $id = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe' }
$m = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
$x = $m::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$t = $x.GetElementsByTagName('text')
[void]$t.Item(0).AppendChild($x.CreateTextNode($env:BATON_TITLE))
[void]$t.Item(1).AppendChild($x.CreateTextNode($env:BATON_BODY))
$m::CreateToastNotifier($id).Show([Windows.UI.Notifications.ToastNotification]::new($x))`

func powershell(script string, env ...string) error {
	return quietly("powershell.exe", append(os.Environ(), env...), "-NoProfile", "-NonInteractive", "-Command", script)
}

func popup(title, body string) error {
	icon := Home("baton.png")
	if data, _ := os.ReadFile(icon); !bytes.Equal(data, assets.PNG) {
		_ = writePrivate(icon, assets.PNG)
	}
	return powershell(toast, "BATON_TITLE="+title, "BATON_BODY="+body, "BATON_ICON="+icon)
}

// forgetPopups undoes what showing notifications left outside Baton's own folder.
func forgetPopups() { _ = powershell(`Remove-Item '` + registryKey + `' -Recurse`) }

// terminalColors turns them on: Windows consoles have them, and off until asked.
func terminalColors() bool {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	return windows.GetConsoleMode(h, &mode) == nil && windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}

// The menu bar is only on a Mac so far.
func inApp() bool                  { return false }
func startDesk() (bool, error)     { return false, nil }
func showDesk() bool               { return false }
func RunDesk(version string) error { return errors.New("Only a Mac has Baton in its menu bar.") }
func SayFromApp() error            { return errors.New("Only a Mac has an app for this.") }
