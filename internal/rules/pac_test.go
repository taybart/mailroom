package rules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPAC(t *testing.T) {
	c, err := Parse([]byte(`
[[rule]]
name = "Work tailnet"
match = ["*.corp.ts.net", "internal.workco.com"]
args = ["--profile-directory=Profile 1"]
proxy = "socks5://127.0.0.1:1055"

[[rule]]
name = "Proxy only"
match = ["grafana.corp"]
proxy = "http://10.0.0.1:3128"

[[rule]]
match = ["zoom.us"]
rewrite = "zoom"
`))
	if err != nil {
		t.Fatal(err)
	}
	pac := c.PAC()
	for _, want := range []string{
		`shExpMatch(host, "*.corp.ts.net")`,
		`host === "internal.workco.com" || dnsDomainIs(host, ".internal.workco.com")`,
		`return "SOCKS5 127.0.0.1:1055";`,
		`return "PROXY 10.0.0.1:3128";`,
		`return "DIRECT";`,
	} {
		if !strings.Contains(pac, want) {
			t.Errorf("PAC missing %q:\n%s", want, pac)
		}
	}
	if strings.Contains(pac, "zoom") {
		t.Errorf("rule without proxy leaked into PAC:\n%s", pac)
	}

	// A proxy-only rule must not change where clicked links go.
	want := Decision{URL: "https://grafana.corp/d", App: c.Browser}
	if got := c.Route("https://grafana.corp/d"); !reflect.DeepEqual(got, want) {
		t.Errorf("proxy-only rule routed a link: got %+v", got)
	}
}

func TestPACErrors(t *testing.T) {
	for name, cfg := range map[string]string{
		"no port":    "[[rule]]\nmatch = [\"x\"]\nproxy = \"socks5://127.0.0.1\"",
		"bad scheme": "[[rule]]\nmatch = [\"x\"]\nproxy = \"ftp://127.0.0.1:21\"",
		"no scheme":  "[[rule]]\nmatch = [\"x\"]\nproxy = \"127.0.0.1:1055\"",
	} {
		if _, err := Parse([]byte(cfg)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

// A proxied rule that also matches paths is a reasonable thing to write: the
// paths still route clicked links, and the PAC uses the host patterns.
func TestPACWarnings(t *testing.T) {
	configDir(t, map[string]string{
		"config.toml": `include = ["work.toml"]`,
		"work.toml": `
[[rule]]
name = "Work"
match = ["github.com/org/*", "*.corp.cloud"]
args = ["--profile-directory=Profile 1"]
proxy = "socks5://127.0.0.1:1055"

[[rule]]
name = "Regex only"
regex = "^https://x\\.example/"
proxy = "socks5://127.0.0.1:1055"
`,
	})
	c, err := Load()
	if err != nil {
		t.Fatalf("config must still load: %v", err)
	}
	if len(c.Warnings) != 2 ||
		!strings.HasPrefix(c.Warnings[0], "work.toml: Work: proxy skips path patterns") ||
		!strings.HasPrefix(c.Warnings[1], "work.toml: Regex only: proxy ignores regex") {
		t.Errorf("warnings = %q", c.Warnings)
	}
	pac := c.PAC()
	if !strings.Contains(pac, `shExpMatch(host, "*.corp.cloud")`) {
		t.Errorf("host pattern missing from PAC:\n%s", pac)
	}
	for _, line := range strings.Split(pac, "\n") {
		if strings.Contains(line, "github") && !strings.HasPrefix(strings.TrimSpace(line), "//") {
			t.Errorf("path pattern leaked into PAC code: %q", line)
		}
	}
	if strings.Count(pac, "return \"SOCKS5") != 1 {
		t.Errorf("want only the Work rule in the PAC:\n%s", pac)
	}
	if d := c.Route("https://github.com/org/repo"); d.Rule != "Work" {
		t.Errorf("path pattern stopped routing links: %+v", d)
	}
}

func TestPACTailscaleRelay(t *testing.T) {
	c, err := Parse([]byte(`
[[rule]]
name = "Other"
match = ["grafana.corp"]
proxy = "http://10.0.0.1:3128"

[[rule]]
name = "Work tailnet"
match = ["*.corp.local", "corp.ts.net"]
proxy = "socks5://127.0.0.1:1055"
resolver = "tailscale:~/.local/share/tailscale-work/tailscaled.sock"
`))
	if err != nil {
		t.Fatal(err)
	}
	pac := c.PAC()
	if !strings.Contains(pac, `return "SOCKS5 `+RelayAddr+`";`) || strings.Contains(pac, "1055") {
		t.Errorf("resolver rule should point the PAC at the relay:\n%s", pac)
	}

	home, _ := os.UserHomeDir()
	sock := filepath.Join(home, ".local/share/tailscale-work/tailscaled.sock")
	want := ProxyRoute{Rule: "Work tailnet", Upstream: "127.0.0.1:1055", Tailscale: sock}
	for _, h := range []string{"svc.corp.local", "Svc.Corp.Local.", "corp.ts.net", "box.corp.ts.net"} {
		if got, ok := c.ProxyFor(h); !ok || got != want {
			t.Errorf("ProxyFor(%q) = %+v, %v", h, got, ok)
		}
	}
	for _, h := range []string{"grafana.corp", "corp.local", "example.com", "notcorp.ts.net"} {
		if got, ok := c.ProxyFor(h); ok {
			t.Errorf("ProxyFor(%q) = %+v, want no relay route", h, got)
		}
	}
	if hosts := c.ProxiedHosts(); !strings.Contains(strings.Join(hosts, "\n"), "*.corp.local → socks5://127.0.0.1:1055 (resolver tailscale:~/.local/share/tailscale-work/tailscaled.sock)") {
		t.Errorf("ProxiedHosts = %q", hosts)
	}
}

func TestResolverErrors(t *testing.T) {
	for _, tc := range []struct{ rule, want string }{
		{`proxy = "http://127.0.0.1:1056"` + "\n" + `resolver = "tailscale:/tmp/ts.sock"`, "socks5"},
		{`app = "Firefox"` + "\n" + `resolver = "tailscale:/tmp/ts.sock"`, "socks5"},
		{`proxy = "socks5://127.0.0.1:1055"` + "\n" + `resolver = "tailscale:ts.sock"`, "absolute"},
		{`proxy = "socks5://127.0.0.1:1055"` + "\n" + `resolver = "/tmp/ts.sock"`, "tailscale:<socket>"},
		{`proxy = "socks5://127.0.0.1:1055"` + "\n" + `resolver = "tcp://10.0.0.2:53"`, "tailscale:<socket>"},
	} {
		_, err := Parse([]byte("[[rule]]\nmatch = [\"x.local\"]\n" + tc.rule + "\n"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\nerr = %v, want it to mention %q", tc.rule, err, tc.want)
		}
	}
}
