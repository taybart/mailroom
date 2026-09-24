package rules

import (
	"reflect"
	"testing"
)

func TestGlob(t *testing.T) {
	cases := []struct {
		p, s string
		want bool
	}{
		{"linear.app/*", "linear.app/acme/issue/X-1", true},
		{"linear.app/*", "linear.app/", true},
		{"*.atlassian.net", "acme.atlassian.net", true},
		{"*.atlassian.net", "atlassian.net", false},
		{"github.com/org/*", "github.com/other/x", false},
		{"a*b*c", "abc", true},
		{"a*b*c", "acb", false},
		{"exact", "exact", true},
	}
	for _, c := range cases {
		if got := glob(c.p, c.s); got != c.want {
			t.Errorf("glob(%q, %q) = %v, want %v", c.p, c.s, got, c.want)
		}
	}
}

func TestTemplateRoutes(t *testing.T) {
	c, err := Parse([]byte(Template()))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		in   string
		want Decision
	}{
		{
			"https://acme.zoom.us/j/123456?pwd=abc",
			Decision{URL: "zoommtg://acme.zoom.us/join?action=join&confno=123456&pwd=abc", Rule: "Zoom meetings"},
		},
		{
			// not a join link: the zoom builtin declines and it falls through
			"https://zoom.us/signin",
			Decision{URL: "https://zoom.us/signin", App: c.Browser},
		},
		{
			"https://linear.app/acme/issue/ENG-12/fix-it",
			Decision{URL: "linear://acme/issue/ENG-12/fix-it", Rule: "Linear"},
		},
		{
			"https://linear.app/pricing",
			Decision{URL: "https://linear.app/pricing", App: c.Browser},
		},
		{
			"https://example.com/",
			Decision{URL: "https://example.com/", App: c.Browser},
		},
	}
	for _, tc := range cases {
		if got := c.Route(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Route(%q)\n got %+v\nwant %+v", tc.in, got, tc.want)
		}
	}
}

func TestHostMatchesSubdomains(t *testing.T) {
	c, err := Parse([]byte(`
browser = "B"
[[rule]]
match = ["figma.com"]
app = "Figma"
`))
	if err != nil {
		t.Fatal(err)
	}
	for in, app := range map[string]string{
		"https://www.figma.com/design/x": "Figma",
		"https://figma.com":              "Figma",
		"https://notfigma.com":           "B",
	} {
		if got := c.Route(in).App; got != app {
			t.Errorf("Route(%q).App = %q, want %q", in, got, app)
		}
	}
}

func TestTeams(t *testing.T) {
	c, _ := Parse([]byte(`
[[rule]]
match = ["teams.microsoft.com"]
rewrite = "teams"
`))
	got := c.Route("https://teams.microsoft.com/l/meetup-join/19%3ameeting/0?context=x").URL
	want := "msteams:/l/meetup-join/19%3ameeting/0?context=x"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseErrors(t *testing.T) {
	for name, cfg := range map[string]string{
		"no matcher":     "[[rule]]\napp = \"X\"",
		"no action":      "[[rule]]\nmatch = [\"x\"]",
		"template no re": "[[rule]]\nmatch = [\"x\"]\nrewrite = \"foo://$1\"",
		"bad regex":      "[[rule]]\nregex = \"(\"\napp = \"X\"",
		"unknown key":    "brwser = \"x\"",
	} {
		if _, err := Parse([]byte(cfg)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestArgs(t *testing.T) {
	c, err := Parse([]byte(`
browser = "com.vivaldi.Vivaldi"
browser_args = ["--profile-directory=Profile 2"]

[[rule]]
match = ["*.atlassian.net"]
args = ["--profile-directory=Profile 1"]

[[rule]]
match = ["figma.com"]
app = "Figma"
`))
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]Decision{
		"https://acme.atlassian.net/x": {URL: "https://acme.atlassian.net/x", App: "com.vivaldi.Vivaldi", Args: []string{"--profile-directory=Profile 1"}, Rule: "rule 1"},
		"https://figma.com/x":          {URL: "https://figma.com/x", App: "Figma", Rule: "rule 2"},
		"https://example.com":          {URL: "https://example.com", App: "com.vivaldi.Vivaldi", Args: []string{"--profile-directory=Profile 2"}},
	} {
		if got := c.Route(in); !reflect.DeepEqual(got, want) {
			t.Errorf("Route(%q)\n got %+v\nwant %+v", in, got, want)
		}
	}
}

func TestFallbackKeepsBrowser(t *testing.T) {
	c := fallback([]byte(`
browser = "com.vivaldi.Vivaldi"
[[rule]]
match = ["x"]
bogus = true
`))
	if c.Browser != "com.vivaldi.Vivaldi" {
		t.Errorf("unknown key: got browser %q", c.Browser)
	}
	if c := fallback([]byte(`browser = `)); c.Browser != DefaultBrowser() {
		t.Errorf("bad toml: got browser %q", c.Browser)
	}
}
