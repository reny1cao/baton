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

// The menu bar is only on a Mac so far.
func inApp() bool                  { return false }
func startDesk() (bool, error)     { return false, nil }
func showDesk() bool               { return false }
func RunDesk(version string) error { return errors.New("Only a Mac has Baton in its menu bar.") }
func SayFromApp() error            { return errors.New("Only a Mac has an app for this.") }
