package main

import (
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"

	"github.com/taybart/mailroom/internal/macos"
	"github.com/taybart/mailroom/internal/opener"
	"github.com/taybart/mailroom/internal/rules"
)

// Cocoa must run on the main thread.
func init() { runtime.LockOSThread() }

const maxRecent = 10

type entry struct {
	url string
	d   rules.Decision
	err error
}

type app struct {
	mu        sync.Mutex
	ready     bool
	bypass    bool
	recent    []entry // newest first
	configErr error

	mErr, mDefault, mBypass *systray.MenuItem
	mRecent                 [maxRecent]*systray.MenuItem
}

func runApp() {
	setupLog()
	a := &app{}
	// Links that launched us arrive before onReady; handle() copes.
	macos.HandleURLs(func(u string) { go a.handle(u) })
	systray.Run(a.onReady, nil)
}

func setupLog() {
	p := rules.LogPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
}

func (a *app) handle(u string) {
	cfg, cfgErr := rules.Load()
	if cfgErr != nil {
		log.Printf("config error, sending to browser: %v", cfgErr)
	}

	a.mu.Lock()
	bypass := a.bypass
	a.mu.Unlock()

	d := cfg.Route(u)
	if bypass {
		d = cfg.InBrowser(u)
	}
	err := opener.Open(d)
	log.Printf("%s -> %s (%s) [%s] err=%v", u, d.URL, orDash(d.App, "system"), orDash(d.Rule, "fallback"), err)

	a.mu.Lock()
	a.configErr = cfgErr
	a.recent = append([]entry{{u, d, err}}, a.recent...)
	if len(a.recent) > maxRecent {
		a.recent = a.recent[:maxRecent]
	}
	a.mu.Unlock()
	a.render()
}

func (a *app) onReady() {
	systray.SetTemplateIcon(icon(), icon())
	systray.SetTooltip("Mailroom")

	a.mErr = systray.AddMenuItem("", "Click to edit config")
	a.mErr.Hide()
	a.mDefault = systray.AddMenuItemCheckbox("Default Browser", "Make Mailroom the default browser", false)
	a.mBypass = systray.AddMenuItemCheckbox("Bypass Rules", "Send every link to your browser", false)
	systray.AddSeparator()
	mRecentMenu := systray.AddMenuItem("Recent", "Click one to reopen it in your browser")
	for i := range a.mRecent {
		a.mRecent[i] = mRecentMenu.AddSubMenuItem("", "Reopen in browser, bypassing rules")
		a.mRecent[i].Hide()
		go a.onRecentClick(i)
	}
	systray.AddSeparator()
	mEdit := systray.AddMenuItem("Edit Config…", rules.Path())
	mLog := systray.AddMenuItem("Show Log", rules.LogPath())
	mQuit := systray.AddMenuItem("Quit Mailroom", "")

	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()
	a.render()

	go func() {
		// There's no menu-will-open hook, so poll for changes made in
		// System Settings.
		for {
			a.refreshDefault()
			time.Sleep(5 * time.Second)
		}
	}()

	for {
		select {
		case <-a.mErr.ClickedCh:
			editConfig()
		case <-mEdit.ClickedCh:
			editConfig()
		case <-mLog.ClickedCh:
			exec.Command("open", "-a", "Console", rules.LogPath()).Start()
		case <-a.mDefault.ClickedCh:
			if !macos.SetDefaultBrowser() {
				log.Print("not running from an app bundle; can't become default browser")
			}
			time.AfterFunc(2*time.Second, a.refreshDefault)
		case <-a.mBypass.ClickedCh:
			a.mu.Lock()
			a.bypass = !a.bypass
			a.mu.Unlock()
			a.render()
		case <-mQuit.ClickedCh:
			systray.Quit()
			return
		}
	}
}

func (a *app) refreshDefault() {
	if macos.IsDefaultBrowser() {
		a.mDefault.Check()
		a.mDefault.Disable()
	} else {
		a.mDefault.Uncheck()
		a.mDefault.Enable()
	}
}

func (a *app) onRecentClick(i int) {
	for range a.mRecent[i].ClickedCh {
		a.mu.Lock()
		var u string
		if i < len(a.recent) {
			u = a.recent[i].url
		}
		a.mu.Unlock()
		if u == "" {
			continue
		}
		cfg, _ := rules.Load()
		if err := opener.Open(cfg.InBrowser(u)); err != nil {
			log.Print(err)
		}
	}
}

func (a *app) render() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.ready {
		return
	}
	if a.configErr != nil {
		a.mErr.SetTitle("⚠ Config error: " + truncate(a.configErr.Error(), 60))
		a.mErr.Show()
	} else {
		a.mErr.Hide()
	}
	if a.bypass {
		a.mBypass.Check()
	} else {
		a.mBypass.Uncheck()
	}
	for i, m := range a.mRecent {
		if i >= len(a.recent) {
			m.Hide()
			continue
		}
		m.SetTitle(recentTitle(a.recent[i]))
		m.Show()
	}
}

func recentTitle(e entry) string {
	src := e.url
	if u, err := url.Parse(e.url); err == nil && u.Host != "" {
		src = u.Host + u.Path
	}
	dst := "browser"
	if e.d.Rule != "" {
		dst = e.d.Rule
	}
	t := fmt.Sprintf("%s → %s", truncate(src, 50), dst)
	if e.err != nil {
		t = "⚠ " + t
	}
	return t
}

func editConfig() {
	p, err := rules.Ensure()
	if err != nil {
		log.Print(err)
		return
	}
	// -t opens in the default text editor rather than whatever claims .toml.
	exec.Command("open", "-t", p).Start()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func install() error {
	return fmt.Errorf("on macOS: run `make install`, then choose Default Browser from the menubar icon")
}
