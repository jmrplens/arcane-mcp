// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientAddr_Of(t *testing.T) {
	tests := []struct {
		name    string
		proxies []string
		header  string
		remote  string
		values  []string
		want    string
	}{
		{name: "the peer, without proxies", remote: "203.0.113.7:4242", want: "203.0.113.7"},
		{name: "a header is ignored without trusted proxies", remote: "203.0.113.7:4242", values: []string{"198.51.100.1"}, want: "203.0.113.7"},
		{name: "a header from an untrusted peer is ignored", proxies: []string{"10.0.0.0/8"}, header: "X-Forwarded-For", remote: "203.0.113.7:1", values: []string{"198.51.100.1"}, want: "203.0.113.7"},
		{name: "the client a trusted proxy names", proxies: []string{"10.0.0.1"}, header: "X-Forwarded-For", remote: "10.0.0.1:1", values: []string{"198.51.100.1"}, want: "198.51.100.1"},
		{name: "read from the right, skipping trusted hops", proxies: []string{"10.0.0.0/8"}, header: "X-Forwarded-For", remote: "10.0.0.1:1", values: []string{"6.6.6.6, 198.51.100.1, 10.0.0.2"}, want: "198.51.100.1"},
		{name: "repeated lines are one list", proxies: []string{"10.0.0.0/8"}, header: "X-Forwarded-For", remote: "10.0.0.1:1", values: []string{"6.6.6.6", "198.51.100.1"}, want: "198.51.100.1"},
		{name: "every hop trusted: the leftmost", proxies: []string{"10.0.0.0/8"}, header: "X-Forwarded-For", remote: "10.0.0.1:1", values: []string{"10.0.0.3, 10.0.0.2"}, want: "10.0.0.3"},
		{name: "a hop that is not an address: the proxy", proxies: []string{"10.0.0.0/8"}, header: "X-Forwarded-For", remote: "10.0.0.1:1", values: []string{"198.51.100.1, unknown"}, want: "10.0.0.1"},
		{name: "no header from the proxy: the proxy", proxies: []string{"10.0.0.0/8"}, header: "X-Real-IP", remote: "10.0.0.1:1", want: "10.0.0.1"},
		{name: "an empty header: the proxy", proxies: []string{"10.0.0.0/8"}, header: "X-Real-IP", remote: "10.0.0.1:1", values: []string{" , "}, want: "10.0.0.1"},
		{name: "an address with a port", proxies: []string{"10.0.0.0/8"}, header: "X-Forwarded-For", remote: "10.0.0.1:1", values: []string{"198.51.100.1:8080"}, want: "198.51.100.1"},
		{name: "a bracketed IPv6 hop, charged by its /64", proxies: []string{"10.0.0.0/8"}, header: "X-Forwarded-For", remote: "10.0.0.1:1", values: []string{"[2001:db8:1:2::99]:443"}, want: "2001:db8:1:2::/64"},
		{name: "an IPv6 peer, by its /64", remote: "[2001:db8:1:2:3:4:5:6]:9", want: "2001:db8:1:2::/64"},
		{name: "an IPv4-mapped peer is IPv4", proxies: []string{"10.0.0.1"}, header: "X-Real-IP", remote: "[::ffff:10.0.0.1]:9", values: []string{"198.51.100.1"}, want: "198.51.100.1"},
		{name: "a unix socket peer", remote: "@", want: "unix"},
		{name: "a unix socket peer with no address at all", remote: "", values: []string{"198.51.100.1"}, want: "unix"},
		{name: "a header on a unix socket not trusted", proxies: []string{"10.0.0.1"}, header: "X-Forwarded-For", remote: "@", values: []string{"198.51.100.1"}, want: "unix"},
		{name: "a trusted unix socket proxy names the client", proxies: []string{"unix"}, header: "X-Forwarded-For", remote: "@", values: []string{"198.51.100.1"}, want: "198.51.100.1"},
		{name: "a trusted unix socket proxy without the header", proxies: []string{"unix"}, header: "X-Forwarded-For", remote: "@", want: "unix"},
		{name: "a trusted unix socket proxy with a bad hop", proxies: []string{"unix"}, header: "X-Forwarded-For", remote: "@", values: []string{"nope"}, want: "unix"},
		{name: "an IPv4-mapped trusted range", proxies: []string{"::ffff:10.0.0.0/104"}, header: "X-Real-IP", remote: "10.1.2.3:1", values: []string{"198.51.100.1"}, want: "198.51.100.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := newClientAddr(tt.proxies, tt.header)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			r.RemoteAddr = tt.remote
			for _, v := range tt.values {
				r.Header.Add(tt.header, v)
			}
			if got := c.of(r); got != tt.want {
				t.Fatalf("of = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewClientAddr_Errors(t *testing.T) {
	for _, tt := range []struct {
		name    string
		proxies []string
		header  string
	}{
		{"not an address", []string{"proxy.local"}, "X-Real-IP"},
		{"a mapped range wider than /96", []string{"::ffff:0:0/90"}, "X-Real-IP"},
		{"proxies without a header", []string{"10.0.0.1"}, ""},
		{"a header without proxies", []string{" "}, "X-Real-IP"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := newClientAddr(tt.proxies, tt.header); err == nil {
				t.Fatal("no error")
			}
		})
	}
}
