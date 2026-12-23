package client

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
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

// parentArgs is how the program that started this one was started. A shell may stand in between.
func parentArgs() (args []string) {
	pid := os.Getppid()
	for range 3 {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			return
		}
		args = append(args, strings.Split(string(data), "\x00")...)
		stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		rest := string(stat[strings.LastIndexByte(string(stat), ')')+1:])
		if _, err := fmt.Sscanf(rest, " %s %d", new(string), &pid); err != nil {
			return
		}
	}
	return
}

func terminalColors() bool { return true }
