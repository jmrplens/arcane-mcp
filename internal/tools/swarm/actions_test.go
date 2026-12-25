// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarm_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/swarm"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const managerEnv = "659512cf-4af1-4077-b064-1e8eb7923369"

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range swarm.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// TestAddressPoolExample: the pools of swarm.init's example are CIDRs
// without host bits, apart from each other and from the nodes' addresses,
// and at the subnetSize Docker uses when none is sent (24) they have room for
// an overlay network besides the ingress network, which takes a subnet too.
func TestAddressPoolExample(t *testing.T) {
	const defaultSubnetSize = 24
	pools, ok := spec(t, swarm.ActionInit).ParamNotes["defaultAddrPool"].Example.([]any)
	if !ok {
		t.Fatal("defaultAddrPool has no list as its example")
	}
	manager, ok := spec(t, swarm.ActionJoin).Example["remoteAddrs"].([]any)
	if !ok || len(manager) != 1 {
		t.Fatalf("remoteAddrs example = %v, want one address", manager)
	}
	taken := []netip.Prefix{netip.PrefixFrom(netip.MustParseAddrPort(fmt.Sprint(manager[0])).Addr(), defaultSubnetSize).Masked()}
	subnets := 0
	for _, p := range pools {
		pool := netip.MustParsePrefix(fmt.Sprint(p))
		if pool != pool.Masked() || pool.Bits() > defaultSubnetSize {
			t.Fatalf("pool %s has host bits, or no room for one /%d", pool, defaultSubnetSize)
		}
		for _, other := range taken {
			if pool.Overlaps(other) {
				t.Errorf("pool %s overlaps %s", pool, other)
			}
		}
		taken = append(taken, pool)
		subnets += 1 << (defaultSubnetSize - pool.Bits())
	}
	if subnets < 2 {
		t.Errorf("the pools %v hold %d subnets of /%d, want the ingress network's and one more", pools, subnets, defaultSubnetSize)
	}
}

// leave, spec_update and join_tokens_rotate replace or delete state on
// every call, join_environments binds with rebind (Arcane v3.2.1
// environment/service.go:1484-1489, the move swarm_node.agent_binding_set
// confirms), unlock keeps the catalog's classification with a note on
// what unlocking gives up (moby daemon/cluster/swarm.go:307-357), and init does
// only with forceNewCluster true (swarm/service.go:261-302: Docker
// rebuilds the cluster with this engine as its only manager). The reads
// and the token join never ask.
func TestDestructiveClassification(t *testing.T) {
	always := map[string]struct {
		args map[string]any
		note string
	}{
		swarm.ActionJoinEnvironments: {map[string]any{"environmentId": managerEnv, "remoteAddrs": []any{}, "targets": []any{}}, "Each target is bound to its node with rebind: a target bound to another node is moved, and another visible environment of this manager bound to the same node (such as a second environment on the same engine) loses its binding."},
		swarm.ActionLeave:            {map[string]any{"environmentId": managerEnv}, "Docker force-removes the containers of this node's swarm tasks and forgets the swarm on this engine. Forcing out the last manager loses the whole swarm: its services, secrets and configs."},
		swarm.ActionSpecUpdate:       {map[string]any{"environmentId": managerEnv, "spec": map[string]any{}}, "The whole swarm spec is replaced by the one sent: a field left out is reset (Labels emptied, durations zeroed), and autolock is turned off unless EncryptionConfig.AutoLockManagers is true. A rotate flag also replaces that join token or the unlock key."},
		swarm.ActionJoinTokensRotate: {map[string]any{"environmentId": managerEnv}, "The replaced join tokens stop admitting nodes at once, so a join still holding them fails. Nodes already in the swarm are not affected."},
		swarm.ActionUnlock:           {map[string]any{"environmentId": managerEnv, "key": "SWMKEY-1-k"}, "With the right key the manager decrypts its swarm state, the cluster's secrets included, and rejoins the swarm as a manager, so the protection autolock gave it is gone until its next restart. If it restores the managers' quorum, orchestration resumes and Docker may start, stop or move tasks to bring services back to their desired state. Nothing is deleted, and a wrong key leaves the node locked."},
	}
	for id, tc := range always {
		s := spec(t, id)
		if !s.Mutating || !s.Destructive || !s.DestructiveFor(tc.args) {
			t.Errorf("%s Mutating=%v Destructive=%v DestructiveFor=%v, want all true", id, s.Mutating, s.Destructive, s.DestructiveFor(tc.args))
		}
		if got := s.ConfirmNoteFor(tc.args); got != tc.note {
			t.Errorf("%s ConfirmNoteFor = %q, want %q", id, got, tc.note)
		}
	}

	initSpec := spec(t, swarm.ActionInit)
	if !initSpec.Mutating || !initSpec.Destructive {
		t.Fatalf("swarm.init Mutating=%v Destructive=%v, want both true", initSpec.Mutating, initSpec.Destructive)
	}
	for _, tc := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"spec": map[string]any{}}, false},
		{map[string]any{"spec": map[string]any{}, "forceNewCluster": false}, false},
		{map[string]any{"spec": map[string]any{}, "forceNewCluster": true}, true},
	} {
		if got := initSpec.DestructiveFor(tc.args); got != tc.want {
			t.Errorf("swarm.init DestructiveFor(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
	force := map[string]any{"spec": map[string]any{}, "forceNewCluster": true}
	if got := initSpec.ConfirmNoteFor(force); !strings.Contains(got, "every other manager is dropped from the cluster and has to join again") {
		t.Errorf("swarm.init ConfirmNoteFor = %q", got)
	}

	if s := spec(t, swarm.ActionJoin); !s.Mutating || s.Destructive {
		t.Errorf("swarm.join Mutating=%v Destructive=%v, want a plain write", s.Mutating, s.Destructive)
	}
	for _, id := range []string{swarm.ActionStatus, swarm.ActionInfo, swarm.ActionJoinCandidates, swarm.ActionJoinTokens, swarm.ActionNodeIdentity, swarm.ActionUnlockKey} {
		s := spec(t, id)
		if s.Mutating || s.Destructive || s.DestructiveFor(map[string]any{"environmentId": managerEnv}) {
			t.Errorf("%s Mutating=%v Destructive=%v, want a read", id, s.Mutating, s.Destructive)
		}
	}
}

// The sentences that hold what Arcane v3.4.1 does (swarm/handler.go,
// swarm/service.go, children/nodes, and Docker's daemon/cluster/swarm.go).
func TestUsage_V341Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		swarm.ActionStatus: {
			// GetStatus reads docker info (#5372), the stored flag answers
			// only when that fails.
			"since Arcane v3.4.0 read from the engine on every call, so it also sees a swarm joined or left with the docker CLI",
			"on a manager clusterId, the swarm's ID (the id of swarm.info), and managerNodeId (since Arcane v3.4.0)",
			"is a manager locked after a restart",
			"it answers the last state it stored, with enabled alone",
		},
		swarm.ActionInfo: {
			"409 Swarm mode is not enabled outside a swarm (a locked manager included), 403 Swarm manager access required on a worker",
			"nor is the version index",
		},
		swarm.ActionInit: {
			"forceNewCluster (the recovery of a swarm that lost its manager quorum) needs confirmation",
			"swarmOperationTimeout setting (30 seconds by default)",
			// mapSwarmServiceError over nodes.RemoteAction (#5358), which
			// keeps the agent's detail since v3.4.2 (#5576).
			"a refusal keeps the agent's status code and, since Arcane v3.4.2, its reason, and an agent that is not connected answers 503",
			"409 is an engine already in a swarm (this node is already part of a swarm)",
			"with the reason (swarm spec is required for a null spec)",
		},
		swarm.ActionJoin: {
			"swarmOperationTimeout setting (30 seconds by default)",
			// nodes.VerifyJoin after a remote join.
			"up to six times, a second apart, each waiting up to 5 seconds for a slow agent",
			"'joined swarm but could not verify the node role' although the engine joined, so check swarm.status before trying again",
		},
		swarm.ActionLeave: {
			"Docker force-removes the containers of the swarm tasks that ran on it", "which Arcane answers since Arcane v3.4.2 with 503 and Docker's reason (it names --force)", "swarmOperationTimeout",
			"It answers 409 Swarm mode is not enabled when it is not in a swarm",
			"a refusal keeps the agent's status code and, since Arcane v3.4.2, its reason",
		},
		swarm.ActionJoinCandidates: {
			// GetJoinCandidates types every candidate "agent".
			"environmentType (always agent: every remote environment of Arcane v3 is an agent)",
			"Needs swarm:join on the manager (403 otherwise)",
		},
		swarm.ActionJoinTokens:       {"Arcane checks the swarm:unlock permission for this read", "403 Swarm manager access required on a worker"},
		swarm.ActionJoinTokensRotate: {"with neither rotateWorkerToken nor rotateManagerToken set, both are rotated", "Needs swarm:unlock, like swarm.join_tokens", "The swarm spec is sent back unchanged"},
		swarm.ActionSpecUpdate:       {"autolock turns off when EncryptionConfig.AutoLockManagers is left out", "Needs swarm:update"},
		swarm.ActionUnlockKey:        {"Needs swarm:unlock", "It is empty when autolock is off"},
		swarm.ActionUnlock:           {"A wrong key fails with 400 (swarm could not be unlocked: invalid key provided)", "an unlocked manager answers 409 'swarm is not locked' (a worker, which is never locked, 503 'This node is not a swarm manager' since Arcane v3.4.2)"},
		swarm.ActionJoinEnvironments: {
			"Needs swarm:join on this manager and on every target (403 otherwise)",
			"fails the whole call with 400 before anything joins",
			"taking that binding from another visible environment of this manager) and reported already_member",
			"Every call needs confirm=true, since a binding can move from another environment",
		},
	} {
		s := spec(t, id)
		for _, want := range wants {
			if !strings.Contains(s.Usage, want) {
				t.Errorf("%s usage lacks %q", id, want)
			}
		}
	}
	if got := spec(t, swarm.ActionSpecUpdate).ParamNotes["spec"].Description; !strings.Contains(got, "Name may be left out or default, Docker refuses any other with 400") {
		t.Errorf("spec_update spec note = %q", got)
	}
}

// The claims of earlier releases the v3.4.1 notes replaced are gone, and no
// note offers the comma-separated environment list this server refuses.
func TestUsage_NoStaleClaims(t *testing.T) {
	for _, stale := range []string{
		"returns only enabled", "stored flag", "so it can lag", "Arcane's swarm flag", "(swarm spec is required)", "direct or edge", "A wrong key is refused by Docker", "several environments separated by commas", "from any other environment", "an unlocked node answers",
		// Arcane v3.4.1's fixed texts in place of the reason (#5576).
		"but not its reason", "Failed to initialize swarm", "Failed to leave swarm", "Failed to unlock swarm", "without Docker's reason",
	} {
		for _, s := range swarm.Specs() {
			if strings.Contains(s.Usage, stale) {
				t.Errorf("%s usage still says %q", s.ID, stale)
			}
			for name, p := range s.ParamNotes {
				if strings.Contains(p.Description, stale) {
					t.Errorf("%s %s still says %q", s.ID, name, stale)
				}
			}
		}
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_PrintableASCII(t *testing.T) {
	for _, s := range swarm.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		texts = append(texts, s.Aliases...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s served text has %q: %q", s.ID, r, text)
					break
				}
			}
		}
	}
}

// swarm.join_tokens_rotate sends Arcane's constant action=rotate with the
// flags as given, and swarm.init sends forceNewCluster in the body, on the
// route of the environment named.
func TestRequests(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, path, query string
		args            map[string]any
		wantBody        map[string]any
	}{
		{swarm.ActionJoinTokensRotate, "/api/agents/" + managerEnv + "/swarm/join/tokens", "action=rotate", map[string]any{"environmentId": managerEnv, "rotateWorkerToken": true}, map[string]any{"rotateWorkerToken": true}},
		{swarm.ActionInit, "/api/agents/0/swarm/init", "", map[string]any{"spec": map[string]any{}, "forceNewCluster": true}, map[string]any{"spec": map[string]any{}, "forceNewCluster": true}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			s, ok := cat.Lookup(tc.id)
			if !ok {
				t.Fatalf("%s missing", tc.id)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				checkRequest(t, r, tc.path, tc.query, tc.wantBody)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true,"data":{"message":"ok"}}`))
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			if _, runErr := s.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, tc.args); runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
		})
	}
}

// checkRequest holds one POST: its path, its raw query and the body fields
// wantBody names.
func checkRequest(t *testing.T, r *http.Request, path, query string, wantBody map[string]any) {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Path != path || r.URL.RawQuery != query {
		t.Errorf("request = %s %s", r.Method, r.URL)
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Errorf("body %q: %v", raw, err)
	}
	for k, v := range wantBody {
		if got, want := mustJSON(t, body[k]), mustJSON(t, v); got != want {
			t.Errorf("body %s = %s, want %s", k, got, want)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
