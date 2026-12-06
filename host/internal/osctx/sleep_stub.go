//go:build !windows && !darwin

package osctx

func PreventSleep() func() { return func() {} }
