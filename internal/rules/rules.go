// Package rules decides where a clicked link should go.
package rules

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

type Config struct {
	// Browser receives every web link that no rule claims.
	Browser string
	// BrowserArgs are passed to Browser on launch, e.g. a profile flag.
	BrowserArgs []string
	// Rules from included files come first, in include order.
	Rules []Rule
	// Files lists every config file that was read, main file first.
	Files []string
	// Missing lists includes that matched no file, resolved to full paths.
	Missing []string
	// Warnings are problems that don't stop the config from loading, each
	// prefixed with its file and rule.
	Warnings []string
}

type Rule struct {
	Name string `toml:"name"`
	// Match holds globs tested against "host/path". A pattern with no "/"
	// matches the host and all of its subdomains.
	Match []string `toml:"match"`
	// Regex is tested against the full URL. If both Match and Regex are
	// set, both must match.
	Regex string `toml:"regex"`
	// Rewrite is a builtin name, or a regexp replacement template when
	// Regex is set.
	Rewrite string `toml:"rewrite"`
	App     string `toml:"app"`
	// Args are passed to App on launch. Without App, they apply to the
	// browser a rewritten web URL falls back to.
	Args []string `toml:"args"`
	// Proxy routes the matched hosts through a proxy inside the browser,
	// via the generated PAC file. A rule with only a proxy doesn't affect
	// where clicked links go.
	Proxy string `toml:"proxy"`
	// Resolver resolves the matched hosts before they're handed to a socks5
	// Proxy, for proxies whose own resolver can't see a private zone. When
	// set, the PAC sends the hosts to Mailroom's relay, which does the
	// lookup. The only kind so far is "tailscale:<socket>": the LocalAPI
	// socket of the tailscaled behind Proxy, whose DNS (split DNS included)
	// answers the lookup.
	Resolver string `toml:"resolver"`

	re       *regexp.Regexp
	pac      string   // Proxy as a PAC directive
	pacHosts []string // the Match patterns a PAC script can test
	upstream string   // Proxy's host:port, for the relay
	tsSocket string   // Resolver's tailscaled socket, ~ expanded
}

// Decision is the outcome of routing a URL. App is empty only for non-web
// URLs, which are handed to whatever the OS has registered for the scheme.
type Decision struct {
	URL  string
	App  string
	Args []string
	Rule string
}

// compile validates rules and prepares their matchers. Warnings come back
// prefixed with the rule's name.
func compile(rules []Rule) (warnings []string, err error) {
	for i := range rules {
		r := &rules[i]
		if r.Name == "" {
			r.Name = fmt.Sprintf("rule %d", i+1)
		}
		if len(r.Match) == 0 && r.Regex == "" {
			return nil, fmt.Errorf("%s: needs match or regex", r.Name)
		}
		if r.Regex != "" {
			var err error
			if r.re, err = regexp.Compile(r.Regex); err != nil {
				return nil, fmt.Errorf("%s: %w", r.Name, err)
			}
		}
		if r.Rewrite != "" && builtins[r.Rewrite] == nil && r.re == nil {
			return nil, fmt.Errorf("%s: unknown rewrite %q (templates need regex)", r.Name, r.Rewrite)
		}
		if !r.routes() && r.Proxy == "" {
			return nil, fmt.Errorf("%s: needs app, args, rewrite or proxy", r.Name)
		}
		for j, p := range r.Match {
			r.Match[j] = strings.ToLower(p)
		}
		ws, err := r.checkProxy()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.Name, err)
		}
		for _, w := range ws {
			warnings = append(warnings, r.Name+": "+w)
		}
	}
	return warnings, nil
}

func (c *Config) Route(raw string) Decision {
	fallback := c.InBrowser(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return fallback
	}
	for _, r := range c.Rules {
		if !r.routes() || !r.matches(u, raw) {
			continue
		}
		out := raw
		if r.Rewrite != "" {
			var ok bool
			if out, ok = r.rewrite(u, raw); !ok {
				continue
			}
		}
		d := Decision{URL: out, App: r.App, Args: r.Args, Rule: r.Name}
		if d.App == "" && IsWeb(out) {
			d.App = c.Browser
			if len(d.Args) == 0 {
				d.Args = c.BrowserArgs
			}
		}
		return d
	}
	return fallback
}

// InBrowser sends u to the fallback browser, skipping the rules.
func (c *Config) InBrowser(u string) Decision {
	return Decision{URL: u, App: c.Browser, Args: c.BrowserArgs}
}

// IsWeb reports whether opening s without naming an app would hand it back
// to the default browser, i.e. to us.
func IsWeb(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "file":
		return true
	}
	return false
}

// routes reports whether the rule decides where clicked links go, as
// opposed to only setting a proxy.
func (r *Rule) routes() bool {
	return r.App != "" || r.Rewrite != "" || len(r.Args) > 0
}

func (r *Rule) matches(u *url.URL, raw string) bool {
	if r.re != nil && !r.re.MatchString(raw) {
		return false
	}
	if len(r.Match) == 0 {
		return true
	}
	host := strings.ToLower(u.Hostname())
	path := u.Path
	if path == "" {
		path = "/"
	}
	for _, p := range r.Match {
		if !strings.Contains(p, "/") {
			if !strings.Contains(p, "*") && strings.HasSuffix(host, "."+p) {
				return true
			}
			if glob(p, host) {
				return true
			}
			continue
		}
		if glob(p, host+path) {
			return true
		}
	}
	return false
}

func (r *Rule) rewrite(u *url.URL, raw string) (string, bool) {
	if fn := builtins[r.Rewrite]; fn != nil {
		return fn(u)
	}
	return r.re.ReplaceAllString(raw, r.Rewrite), true
}

// glob matches s against pattern where '*' matches any run of characters,
// including '/'.
func glob(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}
