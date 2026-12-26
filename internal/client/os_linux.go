package client

import (
	"errors"
	"os/exec"
	"syscall"
)

func computerName() string { return hostName() }

func popup(title, body string) error { return popupLinux(title, body) }
func forgetPopups()                  {}
func hideWindow(*exec.Cmd)           {}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func terminalColors() bool { return true }

// Linux has no one place for such an app. There the browser has the conversations, and its notifications.
const deskPlace = ""

func inApp() bool              { return false }
func startDesk() (bool, error) { return false, nil }
func showDesk() bool           { return false }
func RunDesk(version string) error {
	return errors.New("Only a Mac or Windows has this app. Open the browser: baton open")
}
func SayFromApp() error { return errors.New("Only a Mac has an app for this.") }
