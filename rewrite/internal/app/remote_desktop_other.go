//go:build !windows

package app

func newRemoteDesktopRuntime(string, func(map[string]any)) remoteDesktopRuntime { return nil }
