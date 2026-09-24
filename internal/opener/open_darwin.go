package opener

import (
	"os/exec"
	"strings"

	"github.com/taybart/mailroom/internal/rules"
)

func command(d rules.Decision) *exec.Cmd {
	if d.App == "" {
		return exec.Command("open", d.URL)
	}
	flag := "-a"
	if isBundleID(d.App) {
		flag = "-b"
	}
	if len(d.Args) == 0 {
		return exec.Command("open", flag, d.App, d.URL)
	}
	// open ignores --args when the app is already running, so -n starts a
	// fresh process. Chromium browsers hand that off to the running
	// instance, which is what makes profile flags work.
	args := append([]string{"-n", flag, d.App, "--args"}, d.Args...)
	return exec.Command("open", append(args, d.URL)...)
}

// isBundleID tells "com.google.Chrome" from app names like "zoom.us" or
// paths like "/Applications/Firefox.app".
func isBundleID(s string) bool {
	return strings.Count(s, ".") >= 2 && !strings.ContainsAny(s, " /")
}
