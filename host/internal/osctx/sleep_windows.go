//go:build windows

package osctx

import (
	"runtime"
	"time"
)

var procSetThreadExecutionState = kernel32Ctx.NewProc("SetThreadExecutionState")

const (
	esContinuous     uintptr = 0x80000000
	esSystemRequired uintptr = 0x00000001
)

// PreventSleep keeps Windows awake (network + Tailscale reachable 24/7) while still
// allowing the physical monitor to turn off normally to save power.
func PreventSleep() func() {
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		_, _, _ = procSetThreadExecutionState.Call(esContinuous | esSystemRequired)
		ticker := time.NewTicker(45 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				_, _, _ = procSetThreadExecutionState.Call(esContinuous | esSystemRequired)
			case <-done:
				_, _, _ = procSetThreadExecutionState.Call(esContinuous)
				return
			}
		}
	}()
	return func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
}
