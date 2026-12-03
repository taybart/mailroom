package tsdns

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A real answer from a work tailscaled for microblink.journeyid.lol.local A,
// forwarded to a Route 53 private zone.
const captured = "YyaBgAABAAEAAAAACm1pY3JvYmxpbmsJam91cm5leWlkA2xvbAVsb2NhbAAAAQABwAwAAQABAAAACgAECgEBuA=="

func TestParseCaptured(t *testing.T) {
	msg, _ := base64.StdEncoding.DecodeString(captured)
	addrs, ttl, err := parseAnswers(msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(addrs) != 1 || addrs[0] != netip.MustParseAddr("10.1.1.184") {
		t.Errorf("addrs = %v", addrs)
	}
	if ttl != 10*time.Second {
		t.Errorf("ttl = %v", ttl)
	}
}

func TestParseNXDOMAIN(t *testing.T) {
	msg := response(3, nil)
	if _, _, err := parseAnswers(msg); err == nil || err.Error() != "NXDOMAIN" {
		t.Errorf("err = %v, want NXDOMAIN", err)
	}
}

// response builds a DNS reply with a question for x.test and the given
// answers, each a CNAME followed by its address, to check that other record
// types are skipped.
func response(rcode uint16, answers []netip.Addr) []byte {
	name := []byte{1, 'x', 4, 't', 'e', 's', 't', 0}
	msg := make([]byte, 12)
	binary.BigEndian.PutUint16(msg[2:], 0x8180|rcode)
	binary.BigEndian.PutUint16(msg[4:], 1)
	binary.BigEndian.PutUint16(msg[6:], uint16(2*len(answers)))
	msg = append(msg, name...)
	msg = append(msg, 0, 1, 0, 1)
	for _, a := range answers {
		// CNAME x.test -> x.test, via a compression pointer to offset 12.
		msg = append(msg, 0xc0, 12, 0, 5, 0, 1, 0, 0, 0, 60, 0, 2, 0xc0, 12)
		typ := byte(typeA)
		if a.Is6() {
			typ = typeAAAA
		}
		b := a.AsSlice()
		msg = append(msg, 0xc0, 12, 0, typ, 0, 1, 0, 0, 0, 30, 0, byte(len(b)))
		msg = append(msg, b...)
	}
	return msg
}

func TestLookup(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "ts.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/localapi/v0/dns-query" || r.Header.Get("Sec-Tailscale") != "localapi" {
			http.Error(w, "bad request", 400)
			return
		}
		var addrs []netip.Addr
		switch r.URL.Query().Get("name") + " " + r.URL.Query().Get("type") {
		case "v4.test A":
			addrs = []netip.Addr{netip.MustParseAddr("10.1.1.184")}
		case "v6.test AAAA":
			addrs = []netip.Addr{netip.MustParseAddr("fd7a::1")}
		}
		json.NewEncoder(w).Encode(map[string][]byte{"Bytes": response(0, addrs)})
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })

	now := time.Unix(0, 0)
	r := &Resolver{now: func() time.Time { return now }}
	ctx := context.Background()

	got, err := r.Lookup(ctx, sock, "V4.test.")
	if err != nil || len(got) != 1 || got[0].String() != "10.1.1.184" {
		t.Fatalf("v4: %v %v", got, err)
	}
	if _, err := r.Lookup(ctx, sock, "v4.test"); err != nil || calls.Load() != 1 {
		t.Errorf("second lookup not cached: calls=%d err=%v", calls.Load(), err)
	}
	now = now.Add(31 * time.Second)
	if _, err := r.Lookup(ctx, sock, "v4.test"); err != nil || calls.Load() != 2 {
		t.Errorf("expired entry not refreshed: calls=%d err=%v", calls.Load(), err)
	}

	got, err = r.Lookup(ctx, sock, "v6.test")
	if err != nil || len(got) != 1 || got[0].String() != "fd7a::1" {
		t.Errorf("v6 fallback: %v %v", got, err)
	}
	if _, err := r.Lookup(ctx, sock, "none.test"); err == nil {
		t.Error("no records: want error")
	}
	if _, err := r.Lookup(ctx, filepath.Join(t.TempDir(), "missing.sock"), "v4.test"); err == nil {
		t.Error("missing socket: want error")
	}
}
