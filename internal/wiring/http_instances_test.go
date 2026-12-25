// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// instanceBackend builds servers whose whoami answers "instance/key".
type instanceBackend struct {
	mu     sync.Mutex
	builds []string
}

func (b *instanceBackend) build(instance, key string) (*mcp.Server, error) {
	b.mu.Lock()
	b.builds = append(b.builds, instance+"/"+key)
	b.mu.Unlock()
	s := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "whoami"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: instance + "/" + key}}}, nil, nil
	})
	return s, nil
}

// twoInstances is home (with an operator key) and lab (without).
func twoInstances() []HTTPInstance {
	return []HTTPInstance{
		{Name: "home", URL: "http://nas:3552", DefaultKey: "home-op"},
		{Name: "lab", URL: "https://lab.example.com/"},
	}
}

func newInstanceHandler(t *testing.T, stateless bool) (*instanceBackend, *HTTPHandler, string) {
	t.Helper()
	ib := &instanceBackend{}
	h, url := newTestHandler(t, newTestBackend(), HTTPOptions{Instances: twoInstances(), NewInstanceServer: ib.build, Stateless: stateless})
	return ib, h, url
}

func with(header map[string]string, kv ...string) map[string]string {
	out := map[string]string{}
	maps.Copy(out, header)
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

func TestHTTPHandler_Instances_PickedByNameOrURL(t *testing.T) {
	_, _, url := newInstanceHandler(t, false)
	for _, tc := range []struct {
		name   string
		header map[string]string
		want   string
	}{
		{"home by name, its operator key", map[string]string{InstanceHeader: "home"}, "home/home-op"},
		{"home by URL", map[string]string{InstanceHeader: "http://nas:3552/"}, "home/home-op"},
		{"lab by URL without its slash, a client key", map[string]string{InstanceHeader: " https://lab.example.com ", CallerHeader: "alice"}, "lab/alice"},
		{"the same key on home", map[string]string{InstanceHeader: "home", CallerHeader: "alice"}, "home/alice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sid := open(t, url, tc.header)
			if text, a := whoami(t, url, sid, tc.header); text != tc.want {
				t.Fatalf("whoami = %q (%d %q)", text, a.status, a.body)
			}
		})
	}
}

func TestHTTPHandler_Instances_Refusals(t *testing.T) {
	ib, _, url := newInstanceHandler(t, false)
	for _, tc := range []struct {
		name   string
		header map[string]string
		status int
	}{
		{"missing", map[string]string{CallerHeader: "alice"}, http.StatusBadRequest},
		{"unlisted name", map[string]string{InstanceHeader: "work"}, http.StatusForbidden},
		{"unlisted URL", map[string]string{InstanceHeader: "http://169.254.169.254/"}, http.StatusForbidden},
		{"a name in another case", map[string]string{InstanceHeader: "HOME"}, http.StatusForbidden},
		{"no key on lab", map[string]string{InstanceHeader: "lab"}, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := send(t, http.MethodPost, url, initBody(4), tc.header)
			if a.status != tc.status || a.errorCode(t) != -100*tc.status || strings.Contains(a.body, "169.254") {
				t.Fatalf("%d %q", a.status, a.body)
			}
		})
	}
	// Two headers, each naming a served instance: refused, without
	// reading the body (null id).
	if a := twoInstanceHeaders(t, url, nil); a.status != http.StatusBadRequest || a.errorCode(t) != -40000 ||
		!strings.Contains(a.body, "send one "+InstanceHeader) || a.rpc(t)["id"] != nil {
		t.Fatalf("two headers: %d %q", a.status, a.body)
	}
	ib.mu.Lock()
	defer ib.mu.Unlock()
	if len(ib.builds) != 0 {
		t.Fatalf("refused requests built servers: %q", ib.builds)
	}
}

// TestHTTPHandler_Instances_SessionBoundToItsInstance: a session opened on
// home refuses the same key on lab, naming the header.
func TestHTTPHandler_Instances_SessionBoundToItsInstance(t *testing.T) {
	_, _, url := newInstanceHandler(t, false)
	home := map[string]string{InstanceHeader: "home", CallerHeader: "alice"}
	sid := open(t, url, home)
	_, a := whoami(t, url, sid, with(home, InstanceHeader, "lab"))
	if a.status != http.StatusForbidden || !strings.Contains(a.body, "bound to the "+InstanceHeader) {
		t.Fatalf("the session on another instance: %d %q", a.status, a.body)
	}
}

func TestHTTPHandler_Instances_Stateless(t *testing.T) {
	ib, h, url := newInstanceHandler(t, true)
	for i, inst := range []string{"home", "lab", "home"} {
		if text := resultText(t, statelessCall(t, url, i, "whoami", map[string]string{InstanceHeader: inst, CallerHeader: "alice"})); text != inst+"/alice" {
			t.Fatalf("call %d: %q", i, text)
		}
	}
	if a := statelessCall(t, url, 9, "whoami", map[string]string{CallerHeader: "alice"}); a.status != http.StatusBadRequest {
		t.Fatalf("no instance: %d", a.status)
	}
	if h.pool.size() != 2 {
		t.Fatalf("pool size %d, want one server per (instance, key)", h.pool.size())
	}
	ib.mu.Lock()
	defer ib.mu.Unlock()
	if strings.Join(ib.builds, ",") != "home/alice,lab/alice" {
		t.Fatalf("builds %q", ib.builds)
	}
}

// TestHTTPHandler_Instances_RateLimitPerInstance: one instance's traffic
// does not spend another's tokens.
func TestHTTPHandler_Instances_RateLimitPerInstance(t *testing.T) {
	ib := &instanceBackend{}
	_, url := newTestHandler(t, newTestBackend(), HTTPOptions{Instances: twoInstances(), NewInstanceServer: ib.build, Stateless: true, RateLimitRPS: slowRate, RateLimitBurst: 1})
	alice := func(inst string) map[string]string {
		return map[string]string{InstanceHeader: inst, CallerHeader: "alice"}
	}
	statelessCall(t, url, 1, "whoami", alice("home"))
	if a := statelessCall(t, url, 2, "whoami", alice("home")); a.status != http.StatusTooManyRequests {
		t.Fatalf("home past its burst: %d", a.status)
	}
	if text := resultText(t, statelessCall(t, url, 3, "whoami", alice("lab"))); text != "lab/alice" {
		t.Fatalf("lab: %q", text)
	}
}

func TestHTTPHandler_OneNamedInstance_HeaderOptionalButChecked(t *testing.T) {
	ib := &instanceBackend{}
	_, url := newTestHandler(t, newTestBackend(), HTTPOptions{Instances: []HTTPInstance{{Name: "home", URL: "http://nas:3552", DefaultKey: "op"}}, NewInstanceServer: ib.build, Stateless: true})
	if text := resultText(t, statelessCall(t, url, 1, "whoami", nil)); text != "home/op" {
		t.Fatalf("without the header: %q", text)
	}
	if a := statelessCall(t, url, 2, "whoami", map[string]string{InstanceHeader: "lab"}); a.status != http.StatusForbidden {
		t.Fatalf("another instance: %d", a.status)
	}
}

func TestPoolKey_RoundTrip(t *testing.T) {
	for _, tc := range [][2]string{{"", "k"}, {"home", "k"}, {"home", ""}} {
		if i, k := splitPoolKey(poolKey(tc[0], tc[1])); i != tc[0] || k != tc[1] {
			t.Errorf("%q -> %q %q", tc, i, k)
		}
	}
	if keyID(poolKey("", "k")) != keyID("k") {
		t.Error("an unnamed instance changed the key's ID")
	}
}

// TestAuthGate_APIKeyMode_PerInstance: the key is checked against the
// instance the request picked, accepted for that instance alone, and
// forgotten per instance; an instance refusal is not counted.
func TestAuthGate_APIKeyMode_PerInstance(t *testing.T) {
	v := newFakeVerifier("home/arc_alice", "lab/arc_alice")
	h := NewHTTPHandler(HTTPOptions{Instances: twoInstances(), NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	g, _ := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, Instance: h.ResolveInstance, CacheTTL: time.Minute, MaxFailures: 2, FailureWindow: time.Minute})
	on := func(inst string) map[string]string {
		return map[string]string{"Authorization": "Bearer arc_alice", InstanceHeader: inst}
	}
	for range 2 {
		for _, inst := range []string{"home", "lab"} {
			if w := call(t, g, gateAddr, on(inst)); w.Code != http.StatusOK {
				t.Fatalf("%s: %d", inst, w.Code)
			}
		}
	}
	if v.callsOf("home/arc_alice") != 1 || v.callsOf("lab/arc_alice") != 1 {
		t.Fatalf("checks: home %d, lab %d", v.callsOf("home/arc_alice"), v.callsOf("lab/arc_alice"))
	}
	checkRefusal(t, call(t, g, gateAddr, map[string]string{"Authorization": "Bearer arc_alice"}), http.StatusBadRequest, "", "")
	if g.budget.size() != 0 {
		t.Fatal("a missing instance was counted")
	}
	// An unlisted one is (see TestAuthGate_APIKeyMode_InstanceRefusals).
	checkRefusal(t, call(t, g, gateAddr, on("work")), http.StatusForbidden, "", "")
	g.Forget("lab", "arc_alice")
	call(t, g, gateAddr, on("home"))
	call(t, g, gateAddr, on("lab"))
	if v.callsOf("home/arc_alice") != 1 || v.callsOf("lab/arc_alice") != 2 {
		t.Fatalf("after forgetting lab: home %d, lab %d", v.callsOf("home/arc_alice"), v.callsOf("lab/arc_alice"))
	}
}

// twoInstanceHeaders sends an initialize with X-Arcane-URL twice (home,
// then lab), plus header.
func twoInstanceHeaders(t *testing.T, url string, header map[string]string) answer {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(initBody(5)))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range header {
		r.Header.Set(k, v)
	}
	r.Header.Add(InstanceHeader, "home")
	r.Header.Add(InstanceHeader, "lab")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return answer{status: resp.StatusCode, header: resp.Header, body: string(body)}
}

// TestAuthGate_APIKeyMode_InstanceRefusals: two headers are refused (not
// counted); an unlisted instance counts as a failed authentication, and
// once the address is blocked a listed and an unlisted name get the same
// 429.
func TestAuthGate_APIKeyMode_InstanceRefusals(t *testing.T) {
	v := newFakeVerifier("home/arc_alice")
	h := NewHTTPHandler(HTTPOptions{Instances: twoInstances(), NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	g, _ := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, Instance: h.ResolveInstance, CacheTTL: time.Minute, MaxFailures: 2, FailureWindow: time.Minute})
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	if a := twoInstanceHeaders(t, srv.URL, map[string]string{"Authorization": "Bearer arc_alice"}); a.status != http.StatusBadRequest || !strings.Contains(a.body, "send one") {
		t.Fatalf("two headers: %d %q", a.status, a.body)
	}
	if g.budget.size() != 0 {
		t.Fatal("two headers were counted")
	}
	bearerOn := func(inst string) map[string]string {
		return map[string]string{"Authorization": "Bearer arc_guess", InstanceHeader: inst}
	}
	for _, inst := range []string{"work", "office"} {
		checkRefusal(t, call(t, g, gateAddr, bearerOn(inst)), http.StatusForbidden, "", "")
	}
	for _, inst := range []string{"home", "garage"} {
		checkRefusal(t, call(t, g, gateAddr, bearerOn(inst)), http.StatusTooManyRequests, "", "")
	}
	if v.callsOf("home/arc_guess") != 0 {
		t.Fatal("a blocked address reached Arcane")
	}
}
