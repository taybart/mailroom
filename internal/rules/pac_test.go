package rules

import (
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
