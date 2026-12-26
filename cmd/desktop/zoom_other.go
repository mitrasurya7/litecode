//go:build !(linux && cgo && webkit2_41)

package main

// enableWebViewZoom is only implemented for the Linux WebKitGTK 4.1 build.
func enableWebViewZoom() {}
