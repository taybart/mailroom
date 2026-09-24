package opener

import (
	"os/exec"

	"github.com/taybart/mailroom/internal/rules"
)

// On Windows, App is anything `start` can resolve: an exe name registered
// under App Paths (msedge, chrome) or a full path.
func command(d rules.Decision) *exec.Cmd {
	if d.App == "" {
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", d.URL)
	}
	args := append([]string{"/c", "start", "", d.App}, d.Args...)
	return exec.Command("cmd", append(args, d.URL)...)
}
