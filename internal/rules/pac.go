package rules

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// PACAddr is where the menubar app serves the PAC file.
const PACAddr = "127.0.0.1:17923"

// RelayAddr is where the menubar app runs the SOCKS5 relay for rules that
// set resolver.
const RelayAddr = "127.0.0.1:17924"

func PACURL() string { return "http://" + PACAddr + "/proxy.pac" }

// pacDirective turns a proxy URL from the config into the form a PAC
// script returns, e.g. "socks5://127.0.0.1:1055" -> "SOCKS5 127.0.0.1:1055".
func pacDirective(proxy string) (string, error) {
	u, err := url.Parse(proxy)
	if err != nil {
		return "", err
	}
	if u.Hostname() == "" || u.Port() == "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("proxy %q: want scheme://host:port", proxy)
	}
	kind := map[string]string{
		"socks5": "SOCKS5",
		"socks4": "SOCKS",
		"socks":  "SOCKS",
		"http":   "PROXY",
		"https":  "HTTPS",
	}[strings.ToLower(u.Scheme)]
	if kind == "" {
		return "", fmt.Errorf("proxy %q: scheme must be socks5, socks4, http or https", proxy)
	}
	return kind + " " + u.Host, nil
}

// checkProxy validates a rule's proxy and picks the patterns the PAC can
// use. Browsers hand PAC scripts only the host of an https URL, so path
// patterns and regex can't be honored there. They still apply to clicked
// links; for the proxy they're skipped with a warning instead of failing
// the whole config.
func (r *Rule) checkProxy() (warnings []string, err error) {
	if r.Resolver != "" {
		if err := r.checkResolver(); err != nil {
			return nil, err
		}
	}
	if r.Proxy == "" {
		return nil, nil
	}
	if r.pac, err = pacDirective(r.Proxy); err != nil {
		return nil, err
	}
	if r.Resolver != "" {
		r.pac = "SOCKS5 " + RelayAddr
	}
	var skipped []string
	for _, p := range r.Match {
		if strings.Contains(p, "/") {
			skipped = append(skipped, p)
		} else {
			r.pacHosts = append(r.pacHosts, p)
		}
	}
	if len(skipped) > 0 {
		warnings = append(warnings, fmt.Sprintf("proxy skips path patterns %q: browsers only give PAC scripts the host", skipped))
	}
	if r.Regex != "" {
		if len(r.pacHosts) > 0 {
			warnings = append(warnings, "proxy ignores regex and applies to every URL on the hosts in match")
		} else {
			warnings = append(warnings, "proxy ignores regex, so this rule proxies nothing; add host patterns to match")
		}
	} else if len(r.pacHosts) == 0 {
		warnings = append(warnings, "proxy has no host patterns to use, so this rule proxies nothing")
	}
	return warnings, nil
}

// checkResolver validates resolver, which needs a socks5 proxy to pass
// the resolved connections on to. "tailscale:<socket>" is the only kind;
// a leading ~/ in the socket path is expanded.
func (r *Rule) checkResolver() error {
	u, err := url.Parse(r.Proxy)
	if r.Proxy == "" || err != nil || strings.ToLower(u.Scheme) != "socks5" {
		return fmt.Errorf("resolver needs a socks5:// proxy to pass connections on to")
	}
	r.upstream = u.Host
	p, ok := strings.CutPrefix(r.Resolver, "tailscale:")
	if !ok {
		return fmt.Errorf("resolver %q: want tailscale:<socket>, the --socket of the tailscaled behind proxy", r.Resolver)
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		p = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("resolver %q: the tailscaled socket path must be absolute or start with ~/", r.Resolver)
	}
	r.tsSocket = p
	return nil
}

// ProxyRoute is how the relay reaches one host.
type ProxyRoute struct {
	Rule string
	// Upstream is the socks5 proxy's host:port.
	Upstream string
	// Tailscale is the LocalAPI socket to resolve the host with.
	Tailscale string
}

// ProxyFor finds the first proxied rule whose host patterns match host, the
// same way the PAC script does. ok is false if none does, or if that rule
// doesn't use the relay (no resolver).
func (c *Config) ProxyFor(host string) (ProxyRoute, bool) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, r := range c.Rules {
		if r.pac == "" {
			continue
		}
		for _, p := range r.pacHosts {
			if !matchHost(p, host) {
				continue
			}
			if r.tsSocket == "" {
				return ProxyRoute{}, false
			}
			return ProxyRoute{Rule: r.Name, Upstream: r.upstream, Tailscale: r.tsSocket}, true
		}
	}
	return ProxyRoute{}, false
}

// matchHost mirrors the PAC conditions: a glob, or the host and its
// subdomains.
func matchHost(p, host string) bool {
	if strings.Contains(p, "*") {
		return glob(p, host)
	}
	return host == p || strings.HasSuffix(host, "."+p)
}

// ProxiedHosts lists the host patterns the PAC sends through a proxy, with
// the proxy each one uses.
func (c *Config) ProxiedHosts() []string {
	var out []string
	for _, r := range c.Rules {
		for _, h := range r.pacHosts {
			if r.pac == "" {
				continue
			}
			if r.Resolver != "" {
				out = append(out, h+" → "+r.Proxy+" (resolver "+r.Resolver+")")
			} else {
				out = append(out, h+" → "+r.Proxy)
			}
		}
	}
	return out
}

// PAC builds a proxy auto-config script from the rules that set proxy.
// Rules keep their order and the first match wins, as with links.
func (c *Config) PAC() string {
	var b strings.Builder
	b.WriteString("// Generated by Mailroom from its config. Edits here are lost.\n")
	for _, w := range c.Warnings {
		fmt.Fprintf(&b, "// warning: %s\n", strings.ReplaceAll(w, "\n", " "))
	}
	b.WriteString("function FindProxyForURL(url, host) {\n")
	b.WriteString("  host = host.toLowerCase();\n")
	for _, r := range c.Rules {
		if r.pac == "" || len(r.pacHosts) == 0 {
			continue
		}
		var conds []string
		for _, p := range r.pacHosts {
			q := jsString(p)
			if strings.Contains(p, "*") {
				conds = append(conds, "shExpMatch(host, "+q+")")
			} else {
				conds = append(conds, "host === "+q+" || dnsDomainIs(host, "+jsString("."+p)+")")
			}
		}
		fmt.Fprintf(&b, "  // %s\n", strings.ReplaceAll(r.Name, "\n", " "))
		fmt.Fprintf(&b, "  if (%s) return %s;\n", strings.Join(conds, " ||\n      "), jsString(r.pac))
	}
	b.WriteString("  return \"DIRECT\";\n}\n")
	return b.String()
}

func jsString(s string) string {
	q, _ := json.Marshal(s)
	return string(q)
}
