// Package tsdns resolves names with a tailscaled's own DNS resolver, through
// its LocalAPI socket.
//
// A tailscaled in userspace mode applies its tailnet's split DNS (for
// example, a private Route 53 zone served through a subnet router) only to
// its own resolver. Its SOCKS5 server resolves names with the operating
// system instead, which knows nothing about those routes. Asking the LocalAPI
// gets the answer the tailnet intends.
package tsdns

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	typeA    = 1
	typeAAAA = 28
)

// minTTL keeps very short TTLs (Cloud Map uses 10s) from causing a LocalAPI
// call on almost every connection.
const minTTL = 5 * time.Second

// Resolver queries tailscaled LocalAPI sockets and caches the answers for
// their TTL. The zero value is ready to use.
type Resolver struct {
	// Timeout bounds one lookup, both queries included. Zero means 5s.
	Timeout time.Duration

	mu      sync.Mutex
	clients map[string]*http.Client
	cache   map[cacheKey]cached
	now     func() time.Time // for tests
}

type cacheKey struct{ socket, host string }

type cached struct {
	addrs   []netip.Addr
	expires time.Time
}

// Lookup returns host's addresses as resolved by the tailscaled listening on
// socket. It asks for A records first and AAAA only if there are none.
func (r *Resolver) Lookup(ctx context.Context, socket, host string) ([]netip.Addr, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	key := cacheKey{socket, host}
	now := r.clock()

	r.mu.Lock()
	if c, ok := r.cache[key]; ok && now.Before(c.expires) {
		r.mu.Unlock()
		return c.addrs, nil
	}
	r.mu.Unlock()

	timeout := r.Timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var addrs []netip.Addr
	var ttl time.Duration
	var err error
	for _, qtype := range []string{"A", "AAAA"} {
		var msg []byte
		if msg, err = r.query(ctx, socket, host, qtype); err != nil {
			return nil, err
		}
		if addrs, ttl, err = parseAnswers(msg); err != nil {
			return nil, err
		}
		if len(addrs) > 0 {
			break
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%s: no A or AAAA records", host)
	}

	r.mu.Lock()
	if r.cache == nil {
		r.cache = map[cacheKey]cached{}
	}
	r.cache[key] = cached{addrs, now.Add(max(ttl, minTTL))}
	r.mu.Unlock()
	return addrs, nil
}

func (r *Resolver) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *Resolver) client(socket string) *http.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.clients[socket]; c != nil {
		return c
	}
	var d net.Dialer
	c := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "unix", socket)
		},
	}}
	if r.clients == nil {
		r.clients = map[string]*http.Client{}
	}
	r.clients[socket] = c
	return c
}

// query is what `tailscale dns query` does: the daemon forwards the
// question to whichever resolver its DNS config routes the name to, and
// returns the raw DNS response.
func (r *Resolver) query(ctx context.Context, socket, host, qtype string) ([]byte, error) {
	u := "http://local-tailscaled.sock/localapi/v0/dns-query?" + url.Values{"name": {host}, "type": {qtype}}.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Sec-Tailscale", "localapi")
	resp, err := r.client(socket).Do(req)
	if err != nil {
		return nil, fmt.Errorf("tailscaled at %s: %w", socket, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tailscaled dns-query %s %s: %s: %s", host, qtype, resp.Status, strings.TrimSpace(string(body)))
	}
	var out struct{ Bytes []byte }
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("tailscaled dns-query: %w", err)
	}
	return out.Bytes, nil
}

var rcodes = map[uint16]string{1: "FORMERR", 2: "SERVFAIL", 3: "NXDOMAIN", 4: "NOTIMP", 5: "REFUSED"}

// parseAnswers pulls the A and AAAA records out of a DNS response, along
// with the smallest TTL among them. Other records, like the CNAMEs in front
// of them, are skipped.
func parseAnswers(msg []byte) ([]netip.Addr, time.Duration, error) {
	if len(msg) < 12 {
		return nil, 0, errors.New("dns response too short")
	}
	if rc := binary.BigEndian.Uint16(msg[2:]) & 0xf; rc != 0 {
		name := rcodes[rc]
		if name == "" {
			name = fmt.Sprintf("rcode %d", rc)
		}
		return nil, 0, errors.New(name)
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	an := int(binary.BigEndian.Uint16(msg[6:]))
	off := 12
	var err error
	for range qd {
		if off, err = skipName(msg, off); err != nil {
			return nil, 0, err
		}
		off += 4 // type, class
	}
	var addrs []netip.Addr
	var ttl uint32
	for range an {
		if off, err = skipName(msg, off); err != nil {
			return nil, 0, err
		}
		if off+10 > len(msg) {
			return nil, 0, errors.New("dns answer truncated")
		}
		typ := binary.BigEndian.Uint16(msg[off:])
		t := binary.BigEndian.Uint32(msg[off+4:])
		n := int(binary.BigEndian.Uint16(msg[off+8:]))
		off += 10
		if off+n > len(msg) {
			return nil, 0, errors.New("dns answer truncated")
		}
		data := msg[off : off+n]
		off += n
		var a netip.Addr
		switch {
		case typ == typeA && n == 4:
			a = netip.AddrFrom4([4]byte(data))
		case typ == typeAAAA && n == 16:
			a = netip.AddrFrom16([16]byte(data))
		default:
			continue
		}
		if len(addrs) == 0 || t < ttl {
			ttl = t
		}
		addrs = append(addrs, a)
	}
	return addrs, time.Duration(ttl) * time.Second, nil
}

// skipName steps over a possibly compressed domain name.
func skipName(msg []byte, off int) (int, error) {
	for {
		if off >= len(msg) {
			return 0, errors.New("dns name truncated")
		}
		b := msg[off]
		switch {
		case b == 0:
			return off + 1, nil
		case b&0xc0 == 0xc0:
			return off + 2, nil
		default:
			off += 1 + int(b)
		}
	}
}
