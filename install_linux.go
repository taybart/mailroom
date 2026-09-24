package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const desktopEntry = `[Desktop Entry]
Type=Application
Name=Mailroom
Comment=Route links to the right app
Exec=%s open %%u
Terminal=false
NoDisplay=true
MimeType=x-scheme-handler/http;x-scheme-handler/https;text/html;
`

func install() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, _ := os.UserHomeDir()
		dataHome = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(dataHome, "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(dir, "mailroom.desktop")
	if err := os.WriteFile(p, []byte(fmt.Sprintf(desktopEntry, exe)), 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", p)
	out, err := exec.Command("xdg-settings", "set", "default-web-browser", "mailroom.desktop").CombinedOutput()
	if err != nil {
		return fmt.Errorf("xdg-settings: %w: %s", err, out)
	}
	fmt.Println("mailroom is now the default browser")
	return nil
}
