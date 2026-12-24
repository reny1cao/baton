package client

import (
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
