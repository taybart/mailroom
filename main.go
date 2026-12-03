// Mailroom registers as the default browser and forwards each clicked link
// to the app a rule picks, or to your real browser.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/taybart/mailroom/internal/opener"
	"github.com/taybart/mailroom/internal/rules"
	"github.com/taybart/mailroom/internal/tsdns"
)

const usage = `usage: mailroom [command]

  (no command)   run the menubar app (macOS)
  open <url>     route a URL and open it
  test <url>     show where a URL would go without opening it
  config         print the config path, creating it if needed
  pac            print the proxy auto-config script built from the rules
  resolve <host> look a host up the way the relay does, with the resolver
                 of the rule that proxies it
  install        register as a browser (Linux)
`

func main() {
	args := os.Args[1:]
	// Older macOS passes a process serial number when launched from Finder.
	if len(args) > 0 && strings.HasPrefix(args[0], "-psn_") {
		args = nil
	}
	if len(args) == 0 {
		runApp()
		return
	}

	switch cmd := args[0]; {
	case cmd == "open" && len(args) == 2:
		if err := route(args[1]); err != nil {
			log.Fatal(err)
		}
	case cmd == "test" && len(args) == 2:
		cfg, err := rules.Load()
		if err != nil {
			fmt.Fprintln(os.Stderr, "config error, using fallback:", err)
		}
		d := cfg.Route(args[1])
		fmt.Printf("rule: %s\nurl:  %s\napp:  %s\n", orDash(d.Rule, "(none, fallback)"), d.URL, orDash(d.App, "(system handler)"))
		if len(d.Args) > 0 {
			fmt.Printf("args: %q\n", d.Args)
		}
		if len(cfg.Files) > 1 {
			fmt.Printf("from: %s\n", displayAll(cfg.Files))
		}
		if len(cfg.Missing) > 0 {
			fmt.Printf("missing: %s\n", displayAll(cfg.Missing))
		}
		for _, w := range cfg.Warnings {
			fmt.Printf("warning: %s\n", w)
		}
	case cmd == "config":
		p, err := rules.Ensure()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(p)
	case cmd == "pac":
		cfg, err := rules.Load()
		if err != nil {
			log.Fatal(err)
		}
		for _, w := range cfg.Warnings {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
		fmt.Print(cfg.PAC())
	case cmd == "resolve" && len(args) == 2:
		if err := resolveHost(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, "mailroom:", err)
			os.Exit(1)
		}
	case cmd == "install":
		if err := install(); err != nil {
			log.Fatal(err)
		}
	case strings.Contains(cmd, "://") && len(args) == 1:
		// Launchers that pass the bare URL as the only argument.
		if err := route(cmd); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func resolveHost(host string) error {
	cfg, err := rules.Load()
	if err != nil {
		return err
	}
	r, ok := cfg.ProxyFor(host)
	if !ok {
		return fmt.Errorf("no proxied rule with a resolver matches %s", host)
	}
	fmt.Printf("rule:  %s\nvia:   %s\nproxy: socks5://%s\n", r.Rule, r.Tailscale, r.Upstream)
	addrs, err := new(tsdns.Resolver).Lookup(context.Background(), r.Tailscale, host)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		fmt.Printf("addr:  %s\n", a)
	}
	return nil
}

// route loads the config fresh, so edits apply on the next click.
func route(u string) error {
	cfg, err := rules.Load()
	if err != nil {
		log.Printf("config error, sending to browser: %v", err)
	}
	d := cfg.Route(u)
	log.Printf("%s -> %s (%s) [%s]", u, d.URL, orDash(d.App, "system"), orDash(d.Rule, "fallback"))
	return opener.Open(d)
}

func orDash(s, dflt string) string {
	if s == "" {
		return dflt
	}
	return s
}

func displayAll(paths []string) string {
	short := make([]string, len(paths))
	for i, p := range paths {
		short[i] = rules.Display(p)
	}
	return strings.Join(short, ", ")
}
