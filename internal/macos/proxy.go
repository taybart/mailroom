//go:build darwin

package macos

import (
	"fmt"
	"os/exec"
	"strings"
)

// SystemPAC reports whether the active network's proxy settings use the
// PAC file at url. It reads the settings macOS is using right now, so a
// network service that wasn't set (a new dock, say) shows up as false.
func SystemPAC(url string) bool {
	out, err := exec.Command("scutil", "--proxy").Output()
	if err != nil {
		return false
	}
	var on, ours bool
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "ProxyAutoConfigEnable":
			on = strings.TrimSpace(v) == "1"
		case "ProxyAutoConfigURLString":
			ours = strings.TrimSpace(v) == url
		}
	}
	return on && ours
}

// SetSystemPAC points every enabled network service at the PAC file at
// url. Every service, not just the current one, so switching between Wi-Fi,
// a dock or a VPN keeps it.
func SetSystemPAC(url string) error {
	services, err := networkServices()
	if err != nil {
		return err
	}
	for _, s := range services {
		if err := networksetup("-setautoproxyurl", s, url); err != nil {
			return err
		}
	}
	return nil
}

// ClearSystemPAC turns off automatic proxy configuration on services that
// use the PAC file at url, leaving any other PAC alone.
func ClearSystemPAC(url string) error {
	services, err := networkServices()
	if err != nil {
		return err
	}
	for _, s := range services {
		out, err := exec.Command("networksetup", "-getautoproxyurl", s).Output()
		if err != nil || !strings.Contains(string(out), "URL: "+url+"\n") {
			continue
		}
		if err := networksetup("-setautoproxystate", s, "off"); err != nil {
			return err
		}
	}
	return nil
}

// networkServices lists enabled services by name, e.g. "Wi-Fi".
func networkServices() ([]string, error) {
	out, err := exec.Command("networksetup", "-listallnetworkservices").Output()
	if err != nil {
		return nil, fmt.Errorf("networksetup: %w", err)
	}
	var services []string
	// The first line is a note about the asterisk, which marks a
	// disabled service.
	for _, line := range strings.Split(string(out), "\n")[1:] {
		if line != "" && !strings.HasPrefix(line, "*") {
			services = append(services, line)
		}
	}
	return services, nil
}

func networksetup(args ...string) error {
	out, err := exec.Command("networksetup", args...).CombinedOutput()
	// networksetup sometimes exits 0 and prints the error instead.
	if msg := strings.TrimSpace(string(out)); err != nil || msg != "" {
		return fmt.Errorf("networksetup %s: %v %s", strings.Join(args, " "), err, msg)
	}
	return nil
}
