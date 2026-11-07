//go:build !windows

package engine

func asUser(fn func() error) error { return fn() }

func userTokenAvailable() bool { return false }
