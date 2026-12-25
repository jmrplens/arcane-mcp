// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package environment_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/environment"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range environment.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// Deleting an environment, enrolling and revoking an enrollment token need
// confirmation on every call, each with a note saying what goes. Enroll is
// destructive whatever the token: a bound token rotates the environment's
// agent token, and the call cannot tell which kind it holds. Every other
// action runs without one: update with enabled=false only suspends the
// agent, tunnel_restart cuts a connection the agent reopens, and
// deployment_snippets replaces only the environment's outstanding
// single-use enrollment token, never a credential an enrolled agent holds.
func TestDestructive_Classification(t *testing.T) {
	destructive := map[string]string{
		environment.ActionDelete:                "the global variables and (since Arcane v3.5.0) variable providers scoped to it alone, its enrollment token and the role assignments scoped to it, and disconnects its agent for good",
		environment.ActionEnroll:                "the environment is pending again",
		environment.ActionEnrollmentTokenDelete: "can no longer enroll",
	}
	args := map[string]any{"environmentId": "e", "id": "t", "enabled": false, "hostname": "h"}
	for _, s := range environment.Specs() {
		want, isDestructive := destructive[s.ID]
		if got := s.DestructiveFor(args); got != isDestructive {
			t.Errorf("%s DestructiveFor = %v, want %v", s.ID, got, isDestructive)
		}
		note := s.ConfirmNoteFor(args)
		if isDestructive && !strings.Contains(note, want) {
			t.Errorf("%s ConfirmNoteFor = %q, want %q", s.ID, note, want)
		}
		if !isDestructive && note != "" {
			t.Errorf("%s has a confirm note but needs no confirmation: %q", s.ID, note)
		}
	}
}

// TestUsage_V321Notes: the texts follow what Arcane v3.2.1 does, not what
// v2 and v3.0 did. apiUrl is agent:// and a slug of the name (migration
// 00099, CreateEnvironment), test answers 500 with the probe's error in
// errors, deployment snippets mint a bound single-use token that embeds
// ARCANE_APP_URL (#5131), the mTLS assets hold no private key, pair and
// enroll name their real refusals, a bound enrollment sets the environment
// back to pending, and lastDisconnectReason keeps the first reason (#5130).
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		environment.ActionList:                     {"agent:// and a slug of the name", "hidden environments of Swarm node agents", "at most 100"},
		environment.ActionGet:                      {"lastDisconnectReason", "keeps the first reason given", "restarted by user"},
		environment.ActionCreate:                   {"only name and enabled", "starts pending", "the ID appended"},
		environment.ActionUpdate:                   {"refuses its agent token", "re-tested in the background"},
		environment.ActionDelete:                   {"federated credentials", "global variables and (since Arcane v3.5.0) variable providers scoped to it alone", "bound enrollment token", "role assignments", "cannot be deleted (400)"},
		environment.ActionTest:                     {"since Arcane v3.4.2, it answers with the probe's reason as the error's detail", "503 for docker ping failed", "agent reported that its Docker daemon is not responsive", "500 for the environment rejected the access token", "older releases answer 500 unexpected error occurred", "stays pending"},
		environment.ActionVersion:                  {"502", "a pending one stays pending"},
		environment.ActionDeploymentSnippets:       {"single-use enrollment token", "ARCANE_APP_URL", "ARCANE_AGENT_TRANSPORT=auto", "one still unused stops working", "No private key ever leaves the agent"},
		environment.ActionMtlsBundleDownload:       {"<name>-<id>.pem", "private key is not in it"},
		environment.ActionMtlsFileDownload:         {"ca.crt", "agent.crt", "no private key"},
		environment.ActionPair:                     {"not in pending status", "not linked to an environment", "401", "since Arcane v3.5.0, the plugins the manager distributes"},
		environment.ActionEnroll:                   {"environment goes back to pending", "invalid enrollment token", "Nothing is spent", "Agent when it is empty"},
		environment.ActionEnrollmentTokenSecretGet: {"environments:pair"},
		environment.ActionTunnelRestart:            {"restarted by user", "30 seconds", "409"},
		environment.ActionSync:                     {"finished activity", "even when nothing changed", "since Arcane v3.5.0, the plugins it distributes", "with 503 and the reason, such as agent is not connected", "older than v3.5.0 answers 500", "for the local environment \"0\""},
	} {
		u := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
	if note := spec(t, environment.ActionEnroll).ParamNotes["arcaneAgentToken"].Description; !strings.Contains(note, "any for an unbound token") {
		t.Errorf("enroll arcaneAgentToken note = %q", note)
	}
	if note := spec(t, environment.ActionList).ParamNotes["sort"].Description; !strings.Contains(note, "by id") {
		t.Errorf("list sort note = %q", note)
	}
}

// No text of the domain keeps a v2 or v3.0 contract: direct agents with a
// URL to probe, the edge:// scheme, the standby status, a private key to
// download, or an API key regenerated by update.
func TestTexts_NoStaleContract(t *testing.T) {
	stale := []string{"edge://", "standby", "agent.key", "regenerateApiKey", "useApiKey", "useCount rises", "since Arcane v3.2 the agent"}
	for _, s := range environment.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, old := range stale {
				if strings.Contains(text, old) {
					t.Errorf("%s keeps %q: %s", s.ID, old, text)
				}
			}
		}
	}
}

// The example enrollment token has the v3.2.1 shape with an embedded
// manager URL: arc_etkn_, the URL in unpadded base64url, a dot, and 32
// random bytes in hex (types.NewEnrollmentToken, enrollment secretLength).
func TestExample_EnrollmentTokenShape(t *testing.T) {
	token, _ := spec(t, environment.ActionEnroll).Example["arcaneEnrollmentToken"].(string)
	rest, ok := strings.CutPrefix(token, "arc_etkn_")
	if !ok {
		t.Fatalf("example token %q lacks the arc_etkn_ prefix", token)
	}
	url, secret, ok := strings.Cut(rest, ".")
	if !ok || url == "" || strings.ContainsAny(url, "=+/") {
		t.Fatalf("example token %q has no unpadded base64url manager URL", token)
	}
	if len(secret) != 64 || strings.Trim(secret, "0123456789abcdef") != "" {
		t.Fatalf("example token secret %q is not 32 bytes in hex", secret)
	}
}

// Served text (D47): printable ASCII and no semicolon in every text the
// overlay writes.
func TestTexts_D47(t *testing.T) {
	for _, s := range environment.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps, s.Rendering.Empty}, s.NextSteps...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s has %q outside D47 text: %s", s.ID, r, text)
					break
				}
			}
		}
	}
}
