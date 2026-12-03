package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/BurntSushi/toml"
)

func DefaultBrowser() string {
	switch runtime.GOOS {
	case "darwin":
		return "com.apple.Safari"
	case "windows":
		return "msedge"
	default:
		return "firefox"
	}
}

func xdgDir(env, fallback string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

// Path follows XDG on every platform, including macOS.
func Path() string {
	return filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "mailroom", "config.toml")
}

// StatePath is where Mailroom keeps a small piece of state, like whether a
// notice has been seen.
func StatePath(name string) string {
	return filepath.Join(xdgDir("XDG_STATE_HOME", ".local/state"), "mailroom", name)
}

func LogPath() string {
	return filepath.Join(xdgDir("XDG_STATE_HOME", ".local/state"), "mailroom", "mailroom.log")
}

// Load always returns a usable config. On error it returns one that sends
// everything to the browser, so a broken config never eats a link.
func Load() (*Config, error) {
	p := Path()
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = []byte(Template()), nil
	}
	if err != nil {
		return &Config{Browser: DefaultBrowser()}, err
	}
	c, err := parse(data, p, nil)
	if err != nil {
		c = fallback(data)
		c.Files = []string{p}
		return c, err
	}
	c.finish()
	return c, nil
}

// fallback keeps the user's browser from a config that failed to parse, as
// long as the TOML itself is readable, so one bad rule doesn't switch
// browsers on them.
func fallback(data []byte) *Config {
	var c file
	if _, err := toml.Decode(string(data), &c); err != nil || c.Browser == "" {
		return &Config{Browser: DefaultBrowser()}
	}
	return &Config{Browser: c.Browser, BrowserArgs: c.BrowserArgs}
}

// Ensure writes the template config if none exists and returns its path.
func Ensure() (string, error) {
	p := Path()
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, err
	}
	return p, os.WriteFile(p, []byte(Template()), 0o644)
}

func Template() string {
	return fmt.Sprintf(`# Mailroom config. Re-read on every link, so edits apply immediately.
#
# Where links go when no rule matches. On macOS this is an app name
# ("Firefox") or a bundle id ("com.google.Chrome"). Never set it to Mailroom.
browser = %q
# Launch arguments for browser, e.g. a Chromium profile:
# browser_args = ["--profile-directory=Profile 1"]

# Other config files to merge in. Missing files are skipped, and their rules
# are checked before the ones below.
# include = ["private.toml"]

# Rules are checked top to bottom; the first match wins.
#
#   match   globs against "host/path" (query ignored). "*" matches anything,
#           including "/". A pattern with no "/" matches that host and all
#           of its subdomains, so "zoom.us" also matches "acme.zoom.us".
#   regex   matched against the full URL (with match, both must hit)
#   rewrite a builtin ("zoom", "teams"), or with regex a replacement using
#           $1, $2, ... A builtin that can't convert a URL skips the rule.
#   app     app to open the (rewritten) URL with. Omit it to let the OS pick
#           the handler for a rewritten non-web URL like zoommtg://.
#   args    launch arguments for app; without app they go to browser, which
#           is how you send a site to a different browser profile.
#   proxy   send these hosts through a proxy inside the browser too, e.g.
#           "socks5://127.0.0.1:1055". Uses host patterns only. Served as a PAC
#           file at %s
#   resolver resolve these hosts before handing them to a socks5 proxy.
#           "tailscale:<socket>" uses the DNS of the userspace tailscaled
#           behind the proxy (split DNS and private zones included).

[[rule]]
name = "Zoom meetings"
match = ["zoom.us"]
rewrite = "zoom"

[[rule]]
name = "Linear"
regex = '^https://linear\.app/([^/]+/(issue|project|view|team)/.*)$'
rewrite = 'linear://$1'

# [[rule]]
# name = "Figma"
# match = ["figma.com/file/*", "figma.com/design/*"]
# app = "Figma"

# [[rule]]
# name = "Work profile"
# match = ["docs.google.com"]
# args = ["--profile-directory=Profile 1"]

# [[rule]]
# name = "Work in Chrome"
# match = ["*.atlassian.net", "github.com/my-org/*"]
# app = "Google Chrome"
`, DefaultBrowser(), PACURL())
}
