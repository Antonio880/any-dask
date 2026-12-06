//go:build darwin

package osctx

/*
#cgo LDFLAGS: -framework ApplicationServices -framework CoreFoundation -framework Cocoa
#include <ApplicationServices/ApplicationServices.h>
#include <CoreFoundation/CoreFoundation.h>
#include <string.h>
#include <time.h>

typedef struct {
    int id;
    char role[32];
    char name[96];
    int x;
    int y;
    int w;
    int h;
} MacAXElem;

typedef struct {
    AXUIElementRef el;
    int depth;
} AXQueueNode;

static int64_t nowMs(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static void cfStrToBuf(CFTypeRef ref, char *buf, size_t bufSz) {
    buf[0] = '\0';
    if (!ref || CFGetTypeID(ref) != CFStringGetTypeID()) return;
    CFStringGetCString((CFStringRef)ref, buf, (CFIndex)bufSz, kCFStringEncodingUTF8);
}

static int roleWanted(const char *r) {
    return strcmp(r, "AXButton") == 0 ||
           strcmp(r, "AXRadioButton") == 0 ||
           strcmp(r, "AXTab") == 0 ||
           strcmp(r, "AXLink") == 0 ||
           strcmp(r, "AXTextField") == 0 ||
           strcmp(r, "AXTextArea") == 0 ||
           strcmp(r, "AXCheckBox") == 0 ||
           strcmp(r, "AXMenuItem") == 0 ||
           strcmp(r, "AXMenuButton") == 0 ||
           strcmp(r, "AXPopUpButton") == 0;
}

static int bfsAX(AXUIElementRef root, int maxOut, MacAXElem *out) {
    if (!root) return 0;
    enum { QCAP = 1024 };
    AXQueueNode queue[QCAP];
    int head = 0, tail = 0;
    int count = 0, visited = 0;
    int64_t deadline = nowMs() + 400;

    CFRetain(root);
    queue[tail].el = root;
    queue[tail].depth = 0;
    tail++;

    while (head < tail && count < maxOut && visited < 750 && nowMs() < deadline) {
        AXUIElementRef el = queue[head].el;
        int depth = queue[head].depth;
        head++;
        visited++;

        CFTypeRef roleRef = NULL;
        char role[32] = {0};
        if (AXUIElementCopyAttributeValue(el, kAXRoleAttribute, &roleRef) == kAXErrorSuccess && roleRef) {
            cfStrToBuf(roleRef, role, sizeof(role));
            CFRelease(roleRef);
        }

        if (roleWanted(role)) {
            char name[96] = {0};
            CFTypeRef titleRef = NULL;
            if (AXUIElementCopyAttributeValue(el, kAXTitleAttribute, &titleRef) == kAXErrorSuccess && titleRef) {
                cfStrToBuf(titleRef, name, sizeof(name));
                CFRelease(titleRef);
            }
            if (name[0] == '\0') {
                CFTypeRef descRef = NULL;
                if (AXUIElementCopyAttributeValue(el, kAXDescriptionAttribute, &descRef) == kAXErrorSuccess && descRef) {
                    cfStrToBuf(descRef, name, sizeof(name));
                    CFRelease(descRef);
                }
            }
            if (name[0] != '\0') {
                CFTypeRef posRef = NULL, sizeRef = NULL;
                CGPoint pt = CGPointZero;
                CGSize sz = CGSizeZero;
                int hasPos = (AXUIElementCopyAttributeValue(el, kAXPositionAttribute, &posRef) == kAXErrorSuccess && posRef && AXValueGetValue((AXValueRef)posRef, kAXValueCGPointType, &pt));
                int hasSz  = (AXUIElementCopyAttributeValue(el, kAXSizeAttribute, &sizeRef) == kAXErrorSuccess && sizeRef && AXValueGetValue((AXValueRef)sizeRef, kAXValueCGSizeType, &sz));
                if (posRef) CFRelease(posRef);
                if (sizeRef) CFRelease(sizeRef);

                if (hasPos && hasSz && sz.width >= 8 && sz.height >= 8) {
                    MacAXElem *dst = &out[count];
                    dst->id = count + 1;
                    strncpy(dst->role, role + (strncmp(role, "AX", 2) == 0 ? 2 : 0), sizeof(dst->role) - 1);
                    dst->role[sizeof(dst->role) - 1] = '\0';
                    strncpy(dst->name, name, sizeof(dst->name) - 1);
                    dst->name[sizeof(dst->name) - 1] = '\0';
                    dst->x = (int)(pt.x + sz.width * 0.5);
                    dst->y = (int)(pt.y + sz.height * 0.5);
                    dst->w = (int)sz.width;
                    dst->h = (int)sz.height;
                    count++;
                }
            }
        }

        if (depth < 14 && count < maxOut) {
            CFTypeRef childrenRef = NULL;
            if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &childrenRef) == kAXErrorSuccess && childrenRef) {
                if (CFGetTypeID(childrenRef) == CFArrayGetTypeID()) {
                    CFArrayRef arr = (CFArrayRef)childrenRef;
                    CFIndex n = CFArrayGetCount(arr);
                    if (n > 60) n = 60;
                    for (CFIndex i = 0; i < n && tail < QCAP; i++) {
                        AXUIElementRef child = (AXUIElementRef)CFArrayGetValueAtIndex(arr, i);
                        if (child) {
                            CFRetain(child);
                            queue[tail].el = child;
                            queue[tail].depth = depth + 1;
                            tail++;
                        }
                    }
                }
                CFRelease(childrenRef);
            }
        }
        CFRelease(el);
    }

    while (head < tail) {
        CFRelease(queue[head].el);
        head++;
    }
    return count;
}

static int macInspectFrontApp(pid_t pid, MacAXElem *out, int maxOut) {
    if (pid <= 0) return 0;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (!app) return 0;

    int count = 0;
    CFTypeRef winRef = NULL;
    if (AXUIElementCopyAttributeValue(app, kAXFocusedWindowAttribute, &winRef) == kAXErrorSuccess && winRef) {
        count = bfsAX((AXUIElementRef)winRef, maxOut, out);
        CFRelease(winRef);
    } else {
        count = bfsAX(app, maxOut, out);
    }
    CFRelease(app);
    return count;
}
*/
import "C"

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func ActiveWindowTitle() string {
	script := `tell application "System Events" to get name of first application process whose frontmost is true`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func frontmostPID() int {
	script := `tell application "System Events" to get unix id of first application process whose frontmost is true`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return pid
}

func ListOpenWindows() []string {
	script := `tell application "System Events" to get name of every application process whose background only is false`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return nil
	}
	parts := strings.Split(strings.TrimSpace(string(out)), ",")
	var res []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			res = append(res, p)
		}
	}
	return res
}

func FocusWindow(query string) (string, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return "", fmt.Errorf("termo vazio")
	}
	apps := ListOpenWindows()
	target := query
	for _, a := range apps {
		if strings.Contains(strings.ToLower(a), q) {
			target = a
			break
		}
	}
	if strings.Contains(q, "chrome") && !strings.Contains(strings.ToLower(target), "google") {
		target = "Google Chrome"
	}
	script := fmt.Sprintf(`tell application %q to activate`, target)
	if err := exec.Command("osascript", "-e", script).Run(); err != nil {
		return "", fmt.Errorf("não foi possível focar %q: %w", target, err)
	}
	return target, nil
}

// Warmup is a no-op on macOS since AXUIElement runs directly in-process via CGo.
func Warmup() {}

// InspectUIElements walks macOS native AXUIElement tree of the frontmost window (~10-25ms in CGo).
func InspectUIElements(maxElements int, timeout time.Duration) []UIElement {
	if maxElements <= 0 || maxElements > 64 {
		maxElements = 60
	}
	pid := frontmostPID()
	if pid <= 0 {
		return nil
	}
	var buf [64]C.MacAXElem
	n := int(C.macInspectFrontApp(C.pid_t(pid), &buf[0], C.int(maxElements)))
	if n <= 0 {
		return nil
	}
	out := make([]UIElement, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, UIElement{
			ID:   int(buf[i].id),
			Type: C.GoString(&buf[i].role[0]),
			Name: C.GoString(&buf[i].name[0]),
			X:    int(buf[i].x),
			Y:    int(buf[i].y),
			W:    int(buf[i].w),
			H:    int(buf[i].h),
		})
	}
	return out
}

func SetClipboard(text string) error {
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
