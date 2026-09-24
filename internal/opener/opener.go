// Package opener launches the app a rules.Decision points at.
package opener

import (
	"fmt"
	"strings"

	"github.com/taybart/mailroom/internal/rules"
)

func Open(d rules.Decision) error {
	if d.App == "" && rules.IsWeb(d.URL) {
		// Handing a web URL to the OS default would route it straight back
		// to us, forever.
		return fmt.Errorf("refusing to open %s without an app", d.URL)
	}
	cmd := command(d)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", strings.Join(cmd.Args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
