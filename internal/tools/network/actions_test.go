// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package network_test

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/network"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the network action id from the domain's own declarations.
func spec(t *testing.T, id string) toolutil.ActionSpec {
	t.Helper()
	for _, s := range network.Specs() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("%s missing", id)
	return toolutil.ActionSpec{}
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/network/handler.go and service.go at v3.2.1): name
// optional in the schema but refused blank, the label filter, paused
// containers in the topology and in get, the statuses of Docker's
// refusals, networkOperationTimeout. Each note stays D47 text.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{network.ActionList, []string{"label keeps networks carrying a label key, or key=value", "grant covers only some networks"}, nil},
		{network.ActionCreate, []string{"400 network name is required", "options is optional", "such as none, Arcane answers 403 with Docker's message", "enableIPv4", "ingress", "activityId", "networkOperationTimeout setting (seconds, default 30, see `settings.environment_update`)"}, []string{"both required"}},
		{network.ActionDelete, []string{"running or paused containers", "fail to start", "For both refusals Arcane answers 403 with Docker's message, which is not about this credential's permissions", "unique ID prefix"}, nil},
		{network.ActionGet, []string{"running or paused", "endpointId", "prefix length"}, nil},
		{network.ActionPrune, []string{"running or paused", "only stopped containers use", "takes no filter"}, nil},
		{network.ActionContainerAttachment, []string{"needs confirm=true", "static address and aliases", "For a container already connected Arcane answers 403 with Docker's message", "one not connected on disconnect it answers 500 with Docker's message"}, nil},
		{network.ActionTopology, []string{"built from Docker on every call", "running or paused", "prefix length"}, []string{"Only running containers"}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
		if r := d47(s.Usage); r >= 0 {
			t.Errorf("%s usage has %q, outside D47 text", c.id, r)
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct{ id, param, want string }{
		{network.ActionList, "label", "key=value"},
		{network.ActionCreate, "name", "network name is required"},
		{network.ActionCreate, "options.checkDuplicate", "Arcane v3.2.1"},
		{network.ActionCreate, "options.enableIPv4", "IPv4 or IPv6 must be enabled"},
		{network.ActionCreate, "options.ingress", "only one ingress network"},
		{network.ActionContainerAttachment, "action", "needs confirm=true"},
		{network.ActionContainerAttachment, "containerId", "404 when there is none"},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		if !strings.Contains(note, c.want) {
			t.Errorf("%s %s note lacks %q: %s", c.id, c.param, c.want, note)
		}
	}
}

// TestDestructive_NetworkActions: what deletes state asks for confirm:
// delete, prune and a disconnect, never a connect or a read.
func TestDestructive_NetworkActions(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{network.ActionDelete, map[string]any{"networkId": "n"}, true},
		{network.ActionPrune, map[string]any{}, true},
		{network.ActionContainerAttachment, map[string]any{"networkId": "n", "containerId": "c", "action": "disconnect"}, true},
		{network.ActionContainerAttachment, map[string]any{"networkId": "n", "containerId": "c", "action": "Disconnect"}, true},
		{network.ActionContainerAttachment, map[string]any{"networkId": "n", "containerId": "c", "action": "connect"}, false},
		{network.ActionCreate, map[string]any{"name": "n"}, false},
		{network.ActionList, map[string]any{}, false},
		{network.ActionGet, map[string]any{"networkId": "n"}, false},
		{network.ActionCounts, map[string]any{}, false},
		{network.ActionTopology, map[string]any{}, false},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if got := s.Destructive && s.DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if s := spec(t, network.ActionContainerAttachment); !s.ConditionallyDestructive() {
		t.Error("container_attachment should be destructive only for some calls")
	}
}

// TestConfirmNotes: the destructive calls carry the note the user reads
// before approving, a connect none, and every note is D47 text.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want string
	}{
		{network.ActionDelete, map[string]any{"networkId": "n"}, "fail to start"},
		{network.ActionPrune, map[string]any{}, "only stopped containers use"},
		{network.ActionContainerAttachment, map[string]any{"networkId": "n", "containerId": "c", "action": "disconnect"}, "address and aliases"},
		{network.ActionContainerAttachment, map[string]any{"networkId": "n", "containerId": "c", "action": "connect"}, ""},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		note := s.ConfirmNoteFor(c.args)
		if c.want == "" {
			if note != "" {
				t.Errorf("%s %v note = %q, want none", c.id, c.args, note)
			}
			continue
		}
		if !strings.Contains(note, c.want) {
			t.Errorf("%s %v note = %q, want %q", c.id, c.args, note, c.want)
		}
		if r := d47(note); r >= 0 {
			t.Errorf("%s note has %q, outside D47 text", c.id, r)
		}
	}
}

// TestAddressExamples: the addresses of the examples fit together. The
// gateway, the reserved address and the static address of a connect lie in
// the example's subnet and outside the range Docker assigns from, so a
// network made from the example takes the connect of the next one.
func TestAddressExamples(t *testing.T) {
	notes := spec(t, network.ActionCreate).ParamNotes
	pool := func(field string) string { return fmt.Sprint(notes["options.ipam.config[]."+field].Example) }
	subnet := netip.MustParsePrefix(pool("subnet"))
	ipRange := netip.MustParsePrefix(pool("ipRange"))
	if !subnet.Contains(ipRange.Addr()) || ipRange.Bits() <= subnet.Bits() || ipRange != ipRange.Masked() || subnet != subnet.Masked() {
		t.Errorf("range %s is no part of subnet %s", ipRange, subnet)
	}
	reserved, ok := notes["options.ipam.config[].auxAddress"].Example.(map[string]any)
	if !ok || len(reserved) != 1 {
		t.Fatalf("auxAddress example = %v, want one address by its host name", reserved)
	}
	static := fmt.Sprint(spec(t, network.ActionContainerAttachment).Example["ipv4Address"])
	seen := map[netip.Addr]bool{}
	for _, a := range []string{pool("gateway"), fmt.Sprint(reserved["router"]), static} {
		addr := netip.MustParseAddr(a)
		if !subnet.Contains(addr) || ipRange.Contains(addr) || seen[addr] {
			t.Errorf("address %s: want one of its own in %s outside %s", addr, subnet, ipRange)
		}
		seen[addr] = true
	}
}
