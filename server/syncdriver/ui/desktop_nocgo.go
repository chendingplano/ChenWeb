//go:build !cgo

package ui

// TrayAvailable is false in builds without cgo: they run headless.
func TrayAvailable() bool { return false }

// RunTray is not available without cgo.
func RunTray(h TrayHooks) {}

// StopTray does nothing without cgo.
func StopTray() {}

// RunWindow is not available without cgo; callers open the default browser.
func RunWindow(title, url string, width, height int, done <-chan struct{}) error { return ErrNoWindow }
