//go:build darwin

package osctx

import (
	"fmt"
	"os/exec"
	"strings"
)

func ActiveWindowTitle() string {
	script := `tell application "System Events" to get name of first application process whose frontmost is true`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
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
	// Map common aliases like "chrome" -> "Google Chrome"
	if strings.Contains(q, "chrome") && !strings.Contains(strings.ToLower(target), "google") {
		target = "Google Chrome"
	}
	script := fmt.Sprintf(`tell application %q to activate`, target)
	if err := exec.Command("osascript", "-e", script).Run(); err != nil {
		return "", fmt.Errorf("não foi possível focar %q: %w", target, err)
	}
	return target, nil
}

func SetClipboard(text string) error {
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
