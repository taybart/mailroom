//go:build darwin

// Package macos receives URLs from LaunchServices and manages the default
// browser setting. macOS delivers clicked links as Apple Events rather than
// argv, so this has to live in Objective-C.
package macos

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdbool.h>

void mrRegisterHandlers(void);
bool mrIsDefaultBrowser(void);
bool mrSetDefaultBrowser(void);
*/
import "C"

var onURL func(string)

//export goHandleURL
func goHandleURL(u *C.char) {
	if onURL != nil {
		onURL(C.GoString(u))
	}
}

// HandleURLs installs fn as the receiver for opened URLs and files. It must
// be called before the NSApplication run loop starts. fn is called on the
// main thread and should return quickly.
func HandleURLs(fn func(string)) {
	onURL = fn
	C.mrRegisterHandlers()
}

func IsDefaultBrowser() bool {
	return bool(C.mrIsDefaultBrowser())
}

// SetDefaultBrowser asks macOS to make this app the default browser; the
// user gets a confirmation prompt. It returns false when not running from
// an app bundle.
func SetDefaultBrowser() bool {
	return bool(C.mrSetDefaultBrowser())
}
