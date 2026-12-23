// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRandomForwardedFor_IsATenSlashEightAddress(t *testing.T) {
	seen := map[string]bool{}
	for range 20 {
		a := RandomForwardedFor()
		ip := net.ParseIP(a)
		if ip == nil || ip.To4() == nil || !strings.HasPrefix(a, "10.") {
			t.Fatalf("RandomForwardedFor = %q, want an address in 10.0.0.0/8", a)
		}
		seen[a] = true
	}
	if len(seen) < 2 {
		t.Errorf("20 calls gave %d distinct addresses", len(seen))
	}
}

func TestXFFProxy_RewritesForwardedForAndKeepsHost(t *testing.T) {
	var (
		mu    sync.Mutex
		xffs  []string
		hosts []string
	)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		xffs = append(xffs, r.Header.Get("X-Forwarded-For"))
		hosts = append(hosts, r.Host)
		mu.Unlock()
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI())
	}))
	defer backend.Close()

	p, err := StartXFFProxy(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := p.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if !strings.HasPrefix(p.URL, "http://127.0.0.1:") {
		t.Fatalf("proxy URL = %q, want a loopback address", p.URL)
	}

	for range 3 {
		req, reqErr := http.NewRequestWithContext(context.Background(), http.MethodGet, p.URL+"/api/health?x=1", http.NoBody)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		resp, doErr := http.DefaultClient.Do(req)
		if doErr != nil {
			t.Fatal(doErr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if got := string(body); got != "GET /api/health?x=1" {
			t.Errorf("backend saw %q", got)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(xffs) != 3 {
		t.Fatalf("backend saw %d requests, want 3", len(xffs))
	}
	backendHost := strings.TrimPrefix(backend.URL, "http://")
	distinct := map[string]bool{}
	for i, x := range xffs {
		if !strings.HasPrefix(x, "10.") || strings.Contains(x, ",") {
			t.Errorf("request %d: X-Forwarded-For = %q, want one 10.x address replacing the client's", i, x)
		}
		if hosts[i] != backendHost {
			t.Errorf("request %d: Host = %q, want the target's %q", i, hosts[i], backendHost)
		}
		distinct[x] = true
	}
	if len(distinct) < 2 {
		t.Errorf("X-Forwarded-For did not change between requests: %v", xffs)
	}
}

func TestStartXFFProxy_RejectsRelativeTarget(t *testing.T) {
	for _, target := range []string{"", "localhost:3552", "/api", "://bad"} {
		t.Run(target, func(t *testing.T) {
			if p, err := StartXFFProxy(target); err == nil {
				_ = p.Close()
				t.Errorf("StartXFFProxy(%q) succeeded", target)
			}
		})
	}
}

// startTestXFFProxy starts an XFFProxy in front of target and stops it at
// the end of the test.
func startTestXFFProxy(t *testing.T, target string) *XFFProxy {
	t.Helper()
	p, err := StartXFFProxy(target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := p.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return p
}

func TestXFFProxy_ForwardsBodyAndCredentials(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		cookie, _ := r.Cookie("token")
		var cv string
		if cookie != nil {
			cv = cookie.Value
		}
		w.Header().Set("Set-Cookie", "session=s1")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, strings.Join([]string{r.Method, r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), cv, string(body)}, "|"))
	}))
	defer backend.Close()
	p := startTestXFFProxy(t, backend.URL)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, p.URL+"/api/auth/login", strings.NewReader(`{"username":"u"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("X-Api-Key", "arc_k")
	req.AddCookie(&http.Cookie{Name: "token", Value: "c1"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(resp.Body)
	if want := `POST|Bearer tok|arc_k|c1|{"username":"u"}`; string(got) != want {
		t.Errorf("backend saw %q, want %q", got, want)
	}
	if resp.StatusCode != http.StatusCreated || resp.Header.Get("Set-Cookie") != "session=s1" {
		t.Errorf("response = %d, Set-Cookie %q; want the backend's 201 and cookie", resp.StatusCode, resp.Header.Get("Set-Cookie"))
	}
}

func TestXFFProxy_StreamsBeforeTheResponseEnds(t *testing.T) {
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "first\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = io.WriteString(w, "last\n")
	}))
	defer backend.Close()
	defer close(release)
	p := startTestXFFProxy(t, backend.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL+"/api/events", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	// The backend holds the rest until release is closed, so reading the
	// first line proves the proxy flushed it.
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "first\n" {
		t.Fatalf("first streamed line = %q, %v", line, err)
	}
}

func TestXFFProxy_UpgradesWebSocket(t *testing.T) {
	xff := make(chan string, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		xff <- r.Header.Get("X-Forwarded-For")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		typ, msg, err := c.Read(r.Context())
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), typ, append([]byte("echo:"), msg...))
	}))
	defer backend.Close()
	p := startTestXFFProxy(t, backend.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.URL, "http")+"/api/ws/logs", nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	if x := <-xff; !strings.HasPrefix(x, "10.") {
		t.Errorf("upgrade request X-Forwarded-For = %q, want a 10.x address", x)
	}
	if err = c.Write(ctx, websocket.MessageText, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := c.Read(ctx)
	if err != nil || string(msg) != "echo:hi" {
		t.Fatalf("echo through the proxy = %q, %v", msg, err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
}

// The proxy opens a connection to the backend per request and keeps none
// idle, while the client's own connection to the proxy is kept alive.
func TestXFFProxy_OpensAnUpstreamConnectionPerRequest(t *testing.T) {
	var (
		mu       sync.Mutex
		upstream int
	)
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok "+r.Header.Get("Connection"))
	}))
	backend.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			mu.Lock()
			upstream++
			mu.Unlock()
		}
	}
	backend.Start()
	defer backend.Close()
	p := startTestXFFProxy(t, backend.URL)

	var inbound int
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		inbound++
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
	defer client.CloseIdleConnections()
	for i := range 3 {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, p.URL+"/api/version", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || string(body) != "ok close" {
			t.Fatalf("request %d = %q, %v; want the backend's answer to a Connection: close request", i, body, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if upstream != 3 || inbound != 1 {
		t.Errorf("3 requests opened %d upstream and %d client connections, want 3 and 1", upstream, inbound)
	}
}
