// Package relay is a small SOCKS5 server that resolves names itself before
// passing connections on to another SOCKS5 proxy.
//
// It sits between the browser and a userspace tailscaled. That daemon's
// SOCKS5 server resolves names with the operating system, so it misses
// its tailnet's split DNS (private zones such as *.corp.local). The relay
// resolves those names with the daemon's own resolver first and hands the
// daemon an IP address instead.
package relay

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"time"
)

// Route says how to reach one host.
type Route struct {
	// Upstream is the SOCKS5 proxy (host:port) to send the connection
	// through. Empty means dial directly.
	Upstream string
	// Tailscale is a tailscaled LocalAPI socket to resolve the host with
	// before handing it to Upstream. Empty passes the name through as is.
	Tailscale string
}

type Server struct {
	// Route picks the route for a host the client asked for (a name, or
	// an IP address in string form).
	Route func(host string) Route
	// Resolve looks host up with the tailscaled at socket.
	Resolve func(ctx context.Context, socket, host string) ([]netip.Addr, error)
	Logf    func(format string, args ...any)
	// Timeout bounds the handshake, lookup and connect. Zero means 30s.
	Timeout time.Duration
}

func (s *Server) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.handle(c)
	}
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// SOCKS5 reply codes (RFC 1928).
const (
	repSucceeded       = 0
	repGeneralFailure  = 1
	repHostUnreachable = 4
	repCmdUnsupported  = 7
	repAddrUnsupported = 8
)

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	c.SetDeadline(time.Now().Add(timeout))
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	host, port, err := readRequest(c)
	if err != nil {
		var rep replyError
		if errors.As(err, &rep) {
			reply(c, byte(rep))
		}
		s.logf("relay: %v", err)
		return
	}

	up, err := s.dial(ctx, host, port)
	if err != nil {
		s.logf("relay: %s: %v", net.JoinHostPort(host, port), err)
		reply(c, repHostUnreachable)
		return
	}
	defer up.Close()
	if err := reply(c, repSucceeded); err != nil {
		return
	}
	c.SetDeadline(time.Time{})
	splice(c, up)
}

// dial reaches host:port the way its route says.
func (s *Server) dial(ctx context.Context, host, port string) (net.Conn, error) {
	r := Route{}
	if s.Route != nil {
		r = s.Route(host)
	}
	target := host
	if r.Tailscale != "" && s.Resolve != nil {
		if _, err := netip.ParseAddr(host); err != nil {
			addrs, err := s.Resolve(ctx, r.Tailscale, host)
			if err == nil {
				target = addrs[0].String()
			} else {
				// The upstream may still manage it (MagicDNS names,
				// public names), so this is no worse than before.
				s.logf("relay: resolving %s with tailscaled: %v; passing the name on", host, err)
			}
		}
	}
	addr := net.JoinHostPort(target, port)
	var d net.Dialer
	if r.Upstream == "" {
		return d.DialContext(ctx, "tcp", addr)
	}
	conn, err := d.DialContext(ctx, "tcp", r.Upstream)
	if err != nil {
		return nil, fmt.Errorf("upstream %s: %w", r.Upstream, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	if err := connect(conn, target, port); err != nil {
		conn.Close()
		return nil, fmt.Errorf("upstream %s: %w", r.Upstream, err)
	}
	conn.SetDeadline(time.Time{})
	return conn, nil
}

type replyError byte

func (e replyError) Error() string { return fmt.Sprintf("socks reply %d", byte(e)) }

// readRequest does the server side of the SOCKS5 greeting (no auth) and
// reads a CONNECT request.
func readRequest(c net.Conn) (host, port string, err error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		return "", "", err
	}
	if hdr[0] != 5 {
		return "", "", fmt.Errorf("not SOCKS5 (version %d)", hdr[0])
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return "", "", err
	}
	noAuth := false
	for _, m := range methods {
		noAuth = noAuth || m == 0
	}
	if !noAuth {
		c.Write([]byte{5, 0xff})
		return "", "", errors.New("client offered no supported auth method")
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return "", "", err
	}

	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil {
		return "", "", err
	}
	if req[0] != 5 {
		return "", "", fmt.Errorf("bad request version %d", req[0])
	}
	if req[1] != 1 {
		return "", "", fmt.Errorf("%w: command %d unsupported, only CONNECT", replyError(repCmdUnsupported), req[1])
	}
	host, err = readAddr(c, req[3])
	if err != nil {
		return "", "", err
	}
	var p [2]byte
	if _, err := io.ReadFull(c, p[:]); err != nil {
		return "", "", err
	}
	return host, strconv.Itoa(int(binary.BigEndian.Uint16(p[:]))), nil
}

func readAddr(r io.Reader, atyp byte) (string, error) {
	switch atyp {
	case 1, 4:
		n := 4
		if atyp == 4 {
			n = 16
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		a, _ := netip.AddrFromSlice(b)
		return a.String(), nil
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return "", err
		}
		b := make([]byte, n[0])
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		return string(b), nil
	}
	return "", fmt.Errorf("%w: address type %d", replyError(repAddrUnsupported), atyp)
}

func reply(c net.Conn, rep byte) error {
	_, err := c.Write([]byte{5, rep, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}

// connect does the client side of a SOCKS5 CONNECT on conn.
func connect(conn net.Conn, host, port string) error {
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return fmt.Errorf("bad port %q", port)
	}
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var sel [2]byte
	if _, err := io.ReadFull(conn, sel[:]); err != nil {
		return err
	}
	if sel[0] != 5 || sel[1] != 0 {
		return fmt.Errorf("proxy refused no-auth (method %d)", sel[1])
	}

	req := []byte{5, 1, 0}
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Is4() {
			req = append(req, 1)
		} else {
			req = append(req, 4)
		}
		req = append(req, a.AsSlice()...)
	} else {
		if len(host) > 255 {
			return errors.New("host name too long")
		}
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(p))
	if _, err := conn.Write(req); err != nil {
		return err
	}

	var rep [4]byte
	if _, err := io.ReadFull(conn, rep[:]); err != nil {
		return err
	}
	if rep[1] != repSucceeded {
		return fmt.Errorf("proxy could not connect to %s (reply %d)", net.JoinHostPort(host, port), rep[1])
	}
	if _, err := readAddr(conn, rep[3]); err != nil { // bound address
		return err
	}
	_, err = io.ReadFull(conn, make([]byte, 2))
	return err
}

// splice copies both ways until each side is done, passing half-closes on.
func splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			dst.Close()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
}
