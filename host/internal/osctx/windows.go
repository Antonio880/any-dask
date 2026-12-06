//go:build windows

package osctx

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32Ctx               = syscall.NewLazyDLL("user32.dll")
	procGetForegroundWindow = user32Ctx.NewProc("GetForegroundWindow")
	procGetWindowTextW      = user32Ctx.NewProc("GetWindowTextW")
	procEnumWindows         = user32Ctx.NewProc("EnumWindows")
	procIsWindowVisible     = user32Ctx.NewProc("IsWindowVisible")
	procIsIconic            = user32Ctx.NewProc("IsIconic")
	procShowWindowCtx       = user32Ctx.NewProc("ShowWindow")
	procSetForegroundWindow = user32Ctx.NewProc("SetForegroundWindow")
	procBringWindowToTop    = user32Ctx.NewProc("BringWindowToTop")
)

const swRestore = 9

func ActiveWindowTitle() string {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return ""
	}
	return getWindowTitle(hwnd)
}

func getWindowTitle(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf[:n]))
}

// ListOpenWindows returns titles of visible top-level desktop windows so the AI knows what apps are open.
func ListOpenWindows() []string {
	var titles []string
	seen := make(map[string]bool)
	cb := syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		t := getWindowTitle(hwnd)
		if t == "" || t == "AnyDask Liquid Glass" || t == "Program Manager" || seen[t] {
			return 1
		}
		seen[t] = true
		titles = append(titles, t)
		if len(titles) >= 18 {
			return 0
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return titles
}

// FocusWindow brings the first visible window whose title contains query (case-insensitive) to the foreground.
func FocusWindow(query string) (string, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return "", fmt.Errorf("termo de janela vazio")
	}
	var matchedHwnd uintptr
	var matchedTitle string
	cb := syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		t := getWindowTitle(hwnd)
		if t == "" || t == "AnyDask Liquid Glass" {
			return 1
		}
		if strings.Contains(strings.ToLower(t), q) {
			matchedHwnd = hwnd
			matchedTitle = t
			return 0
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	if matchedHwnd == 0 {
		return "", fmt.Errorf("nenhuma janela encontrada contendo %q", query)
	}
	iconic, _, _ := procIsIconic.Call(matchedHwnd)
	if iconic != 0 {
		_, _, _ = procShowWindowCtx.Call(matchedHwnd, swRestore)
	}
	_, _, _ = procBringWindowToTop.Call(matchedHwnd)
	_, _, _ = procSetForegroundWindow.Call(matchedHwnd)
	return matchedTitle, nil
}

func SetClipboard(text string) error {
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", "Set-Clipboard -Value ([Console]::In.ReadToEnd())")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
