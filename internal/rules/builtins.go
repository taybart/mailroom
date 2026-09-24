package rules

import (
	"net/url"
	"regexp"
	"strings"
)

// A builtin rewrite returns false when the URL isn't something it knows how
// to convert, so the rule is skipped and routing continues.
var builtins = map[string]func(*url.URL) (string, bool){
	"zoom":  zoom,
	"teams": teams,
}

var zoomJoin = regexp.MustCompile(`^/(?:j|w)/(\d+)`)

// zoom turns https://acme.zoom.us/j/123?pwd=x into a zoommtg:// join link.
func zoom(u *url.URL) (string, bool) {
	m := zoomJoin.FindStringSubmatch(u.Path)
	if m == nil {
		return "", false
	}
	q := url.Values{}
	q.Set("action", "join")
	q.Set("confno", m[1])
	if pwd := u.Query().Get("pwd"); pwd != "" {
		q.Set("pwd", pwd)
	}
	return "zoommtg://" + u.Hostname() + "/join?" + q.Encode(), true
}

// teams turns https://teams.microsoft.com/l/... into msteams:/l/...
func teams(u *url.URL) (string, bool) {
	if !strings.HasPrefix(u.Path, "/l/") {
		return "", false
	}
	out := "msteams:" + u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out, true
}
