//go:build !windows && !darwin

package osctx

import (
	"errors"
	"time"
)

func ActiveWindowTitle() string                                    { return "" }
func ListOpenWindows() []string                                    { return nil }
func FocusWindow(query string) (string, error)                     { return "", errors.New("unsupported OS") }
func InspectUIElements(maxElements int, timeout time.Duration) []UIElement { return nil }
func Warmup()                                                              {}
func SetClipboard(text string) error                                       { return nil }
