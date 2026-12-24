//go:build !windows

package client

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// become turns this process into another program. Its id, its stdin and its stdout stay.
func become(program string, args, env []string) error { return syscall.Exec(program, args, env) }

// untilInput returns when stdin has something to read or is closed. It takes nothing from it.
var untilInput = func() bool {
	for {
		on := []unix.PollFd{{Fd: 0, Events: unix.POLLIN}}
		if _, err := unix.Poll(on, -1); err != unix.EINTR {
			return err == nil && on[0].Revents&unix.POLLNVAL == 0
		}
	}
}
