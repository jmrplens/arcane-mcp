// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// policy parses entries or fails the test.
func policy(t *testing.T, entries ...string) *DestinationPolicy {
	t.Helper()
	p, err := ParseNetworks(entries)
	if err != nil {
		t.Fatalf("ParseNetworks(%q): %v", entries, err)
	}
	return p
}

// TestDestinationPolicy_Classes holds each address class against each
// keyword: the rows of gitlab-mcp-server's destination tests that apply,
// with this server's list in place of its single switch.
func TestDestinationPolicy_Classes(t *testing.T) {
	tests := []struct {
		addr                               string
		public, private, loopback, refused bool
	}{
		{addr: "93.184.216.34", public: true},
		{addr: "2606:4700::6810:84e5", public: true},
		{addr: "10.1.2.3", private: true},
		{addr: "172.16.0.1", private: true},
		{addr: "192.168.1.10", private: true},
		{addr: "100.64.0.1", private: true},
		{addr: "fd12:3456::1", private: true},
		{addr: "::ffff:10.0.0.1", private: true},
		{addr: "2002:a00:1::", private: true},
		{addr: "::a00:1", private: true},
		{addr: "64:ff9b::a00:1", private: true},
		{addr: "64:ff9b::5db8:d822", public: true},
		{addr: "127.0.0.1", loopback: true},
		{addr: "127.9.9.9", loopback: true},
		{addr: "::1", loopback: true},
		{addr: "::ffff:127.0.0.1", loopback: true},
		{addr: "169.254.169.254", refused: true},
		{addr: "169.254.170.2", refused: true},
		{addr: "fd00:ec2::254", refused: true},
		{addr: "fd00:ec2::254%eth0", refused: true},
		{addr: "100.100.100.200", refused: true},
		{addr: "::ffff:169.254.169.254", refused: true},
		{addr: "64:ff9b::a9fe:a9fe", refused: true},
		{addr: "64:ff9b:1:a9fe:a9:fe00::", refused: true},
		{addr: "169.254.1.1", refused: true},
		{addr: "fe80::1", refused: true},
		{addr: "0.0.0.0", refused: true},
		{addr: "0.1.2.3", refused: true},
		{addr: "::", refused: true},
		{addr: "224.0.0.1", refused: true},
		{addr: "ff02::1", refused: true},
		{addr: "255.255.255.255", refused: true},
		{addr: "239.1.1.1", refused: true},
		{addr: "ff01::1", refused: true},
		{addr: "64:ff9b::a9fe:101", refused: true},
		{addr: "64:ff9b:1::1", refused: true},
		{addr: "64:ff9b:1:0:100::", public: true},
		// Only the /96 layout is well formed here (8.8.8.8): the /48 one
		// would read 10.0.0.0 but its suffix is not zero.
		{addr: "64:ff9b:1:a00::808:808", public: true},
		{addr: "168.63.129.16", refused: true},
		{addr: "240.0.0.1", refused: true},
		{addr: "254.1.2.3", refused: true},
		{addr: "198.18.0.1", private: true},
		{addr: "198.19.255.255", private: true},
		{addr: "fec0::1", private: true},
		{addr: "2001:0:4136:e378:8000:63bf:3fff:fdd2", private: true},
		{addr: "2001:db8::1", public: true},
	}
	keywords := map[string]func(row int) bool{
		NetworksPublic:   func(i int) bool { return tests[i].public },
		NetworksPrivate:  func(i int) bool { return tests[i].private },
		NetworksLoopback: func(i int) bool { return tests[i].loopback },
	}
	for kw, want := range keywords {
		p := policy(t, kw)
		for i, tt := range tests {
			err := p.Permits(netip.MustParseAddr(tt.addr))
			if got := err == nil; got != want(i) {
				t.Errorf("%s: Permits(%s) = %v, want permitted %v", kw, tt.addr, err, want(i))
			}
			if err != nil && !errors.Is(err, ErrDestinationRefused) {
				t.Errorf("%s: Permits(%s) = %v, not an ErrDestinationRefused", kw, tt.addr, err)
			}
		}
	}
	if err := policy(t, "public").Permits(netip.Addr{}); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("Permits(the zero address) = %v", err)
	}
	all := policy(t, "public", "private", "loopback")
	for _, tt := range tests {
		if err := all.Permits(netip.MustParseAddr(tt.addr)); (err != nil) != tt.refused {
			t.Errorf("every keyword: Permits(%s) = %v, want refused %v", tt.addr, err, tt.refused)
		}
	}
}

// TestDestinationPolicy_ListedRange: a CIDR permits what it contains and
// nothing else, and never a metadata or link-local address it contains.
func TestDestinationPolicy_ListedRange(t *testing.T) {
	p := policy(t, "192.168.1.0/24", "169.254.0.0/16", "fd00::/8")
	for addr, want := range map[string]bool{
		"192.168.1.20": true, "::ffff:192.168.1.20": true, "192.168.2.1": false, "8.8.8.8": false,
		"169.254.169.254": false, "169.254.10.10": false, "fd00:ec2::254": false, "fd00::5": true,
	} {
		if err := p.Permits(netip.MustParseAddr(addr)); (err == nil) != want {
			t.Errorf("Permits(%s) = %v, want permitted %v", addr, err, want)
		}
	}
	if !strings.Contains(p.Permits(netip.MustParseAddr("8.8.8.8")).Error(), "does not list") {
		t.Error("a refusal by the list does not say so")
	}
	if !strings.Contains(p.Permits(netip.MustParseAddr("169.254.169.254")).Error(), "no setting permits") {
		t.Error("a metadata refusal does not say no setting permits it")
	}
	if p.String() != "192.168.1.0/24,169.254.0.0/16,fd00::/8" {
		t.Errorf("String = %q", p.String())
	}
}

func TestParseNetworks_Refusals(t *testing.T) {
	for _, entries := range [][]string{{}, {" ", ""}, {"intranet"}, {"10.0.0.0/33"}, {"::ffff:0:0/95"}, {"public", "nope"}} {
		if _, err := ParseNetworks(entries); err == nil {
			t.Errorf("ParseNetworks(%q) accepted", entries)
		}
	}
	if _, err := ParseNetworks([]string{"::ffff:0:0/96"}); err != nil {
		t.Errorf("the whole IPv4-mapped space as a /96: %v", err)
	}
	p := policy(t, " Public ", "::ffff:10.0.0.0/104")
	if !p.public || len(p.prefixes) != 1 {
		t.Errorf("policy = %+v", p)
	}
}

func TestDestinationPolicy_CheckHost(t *testing.T) {
	p := policy(t, "public")
	for host, refused := range map[string]bool{
		"10.0.0.1": true, "[::1]": true, "169.254.169.254": true, "arcane.example.com": false, "8.8.8.8": false, "[2606:4700::1]": false,
	} {
		if err := p.CheckHost(host); (err != nil) != refused {
			t.Errorf("CheckHost(%q) = %v, want refused %v", host, err, refused)
		}
	}
}

// TestDestinationPolicy_Transport_JudgesTheResolvedAddress dials through the
// real transport: a loopback server is refused under public (by its address
// and by a name that resolves to it, which only a check after resolution
// can see) and served under loopback; nothing reaches the server when
// refused, and no proxy from the environment is used.
func TestDestinationPolicy_Transport_JudgesTheResolvedAddress(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	get := func(p *DestinationPolicy, url string) error {
		hc := &http.Client{Transport: p.Transport(), Timeout: 5 * time.Second}
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := hc.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	for _, url := range []string{srv.URL, "http://localhost:" + port} {
		if err := get(policy(t, "public"), url); !errors.Is(err, ErrDestinationRefused) {
			t.Errorf("public: GET %s = %v, want a refusal", url, err)
		}
	}
	if hits != 0 {
		t.Fatalf("a refused dial reached the server %d times", hits)
	}
	if err := get(policy(t, "loopback"), srv.URL); err != nil || hits != 1 {
		t.Errorf("loopback: GET = %v, hits %d", err, hits)
	}
}

// TestDestinationPolicy_Redirect: a same-origin redirect is dialed through
// the same guard (a hop that re-resolves is judged again), and the client's
// SameOriginRedirect refuses any other origin before dialing it.
func TestDestinationPolicy_Redirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/hop":
			http.Redirect(w, r, "/api/version", http.StatusFound)
		case "/api/away":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		default:
			_, _ = io.WriteString(w, `{"currentVersion":"v2.17.3"}`)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{BaseURL: srv.URL, APIKey: "k", HTTPClient: &http.Client{Transport: policy(t, "loopback").Transport()}})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/hop"})
	if err != nil {
		t.Fatalf("a same-origin hop: %v", err)
	}
	_ = resp.Body.Close()
	away, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/away"})
	if err == nil {
		_ = away.Body.Close()
	}
	if !errors.Is(err, ErrRedirectRefused) {
		t.Errorf("a hop to the metadata address = %v, want ErrRedirectRefused", err)
	}
	if err = policy(t, "loopback").control(context.Background(), "tcp", "169.254.169.254:80", nil); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("control(metadata) = %v", err)
	}
	if err = policy(t, "loopback").control(context.Background(), "tcp", "nonsense", nil); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("control(no port) = %v", err)
	}
	if err = policy(t, "loopback").control(context.Background(), "tcp", "name:80", nil); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("control(a name) = %v", err)
	}
}

func TestCanonicalURL(t *testing.T) {
	ok := map[string]string{
		"https://Arcane.Example.COM":            "https://arcane.example.com",
		"https://arcane.example.com:443/":       "https://arcane.example.com",
		"http://arcane.example.com:80":          "http://arcane.example.com",
		"HTTP://arcane.example.com:3552/api/":   "http://arcane.example.com:3552",
		"https://example.com/arcane//":          "https://example.com/arcane",
		"https://example.com/arcane/api":        "https://example.com/arcane",
		"https://10.0.0.5:3552":                 "https://10.0.0.5:3552",
		"http://[2001:DB8::1]:3552":             "http://[2001:db8::1]:3552",
		"https://example.com/a%2Fb":             "https://example.com/a%2Fb",
		"https://xn--arcne-0qa.example.com:444": "https://xn--arcne-0qa.example.com:444",
	}
	exact := "https://example.com/" + strings.Repeat("a", 2048-len("https://example.com/"))
	if got, err := CanonicalURL(exact); err != nil || got != exact {
		t.Errorf("a URL of exactly 2048 bytes: %v", err)
	}
	for _, port := range []string{"1", "65535"} {
		if got, err := CanonicalURL("https://a.example.com:" + port); err != nil || got != "https://a.example.com:"+port {
			t.Errorf("port %s: %q %v", port, got, err)
		}
	}
	if _, err := CanonicalURL("https://a\x80b.example.com"); err == nil {
		t.Error("a host with the byte 0x80 was accepted")
	}
	if got, err := CanonicalURL("\t https://10.0.0.5 "); err != nil || got != "https://10.0.0.5" {
		t.Errorf("CanonicalURL with spaces around = %q, %v", got, err)
	}
	for in, want := range ok {
		got, err := CanonicalURL(in)
		if err != nil || got != want {
			t.Errorf("CanonicalURL(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", "arcane.example.com", "ftp://arcane.example.com", "https://", "https://user:pw@arcane.example.com",
		"https://arcane.example.com/?x=1", "https://arcane.example.com/?", "https://arcane.example.com/#f", "https://arcane.example.com#",
		"https://arcane.example.com:0", "https://arcane.example.com:99999", "https://arcane.example.com:x",
		"https://\u0130stanbul.example.com", "https://example.com/a/../b", "https://example.com/%2e%2e/b", "mailto:a@b",
		"https://example.com/" + strings.Repeat("a", 2048), "https://exa mple.com", "http://[::1",
		"https:arcane.example.com", "https://arcane.example.com:99999999999999999999",
		"http://[fe80::1%25lo]:18555", "http://[fe80::1%25eth0]",
	}
	for _, in := range bad {
		if got, err := CanonicalURL(in); err == nil {
			t.Errorf("CanonicalURL(%q) = %q, want an error", in, got)
		} else if in != "" && strings.Contains(err.Error(), in) {
			t.Errorf("the error quotes the value: %v", err)
		}
	}
}

func TestURLOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/arcane": "https://example.com", "http://10.0.0.5:3552": "http://10.0.0.5:3552", "nonsense": "",
	} {
		if got := URLOrigin(in); got != want {
			t.Errorf("URLOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPinnedTransport_ARebindingNameIsNotFollowed: a name checked once and
// pinned keeps reaching the address it was checked at, by name for the Host
// header and TLS, after the name moves to another address; an unpinned
// transport follows the move (and here fails, nothing listening there).
func TestPinnedTransport_ARebindingNameIsNotFollowed(t *testing.T) {
	var hosts []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hosts = append(hosts, r.Host)
		_, _ = io.WriteString(w, "arcane")
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	current := netip.MustParseAddr("127.0.0.1")
	p := policy(t, "loopback").WithLookup(func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "example.com" {
			return nil, errors.New("no such host")
		}
		return []netip.Addr{current}, nil
	})
	srvTransport, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("the test server's client has no *http.Transport")
	}
	roots := srvTransport.TLSClientConfig.RootCAs
	get := func(tr *http.Transport) (netip.Addr, error) {
		tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		var got netip.Addr
		trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { got, _ = ConnectedAddr(info.Conn) }}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), trace), http.MethodGet, "https://example.com:"+port+"/", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			return got, err
		}
		_ = resp.Body.Close()
		return got, nil
	}
	checked, err := get(p.Transport())
	if err != nil || checked != current {
		t.Fatalf("the check: %v, connected to %v", err, checked)
	}
	current = netip.MustParseAddr("127.0.0.2")
	if _, err = get(p.Transport()); err == nil {
		t.Fatal("an unpinned transport did not follow the name (the test proves nothing)")
	}
	if at, perr := get(p.PinnedTransport([]netip.Addr{checked})); perr != nil || at != checked {
		t.Fatalf("the pinned transport: %v, connected to %v", perr, at)
	}
	if hosts[len(hosts)-1] != "example.com:"+port {
		t.Errorf("Host %q, want the URL's name", hosts[len(hosts)-1])
	}
	// A name moved to a refused address: the unpinned transport refuses it,
	// the pinned one keeps the checked address.
	current = netip.MustParseAddr("10.9.9.9")
	if _, err = get(p.Transport()); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("rebound to a private address: %v", err)
	}
	if _, err = get(p.PinnedTransport([]netip.Addr{checked})); err != nil {
		t.Errorf("pinned, after the name moved to a private address: %v", err)
	}
	// A pinned address the policy refuses is refused all the same.
	if _, err = get(p.PinnedTransport([]netip.Addr{netip.MustParseAddr("169.254.169.254")})); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("a pinned metadata address: %v", err)
	}
}

func TestDestinationPolicy_ResolveFailures(t *testing.T) {
	p := policy(t, "loopback").WithLookup(func(context.Context, string) ([]netip.Addr, error) { return nil, nil })
	if _, err := p.Transport().DialContext(context.Background(), "tcp", "nowhere.test:80"); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("a name with no address: %v", err)
	}
	failing := policy(t, "loopback").WithLookup(func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("SERVFAIL") })
	if _, err := failing.Transport().DialContext(context.Background(), "tcp", "nowhere.test:80"); err == nil || !strings.Contains(err.Error(), "SERVFAIL") {
		t.Errorf("a failed lookup: %v", err)
	}
	if _, err := policy(t, "public").resolve(context.Background(), "nonexistent.invalid"); err == nil {
		t.Error("the system resolver found an .invalid name")
	}
	if _, err := policy(t, "loopback").Transport().DialContext(context.Background(), "tcp", "no port"); !errors.Is(err, ErrDestinationRefused) {
		t.Errorf("a dial address without a port: %v", err)
	}
	if _, ok := ConnectedAddr(&net.UnixConn{}); ok {
		t.Error("a unix connection has a TCP address")
	}
}

// TestPinnedTransport_WebSocketDialsThePinnedAddress: a client's WebSocket
// streams go through its pinned transport too, so a name that moved after
// the check does not move them.
func TestPinnedTransport_WebSocketDialsThePinnedAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), websocket.MessageText, []byte("hello"))
		_ = c.Close(websocket.StatusNormalClosure, "")
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	p := policy(t, "loopback").WithLookup(func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.2")}, nil
	})
	dial := func(tr *http.Transport) error {
		c, err := New(Options{BaseURL: "http://arcane.test:" + port, APIKey: "k", HTTPClient: &http.Client{Transport: tr}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := c.DialWebSocket(ctx, "/ws", nil, false)
		if err != nil {
			return err
		}
		_, msg, err := conn.Read(ctx)
		if err == nil && string(msg) != "hello" {
			t.Errorf("read %q", msg)
		}
		_ = conn.CloseNow()
		return err
	}
	if err := dial(p.Transport()); err == nil {
		t.Fatal("the unpinned dial reached the old address (the test proves nothing)")
	}
	if err := dial(p.PinnedTransport([]netip.Addr{netip.MustParseAddr("127.0.0.1")})); err != nil {
		t.Fatalf("the pinned dial: %v", err)
	}
}
