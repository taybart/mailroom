package main

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"

	"github.com/taybart/mailroom/internal/macos"
	"github.com/taybart/mailroom/internal/opener"
	"github.com/taybart/mailroom/internal/relay"
	"github.com/taybart/mailroom/internal/rules"
	"github.com/taybart/mailroom/internal/tsdns"
)

// Cocoa must run on the main thread.
func init() { runtime.LockOSThread() }

const (
	maxRecent = 10
	maxFiles  = 10
)

// fileStatus is one row of the Config Files submenu.
type fileStatus struct {
	path    string
	missing bool
}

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
	warnings  []string
	proxied   []string // host patterns the PAC proxies
	// proxyNotice is set while the user hasn't yet acknowledged that
	// proxied rules apply to the whole browser.
	proxyNotice bool
	files       []fileStatus
	summary     string        // last logged config state
	pac         string        // last PAC built from a config without errors
	good        *rules.Config // last config without errors, for the relay
	loaded      time.Time     // when load last ran

	mErr, mWarn, mProxy, mDefault, mSysProxy, mBypass, mFilesMenu *systray.MenuItem
	mRecent                                                       [maxRecent]*systray.MenuItem
	mFiles                                                        [maxFiles]*systray.MenuItem
}

func runApp() {
	setupLog()
	a := &app{}
	// Links that launched us arrive before onReady; handle() copes.
	macos.HandleURLs(func(u string) { go a.handle(u) })
	go a.servePAC()
	go a.serveRelay()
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

// load reads the config and records which files it came from. The file
// state is logged only when it changes, since this runs on every link and
// on a timer.
func (a *app) load() *rules.Config {
	cfg, err := rules.Load()

	var files []fileStatus
	var loaded, missing []string
	for _, p := range cfg.Files {
		files = append(files, fileStatus{path: p})
		loaded = append(loaded, rules.Display(p))
	}
	for _, p := range cfg.Missing {
		files = append(files, fileStatus{path: p, missing: true})
		missing = append(missing, rules.Display(p))
	}
	summary := "config: loaded " + strings.Join(loaded, ", ")
	if len(missing) > 0 {
		summary += "; missing " + strings.Join(missing, ", ")
	}
	for _, w := range cfg.Warnings {
		summary += "\nconfig warning: " + w
	}
	if err != nil {
		summary = fmt.Sprintf("config error, sending links to %s: %v", cfg.Browser, err)
	}

	a.mu.Lock()
	changed := summary != a.summary
	a.summary, a.configErr, a.files, a.warnings = summary, err, files, cfg.Warnings
	a.loaded = time.Now()
	if err == nil {
		a.good = cfg
	}
	a.proxied = cfg.ProxiedHosts()
	notice := len(a.proxied) > 0 && !proxyNoticeSeen()
	changed = changed || notice != a.proxyNotice
	a.proxyNotice = notice
	a.mu.Unlock()
	if changed {
		log.Print(summary)
		a.render()
	}
	return cfg
}

// servePAC serves the proxy auto-config script for browsers launched with
// --proxy-pac-url. It's rebuilt on every request, and a config with errors
// keeps serving the last good script so proxied hosts don't go dark.
func (a *app) servePAC() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /proxy.pac", func(w http.ResponseWriter, r *http.Request) {
		cfg := a.load()
		a.mu.Lock()
		if a.configErr == nil || a.pac == "" {
			a.pac = cfg.PAC()
		}
		pac := a.pac
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, pac)
	})
	log.Printf("pac: serving %s", rules.PACURL())
	if err := http.ListenAndServe(rules.PACAddr, mux); err != nil {
		log.Printf("pac: %v", err)
	}
}

// serveRelay runs the SOCKS5 relay that the PAC uses for rules with
// tailscale. It resolves those hosts with the tailscaled's own DNS, which
// that daemon's SOCKS5 server doesn't do, then passes them on to it.
func (a *app) serveRelay() {
	l, err := net.Listen("tcp", rules.RelayAddr)
	if err != nil {
		log.Printf("relay: %v", err)
		return
	}
	s := &relay.Server{
		Route:   a.relayRoute,
		Resolve: new(tsdns.Resolver).Lookup,
		Logf:    log.Printf,
	}
	log.Printf("relay: serving socks5://%s", rules.RelayAddr)
	if err := s.Serve(l); err != nil {
		log.Printf("relay: %v", err)
	}
}

// relayRoute picks the route for one relayed connection. A browser opens
// many connections, so the config is re-read at most every couple of
// seconds, and a config with errors keeps the last good routes.
func (a *app) relayRoute(host string) relay.Route {
	a.mu.Lock()
	stale := time.Since(a.loaded) > 2*time.Second
	a.mu.Unlock()
	if stale {
		a.load()
	}
	a.mu.Lock()
	cfg := a.good
	a.mu.Unlock()
	if cfg == nil {
		return relay.Route{}
	}
	if r, ok := cfg.ProxyFor(host); ok {
		return relay.Route{Upstream: r.Upstream, Tailscale: r.Tailscale}
	}
	return relay.Route{}
}

func (a *app) handle(u string) {
	cfg := a.load()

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
	a.recent = append([]entry{{u, d, err}}, a.recent...)
	if len(a.recent) > maxRecent {
		a.recent = a.recent[:maxRecent]
	}
	a.mu.Unlock()
	a.render()
}

func (a *app) onReady() {
	systray.SetTooltip("Mailroom")

	a.mErr = systray.AddMenuItem("", "Click to edit config")
	a.mErr.Hide()
	a.mWarn = systray.AddMenuItem("", "Click to show the log")
	a.mWarn.Hide()
	a.mProxy = systray.AddMenuItem("● New: proxy rules apply browser-wide…", "What proxy does")
	a.mProxy.Hide()
	a.mDefault = systray.AddMenuItemCheckbox("Default Browser", "Make Mailroom the default browser", false)
	a.mSysProxy = systray.AddMenuItemCheckbox("Use as System Proxy", "Point macOS's automatic proxy setting at "+rules.PACURL(), false)
	a.mBypass = systray.AddMenuItemCheckbox("Bypass Rules", "Send every link to your browser", false)
	systray.AddSeparator()
	mRecentMenu := systray.AddMenuItem("Recent", "Click one to reopen it in your browser")
	for i := range a.mRecent {
		a.mRecent[i] = mRecentMenu.AddSubMenuItem("", "Reopen in browser, bypassing rules")
		a.mRecent[i].Hide()
		go a.onRecentClick(i)
	}
	a.mFilesMenu = systray.AddMenuItem("Config Files", "Files the config was read from")
	for i := range a.mFiles {
		a.mFiles[i] = a.mFilesMenu.AddSubMenuItem("", "Open in editor")
		a.mFiles[i].Hide()
		go a.onFileClick(i)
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
		// System Settings or to the config files.
		for {
			a.refreshDefault()
			a.refreshSysProxy()
			a.load()
			time.Sleep(5 * time.Second)
		}
	}()

	for {
		select {
		case <-a.mErr.ClickedCh:
			editConfig()
		case <-mEdit.ClickedCh:
			editConfig()
		case <-a.mWarn.ClickedCh:
			showLog()
		case <-a.mProxy.ClickedCh:
			go a.explainProxy()
		case <-mLog.ClickedCh:
			showLog()
		case <-a.mDefault.ClickedCh:
			if !macos.SetDefaultBrowser() {
				log.Print("not running from an app bundle; can't become default browser")
			}
			time.AfterFunc(2*time.Second, a.refreshDefault)
		case <-a.mSysProxy.ClickedCh:
			a.toggleSysProxy()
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

const proxyNoticeFile = "proxy-notice-seen"

func proxyNoticeSeen() bool {
	_, err := os.Stat(rules.StatePath(proxyNoticeFile))
	return err == nil
}

// explainProxy tells the user, once, what turning on a proxy means: it
// affects everything the browser loads on those hosts, in every profile,
// not just the links Mailroom hands it.
func (a *app) explainProxy() {
	a.mu.Lock()
	hosts := a.proxied
	a.mu.Unlock()
	macos.Alert("Proxy rules apply to the whole browser",
		"Your config sends these hosts through a proxy:\n\n  "+strings.Join(hosts, "\n  ")+
			"\n\nThis covers everything the browser loads from them, in every profile, "+
			"not only links you click. It takes effect when Use as System Proxy is on "+
			"(then Safari and other apps that follow the system proxy use it too), "+
			"or in a browser launched with:\n\n"+
			"  --proxy-pac-url="+rules.PACURL()+
			"\n\nKeep proxied rules to the hosts that need the proxy. "+
			"Run `mailroom pac` to see exactly what's sent where.")
	p := rules.StatePath(proxyNoticeFile)
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		log.Printf("proxy notice: %v", err)
	}
	a.mu.Lock()
	a.proxyNotice = false
	a.mu.Unlock()
	a.render()
}

func showLog() {
	exec.Command("open", "-a", "Console", rules.LogPath()).Start()
}

func (a *app) refreshSysProxy() {
	if macos.SystemPAC(rules.PACURL()) {
		a.mSysProxy.Check()
	} else {
		a.mSysProxy.Uncheck()
	}
}

// toggleSysProxy turns the system PAC on or off for every network service.
// When it's on but the current network wasn't covered, turning it "on"
// again picks that network up.
func (a *app) toggleSysProxy() {
	var err error
	if a.mSysProxy.Checked() {
		err = macos.ClearSystemPAC(rules.PACURL())
	} else {
		err = macos.SetSystemPAC(rules.PACURL())
	}
	if err != nil {
		log.Printf("system proxy: %v", err)
	}
	a.refreshSysProxy()
	log.Printf("system proxy: on=%v", a.mSysProxy.Checked())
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
		if err := opener.Open(a.load().InBrowser(u)); err != nil {
			log.Print(err)
		}
	}
}

func (a *app) onFileClick(i int) {
	for range a.mFiles[i].ClickedCh {
		a.mu.Lock()
		var f fileStatus
		if i < len(a.files) {
			f = a.files[i]
		}
		a.mu.Unlock()
		if f.path != "" && !f.missing {
			exec.Command("open", "-t", f.path).Start()
		}
	}
}

func (a *app) render() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.ready {
		return
	}
	systray.SetTemplateIcon(icon(a.proxyNotice), icon(a.proxyNotice))
	if a.proxyNotice {
		a.mProxy.Show()
	} else {
		a.mProxy.Hide()
	}
	if a.configErr != nil {
		a.mErr.SetTitle("⚠ Config error: " + truncate(a.configErr.Error(), 60))
		a.mErr.Show()
	} else {
		a.mErr.Hide()
	}
	switch n := len(a.warnings); {
	case n == 0 || a.configErr != nil:
		a.mWarn.Hide()
	case n == 1:
		a.mWarn.SetTitle("⚠ " + truncate(a.warnings[0], 70))
		a.mWarn.Show()
	default:
		a.mWarn.SetTitle(fmt.Sprintf("⚠ %d config warnings (see log)", n))
		a.mWarn.Show()
	}
	if a.bypass {
		a.mBypass.Check()
	} else {
		a.mBypass.Uncheck()
	}
	nMissing := 0
	for i, m := range a.mFiles {
		if i >= len(a.files) {
			m.Hide()
			continue
		}
		f := a.files[i]
		if f.missing {
			nMissing++
			m.SetTitle("✗ " + rules.Display(f.path) + " (not found)")
			m.Disable()
		} else {
			m.SetTitle("✓ " + rules.Display(f.path))
			m.Enable()
		}
		m.Show()
	}
	if nMissing > 0 {
		a.mFilesMenu.SetTitle(fmt.Sprintf("Config Files (%d missing)", nMissing))
	} else {
		a.mFilesMenu.SetTitle("Config Files")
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
