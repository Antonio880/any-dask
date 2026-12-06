//go:build !windows && !darwin

package osctx

import "errors"

func ActiveWindowTitle() string                  { return "" }
func ListOpenWindows() []string                  { return nil }
func FocusWindow(query string) (string, error)   { return "", errors.New("unsupported OS") }
func SetClipboard(text string) error             { return nil }
