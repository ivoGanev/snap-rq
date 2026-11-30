//go:build !windows

package selfupdate

import (
	"os/exec"
	"strconv"
	"syscall"
)

// RelaunchAfterExit opens the app at target once process pid has exited.
// It runs in its own session so it outlives the app quitting.
func RelaunchAfterExit(pid int, target string) error {
	cmd := exec.Command("/bin/sh", "-c",
		`while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; open -n "$2"`,
		"sh", strconv.Itoa(pid), target)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
