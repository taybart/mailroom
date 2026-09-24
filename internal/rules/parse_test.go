package rules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// configDir points Path() at a temp dir and writes the given files into it.
func configDir(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	dir := filepath.Join(root, "mailroom")
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func ruleNames(c *Config) []string {
	var names []string
	for _, r := range c.Rules {
		names = append(names, r.Name)
	}
	return names
}

func TestInclude(t *testing.T) {
	dir := configDir(t, map[string]string{
		"config.toml": `
browser = "Firefox"
include = ["private.toml", "not-on-this-machine.toml", "conf.d/*.toml"]

[[rule]]
name = "Zoom"
match = ["zoom.us"]
rewrite = "zoom"
`,
		"private.toml": `
browser = "com.vivaldi.Vivaldi"

[[rule]]
name = "Work"
match = ["*.corp.example"]
args = ["--profile-directory=Profile 1"]
`,
		"conf.d/a.toml": `
include = ["nested/b.toml"]
[[rule]]
match = ["a.example"]
app = "A"
`,
		"conf.d/nested/b.toml": `
[[rule]]
name = "B"
match = ["b.example"]
app = "B"
`,
	})

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Browser != "com.vivaldi.Vivaldi" {
		t.Errorf("browser = %q, want the included override", c.Browser)
	}
	want := []string{"Work", "B", "rule 1", "Zoom"}
	if got := ruleNames(c); !reflect.DeepEqual(got, want) {
		t.Errorf("rules = %q, want %q", got, want)
	}
	wantFiles := []string{"config.toml", "private.toml", "conf.d/a.toml", "conf.d/nested/b.toml"}
	for i, f := range wantFiles {
		wantFiles[i] = filepath.Join(dir, f)
	}
	if !reflect.DeepEqual(c.Files, wantFiles) {
		t.Errorf("files = %q, want %q", c.Files, wantFiles)
	}
	if want := []string{filepath.Join(dir, "not-on-this-machine.toml")}; !reflect.DeepEqual(c.Missing, want) {
		t.Errorf("missing = %q, want %q", c.Missing, want)
	}
	if d := c.Route("https://x.corp.example/"); d.Rule != "Work" || d.App != "com.vivaldi.Vivaldi" {
		t.Errorf("Work rule routed to %+v", d)
	}
}

func TestIncludeErrors(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"bad rule names the file": {
			map[string]string{
				"config.toml":  `include = ["private.toml"]`,
				"private.toml": "[[rule]]\nmatch = [\"x\"]",
			},
			"private.toml: rule 1: needs app",
		},
		"cycle": {
			map[string]string{
				"config.toml": `include = ["a.toml"]`,
				"a.toml":      `include = ["config.toml"]`,
			},
			"include cycle",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			configDir(t, tc.files)
			c, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if c == nil || c.Browser == "" {
				t.Error("Load must still return a usable config")
			}
		})
	}
}
