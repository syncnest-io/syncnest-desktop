//go:build darwin && !cgo

package main

// setDockIconVisible is a no-op for CGO-free macOS builds. Without cgo the
// process cannot change its AppKit activation policy at runtime, so the app
// keeps its Dock icon and remains reachable from there after the window closes.
func setDockIconVisible(bool) {}
