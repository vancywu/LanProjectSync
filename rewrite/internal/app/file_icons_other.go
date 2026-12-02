//go:build !windows && !darwin

package app

// ShellFileIcon is available only on Windows; the frontend uses its built-in
// file type icons on other platforms.
func (a *App) ShellFileIcon(name string, isDir bool, size int) string { return "" }
