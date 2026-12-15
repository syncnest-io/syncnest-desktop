//go:build !darwin

package main

// setDockIconVisible is a no-op outside macOS, which has no Dock.
func setDockIconVisible(bool) {}
