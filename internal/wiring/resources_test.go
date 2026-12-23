// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// listResources returns every resource URI and template a client sees.
func listResources(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	var out []string
	for r, err := range cs.Resources(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r.URI)
	}
	for r, err := range cs.ResourceTemplates(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r.URITemplate)
	}
	return out
}

// servedResources is what every server publishes: the manifest, every data
// resource and every guide.
func servedResources() []string {
	want := []string{"arcane://tools", "arcane://tools/{id}"}
	for _, r := range resources.Data {
		want = append(want, r.URI)
	}
	for _, g := range resources.Guides {
		want = append(want, g.URI())
	}
	return want
}

// TestNewServer_Resources_SameOnEverySurface checks that every surface
// serves the manifest, every data resource and every guide, and nothing
// else.
func TestNewServer_Resources_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	want := servedResources()
	slices.Sort(want)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), toolutil.Policy{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			got := listResources(t, c.Session)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("resources on %s = %v, want %v", surface, got, want)
			}
			res, err := c.Session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "arcane://environment/0/containers"})
			if err != nil || !strings.Contains(res.Contents[0].Text, `"web"`) {
				t.Fatalf("containers resource = %+v, %v", res, err)
			}
		})
	}
}

func TestInstructions_MentionResources(t *testing.T) {
	got := wiring.Instructions(wiring.Options{Catalog: actioncatalog.Options{ReadOnly: true}}, "")
	for _, want := range []string{"arcane://environments", "arcane://environment/{environmentId}", "arcane://guides/"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions lack %q: %s", want, got)
		}
	}
}

// keyRecorder is an Arcane that answers environment.list and records the
// X-API-Key of every request.
type keyRecorder struct {
	mu   sync.Mutex
	keys []string
}

func (k *keyRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	k.keys = append(k.keys, r.Header.Get("X-API-Key"))
	k.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"success":true,"data":[{"id":"0","name":"for-` + r.Header.Get("X-API-Key") + `"}]}`))
}

func (k *keyRecorder) last() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.keys) == 0 {
		return ""
	}
	return k.keys[len(k.keys)-1]
}

type addHeader struct {
	key  string
	next http.RoundTripper
}

func (a addHeader) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if a.key != "" {
		r.Header.Set(wiring.APIKeyHeader, a.key)
	}
	return a.next.RoundTrip(r)
}

// readOverHTTP opens a Streamable HTTP session on endpoint with key in
// X-Arcane-API-Key (none when empty) and reads uri.
func readOverHTTP(t *testing.T, endpoint, key, uri string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	transport := &mcp.StreamableClientTransport{
		Endpoint: endpoint, MaxRetries: -1,
		HTTPClient: &http.Client{Transport: addHeader{key: key, next: http.DefaultTransport}},
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("key %q: %v", key, err)
	}
	return res.Contents[0].Text
}

// TestHTTPHandler_Resources_ReadWithTheCallersKey reads a data resource over
// Streamable HTTP with two client keys and none: Arcane must see the key
// of the client that read it (each key has its own server), or the
// operator's when the client brings none, in stateful and stateless mode.
func TestHTTPHandler_Resources_ReadWithTheCallersKey(t *testing.T) {
	cat := catalog(t)
	rec := &keyRecorder{}
	arc := httptest.NewServer(rec)
	t.Cleanup(arc.Close)
	newServer := func(key string) (*mcp.Server, error) {
		c, err := arcane.New(arcane.Options{BaseURL: arc.URL, APIKey: key})
		if err != nil {
			return nil, err
		}
		return wiring.NewServer(cat, &toolutil.Deps{Client: c, EnvironmentID: "0"}, wiring.Options{Surface: config.SurfaceDynamic})
	}
	for _, stateless := range []bool{false, true} {
		t.Run(map[bool]string{false: "stateful", true: "stateless"}[stateless], func(t *testing.T) {
			h := wiring.NewHTTPHandler(wiring.HTTPOptions{DefaultKey: "operator", Stateless: stateless, NewServer: newServer})
			endpoint := httptest.NewServer(h)
			t.Cleanup(func() { h.Close(); endpoint.Close() })
			for _, tc := range []struct{ header, want string }{{"alice", "alice"}, {"bob", "bob"}, {"", "operator"}} {
				text := readOverHTTP(t, endpoint.URL, tc.header, "arcane://environments")
				var got map[string]any
				if err := json.Unmarshal([]byte(text), &got); err != nil {
					t.Fatal(err)
				}
				if rec.last() != tc.want || !strings.Contains(text, "for-"+tc.want) {
					t.Errorf("client key %q: Arcane saw %q, value %v", tc.header, rec.last(), got)
				}
			}
		})
	}
}
