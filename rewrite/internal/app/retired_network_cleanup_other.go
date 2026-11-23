//go:build !windows

package app

func cleanupRetiredNetworkAuth(string, []string) []string { return nil }
