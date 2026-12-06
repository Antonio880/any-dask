//go:build windows

package osctx

import (
	"testing"
	"time"
)

func TestWindowsUIAWorkerStartsCleanly(t *testing.T) {
	Warmup()
	defaultUIA.mu.Lock()
	ready := defaultUIA.ready
	defaultUIA.mu.Unlock()
	if !ready {
		t.Fatalf("expected Windows UI Automation worker to compile and reach READY state")
	}
	// Verify Scan responds cleanly without hanging (may return 0 elements in non-interactive shells)
	_ = InspectUIElements(20, 1*time.Second)
}
