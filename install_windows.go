package main

import "errors"

// TODO: write the StartMenuInternet / RegisteredApplications registry keys.
// Windows won't let apps set themselves as default; the user picks it in
// Settings afterwards.
func install() error {
	return errors.New("install is not implemented on Windows yet")
}
