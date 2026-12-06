//go:build windows

package osctx

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32Ctx                = syscall.NewLazyDLL("user32.dll")
	kernel32Ctx              = syscall.NewLazyDLL("kernel32.dll")
	procGetForegroundWindow  = user32Ctx.NewProc("GetForegroundWindow")
	procGetWindowTextW       = user32Ctx.NewProc("GetWindowTextW")
	procEnumWindows          = user32Ctx.NewProc("EnumWindows")
	procIsWindowVisible      = user32Ctx.NewProc("IsWindowVisible")
	procIsIconic             = user32Ctx.NewProc("IsIconic")
	procShowWindowCtx        = user32Ctx.NewProc("ShowWindow")
	procSetForegroundWindow  = user32Ctx.NewProc("SetForegroundWindow")
	procBringWindowToTop     = user32Ctx.NewProc("BringWindowToTop")
	procGetWindowThreadPID   = user32Ctx.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput    = user32Ctx.NewProc("AttachThreadInput")
	procKeybdEvent           = user32Ctx.NewProc("keybd_event")
	procGetCurrentThreadID   = kernel32Ctx.NewProc("GetCurrentThreadId")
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

// FocusWindow reliably brings the first visible window whose title contains query to the foreground,
// attaching thread input to overcome Windows Foreground Lock restrictions.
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

	fgHwnd, _, _ := procGetForegroundWindow.Call()
	curTID, _, _ := procGetCurrentThreadID.Call()
	fgTID, _, _ := procGetWindowThreadPID.Call(fgHwnd, 0)
	dstTID, _, _ := procGetWindowThreadPID.Call(matchedHwnd, 0)

	// Attach thread input briefly so Windows grants foreground activation cleanly
	if fgTID != 0 && fgTID != curTID {
		_, _, _ = procAttachThreadInput.Call(curTID, fgTID, 1)
	}
	if dstTID != 0 && dstTID != curTID {
		_, _, _ = procAttachThreadInput.Call(curTID, dstTID, 1)
	}

	// Send a brief ALT key release to unlock foreground focus if restricted
	_, _, _ = procKeybdEvent.Call(0x12, 0, 0x0002, 0)

	iconic, _, _ := procIsIconic.Call(matchedHwnd)
	if iconic != 0 {
		_, _, _ = procShowWindowCtx.Call(matchedHwnd, swRestore)
	}
	_, _, _ = procBringWindowToTop.Call(matchedHwnd)
	_, _, _ = procSetForegroundWindow.Call(matchedHwnd)

	if dstTID != 0 && dstTID != curTID {
		_, _, _ = procAttachThreadInput.Call(curTID, dstTID, 0)
	}
	if fgTID != 0 && fgTID != curTID {
		_, _, _ = procAttachThreadInput.Call(curTID, fgTID, 0)
	}

	return matchedTitle, nil
}

func SetClipboard(text string) error {
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", "Set-Clipboard -Value ([Console]::In.ReadToEnd())")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// Persistent compiled-C# Windows UI Automation worker (~30-90ms BFS scan, zero external DLLs).
var uiaScript = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, WindowsBase
Add-Type -ReferencedAssemblies UIAutomationClient, UIAutomationTypes, WindowsBase -TypeDefinition @"
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;
using System.Windows;
using System.Windows.Automation;

public class AnyDaskUIA {
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();

    static readonly HashSet<string> Wanted = new HashSet<string> {
        "Button", "TabItem", "Hyperlink", "MenuItem", "Edit",
        "ComboBox", "CheckBox", "RadioButton", "ListItem", "TreeItem", "Slider"
    };

    struct Node {
        public AutomationElement El;
        public int Depth;
    }

    static string Esc(string s) {
        if (string.IsNullOrEmpty(s)) return "";
        var sb = new StringBuilder(s.Length);
        int limit = Math.Min(s.Length, 70);
        for (int i = 0; i < limit; i++) {
            char c = s[i];
            if (c == '\\') sb.Append("\\\\");
            else if (c == '"') sb.Append("\\\"");
            else if (c == '\r' || c == '\n' || c == '\t') sb.Append(' ');
            else if (c >= 32) sb.Append(c);
        }
        return sb.ToString().Trim();
    }

    public static void Init() {
        try { SetProcessDPIAware(); } catch {}
    }

    public static string Scan(int maxCount) {
        try {
            IntPtr hwnd = GetForegroundWindow();
            if (hwnd == IntPtr.Zero) return "[]";
            AutomationElement root = AutomationElement.FromHandle(hwnd);
            if (root == null) return "[]";

            var walker = TreeWalker.ControlViewWalker;
            var outList = new List<string>();
            var seen = new HashSet<string>();
            var queue = new Queue<Node>();
            queue.Enqueue(new Node { El = root, Depth = 0 });

            var sw = Stopwatch.StartNew();
            int id = 1;
            int visited = 0;

            while (queue.Count > 0 && outList.Count < maxCount && visited < 1200 && sw.ElapsedMilliseconds < 480) {
                var item = queue.Dequeue();
                visited++;
                try {
                    var cur = item.El.Current;
                    if (item.Depth > 0 && cur.IsOffscreen) continue;
                    string ct = cur.ControlType.ProgrammaticName.Replace("ControlType.", "");
                    if (Wanted.Contains(ct)) {
                        string name = Esc(cur.Name);
                        Rect r = cur.BoundingRectangle;
                        if (name.Length > 0 && !double.IsInfinity(r.X) && !double.IsInfinity(r.Y) && r.Width >= 8 && r.Height >= 8) {
                            int cx = (int)(r.X + r.Width * 0.5);
                            int cy = (int)(r.Y + r.Height * 0.5);
                            string key = ct + "|" + name + "|" + (cx / 8) + "|" + (cy / 8);
                            if (seen.Add(key)) {
                                int rw = (int)r.Width;
                                int rh = (int)r.Height;
                                outList.Add("{\"id\":" + id + ",\"type\":\"" + ct + "\",\"name\":\"" + name + "\",\"x\":" + cx + ",\"y\":" + cy + ",\"w\":" + rw + ",\"h\":" + rh + "}");
                                id++;
                            }
                        }
                    }
                    if (item.Depth < 16 && outList.Count < maxCount) {
                        var child = walker.GetFirstChild(item.El);
                        int childCount = 0;
                        while (child != null && childCount < 60 && queue.Count < 1600) {
                            queue.Enqueue(new Node { El = child, Depth = item.Depth + 1 });
                            child = walker.GetNextSibling(child);
                            childCount++;
                        }
                    }
                } catch {}
            }
            return "[" + string.Join(",", outList) + "]";
        } catch {
            return "[]";
        }
    }
}
"@
[AnyDaskUIA]::Init()
$ErrorActionPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
[Console]::Out.WriteLine("READY")
[Console]::Out.Flush()
while ($true) {
    $line = [Console]::In.ReadLine()
    if ($null -eq $line) { break }
    $n = 60
    if ($line -match '^\d+$') { $n = [int]$line }
    $json = [AnyDaskUIA]::Scan($n)
    [Console]::Out.WriteLine($json)
    [Console]::Out.Flush()
}
`

type winUIAWorker struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	ready  bool
}

var defaultUIA = &winUIAWorker{}

func (w *winUIAWorker) ensureStarted() error {
	if w.ready && w.cmd != nil && w.cmd.Process != nil {
		return nil
	}
	w.resetLocked()
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", uiaScript)
	inPipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(outPipe, 64*1024)

	readyCh := make(chan bool, 1)
	go func() {
		line, err := reader.ReadString('\n')
		readyCh <- (err == nil && strings.TrimSpace(line) == "READY")
	}()

	select {
	case ok := <-readyCh:
		if !ok {
			_ = cmd.Process.Kill()
			log.Printf("[osctx/uia] worker failed startup")
			return fmt.Errorf("uia worker failed startup")
		}
	case <-time.After(6 * time.Second):
		_ = cmd.Process.Kill()
		log.Printf("[osctx/uia] worker startup timeout")
		return fmt.Errorf("uia worker startup timeout")
	}

	w.cmd = cmd
	w.stdin = inPipe
	w.stdout = reader
	w.ready = true
	log.Printf("[osctx/uia] Windows UI Automation worker READY")
	return nil
}

func (w *winUIAWorker) resetLocked() {
	if w.cmd != nil && w.cmd.Process != nil {
		_ = w.cmd.Process.Kill()
		_ = w.cmd.Wait()
	}
	w.cmd = nil
	w.stdin = nil
	w.stdout = nil
	w.ready = false
}

// Warmup starts and compiles the persistent Windows UIA worker in the background at host boot
// so the very first AI request scans elements in ~35ms instead of waiting for C# compilation.
func Warmup() {
	defaultUIA.mu.Lock()
	defer defaultUIA.mu.Unlock()
	_ = defaultUIA.ensureStarted()
}

// InspectUIElements scans interactive UI controls of the active foreground window using Windows UI Automation.
func InspectUIElements(maxElements int, timeout time.Duration) []UIElement {
	if maxElements <= 0 {
		maxElements = 60
	}
	if timeout <= 0 {
		timeout = 750 * time.Millisecond
	}

	defaultUIA.mu.Lock()
	defer defaultUIA.mu.Unlock()

	if err := defaultUIA.ensureStarted(); err != nil {
		return nil
	}

	if _, err := fmt.Fprintf(defaultUIA.stdin, "%d\n", maxElements); err != nil {
		defaultUIA.resetLocked()
		return nil
	}

	resCh := make(chan string, 1)
	go func() {
		line, err := defaultUIA.stdout.ReadString('\n')
		if err != nil {
			resCh <- ""
			return
		}
		resCh <- strings.TrimSpace(line)
	}()

	select {
	case raw := <-resCh:
		if raw == "" || raw == "[]" {
			return nil
		}
		var els []UIElement
		if err := json.Unmarshal([]byte(raw), &els); err != nil {
			return nil
		}
		return els
	case <-time.After(timeout):
		defaultUIA.resetLocked()
		return nil
	}
}
