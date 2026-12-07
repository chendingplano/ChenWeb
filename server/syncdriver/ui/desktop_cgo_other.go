//go:build cgo && !darwin

package ui

// addEditMenu is needed on macOS only: elsewhere the web view handles the editing keys itself.
func addEditMenu() {}
