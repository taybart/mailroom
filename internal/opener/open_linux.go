package opener

import (
	"os/exec"
	"slices"

	"github.com/taybart/mailroom/internal/rules"
)

// On Linux, App is a command on $PATH (or an absolute path).
func command(d rules.Decision) *exec.Cmd {
	if d.App == "" {
		return exec.Command("xdg-open", d.URL)
	}
	return exec.Command(d.App, slices.Concat(d.Args, []string{d.URL})...)
}
