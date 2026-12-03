package relay

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

// echo serves a line-echo server and returns its port.
func echo(t *testing.T) string {
	l := listen(t)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				c.Write([]byte(line))
			}()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

// upstream stands in for tailscaled's SOCKS5 server: another relay that
// dials directly and records the hosts it was asked for.
func upstream(t *testing.T) (addr string, asked func() []string) {
	l := listen(t)
	var mu sync.Mutex
	var hosts []string
	s := &Server{Route: func(host string) Route {
		mu.Lock()
		hosts = append(hosts, host)
		mu.Unlock()
		return Route{}
	}}
	go s.Serve(l)
	return l.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), hosts...)
	}
}

func roundTrip(t *testing.T, relay, host, port string) error {
	t.Helper()
	c, err := net.Dial("tcp", relay)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := connect(c, host, port); err != nil {
		return err
	}
	c.Write([]byte("hi\n"))
	got, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return err
	}
	if got != "hi\n" {
		t.Errorf("echo = %q", got)
	}
	return nil
}

func TestRelay(t *testing.T) {
	port := echo(t)
	upAddr, asked := upstream(t)

	var resolved []string
	l := listen(t)
	s := &Server{
		Route: func(host string) Route {
			switch host {
			case "svc.corp.local", "broken.invalid":
				return Route{Upstream: upAddr, Tailscale: "/fake.sock"}
			}
			return Route{}
		},
		Resolve: func(_ context.Context, socket, host string) ([]netip.Addr, error) {
			resolved = append(resolved, socket+" "+host)
			if host == "svc.corp.local" {
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
			return nil, errors.New("NXDOMAIN")
		},
	}
	go s.Serve(l)
	relay := l.Addr().String()

	// Resolved here, so the upstream only ever sees the IP.
	if err := roundTrip(t, relay, "svc.corp.local", port); err != nil {
		t.Fatal(err)
	}
	if got := asked(); len(got) != 1 || got[0] != "127.0.0.1" {
		t.Errorf("upstream asked for %q, want the resolved IP", got)
	}
	if len(resolved) != 1 || resolved[0] != "/fake.sock svc.corp.local" {
		t.Errorf("resolved = %q", resolved)
	}

	// A failed lookup passes the name on unchanged.
	if err := roundTrip(t, relay, "broken.invalid", port); err == nil {
		t.Error("broken.invalid: want an error, the upstream can't resolve it either")
	}
	if got := asked(); got[len(got)-1] != "broken.invalid" {
		t.Errorf("upstream asked for %q, want the original name", got)
	}

	// Hosts without a route are dialed directly and never resolved here.
	if err := roundTrip(t, relay, "localhost", port); err != nil {
		t.Errorf("direct: %v", err)
	}
	if err := roundTrip(t, relay, "127.0.0.1", port); err != nil {
		t.Errorf("IP direct: %v", err)
	}
	if len(resolved) != 2 {
		t.Errorf("resolver called for hosts without a socket: %q", resolved)
	}
}
