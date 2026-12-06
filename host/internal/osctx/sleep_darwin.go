//go:build darwin

package osctx

import (
	"os"
	"os/exec"
	"strconv"
)

// PreventSleep keeps macOS awake (idle & AC sleep disabled) via native caffeinate bound to our PID
// while still allowing the display to sleep normally.
func PreventSleep() func() {
	cmd := exec.Command("caffeinate", "-i", "-s", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return func() {}
	}
	go func() { _ = cmd.Wait() }()
	return func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}
}
