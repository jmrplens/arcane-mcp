// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// credentialDeps is a server of its own that acts with the credential of
// opts. Nothing listens at its URL.
func credentialDeps(t *testing.T, opts arcane.Options) *toolutil.Deps {
	t.Helper()
	if opts.BaseURL == "" {
		opts.BaseURL = "http://arcane.invalid"
	}
	c, err := arcane.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c}
}

// stateArgs are the arguments of the calls below.
func stateArgs() map[string]any {
	return map[string]any{"volumeName": "data", "adminPassword": "hunter2"}
}

// callForState runs the destructive action, which counts in runs, on deps.
func callForState(t *testing.T, runs *atomic.Int32, deps *toolutil.Deps, req *mcp.CallToolRequest) *mcp.CallToolResult {
	t.Helper()
	return toolutil.Dispatch(t.Context(), deps, toolutil.Policy{}, toolutil.Call{Spec: destructiveSpec(runs), Args: stateArgs(), Request: req})
}

func acceptState(state string) *mcp.CallToolRequest {
	return mrtrRequest(mcp.InputResponseMap{"arcane_confirm": &mcp.ElicitResult{Action: "accept"}}, state)
}

// TestDispatch_Elicitation_StateIsKeyed: the request state of a question is
// no digest that someone who sees only the result could compute from a guess
// of the hidden arguments, with or without a client. Over stateless HTTP the
// retry may reach another replica, or the same one after a restart: one that
// acts with the same generated API key accepts the answer, one with another
// does not.
func TestDispatch_Elicitation_StateIsKeyed(t *testing.T) {
	var runs atomic.Int32
	keyA := arcane.Options{APIKey: "arc_" + strings.Repeat("0a", 32)}
	keyB := arcane.Options{APIKey: "arc_" + strings.Repeat("0b", 32)}
	data, err := json.Marshal(stateArgs())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(append([]byte(destructiveSpec(&runs).ID+"\x00"), data...))
	guess := hex.EncodeToString(sum[:16])
	states := map[string]string{}
	for name, deps := range map[string]*toolutil.Deps{"client": credentialDeps(t, keyA), "no client": {}, "no deps": nil} {
		state := callForState(t, &runs, deps, mrtrRequest(nil, "")).RequestState
		digest, ok := strings.CutPrefix(state, "arcane-confirm/v2:")
		if !ok || len(digest) != 32 || digest == guess {
			t.Errorf("%s: state = %q, want a keyed digest", name, state)
		}
		states[name] = state
	}
	if states["client"] == states["no client"] {
		t.Error("a generated API key gives the process's own state")
	}

	for _, tt := range []struct {
		name string
		opts arcane.Options
		runs int32
	}{
		{"another API key", keyB, 0},
		{"the same API key", keyA, 1},
	} {
		res := callForState(t, &runs, credentialDeps(t, tt.opts), acceptState(states["client"]))
		if runs.Load() != tt.runs || res.IsError != (tt.runs == 0) {
			t.Errorf("%s: runs = %d, want %d: %q", tt.name, runs.Load(), tt.runs, resultText(t, res))
		}
	}
}

// weakStateEnv makes the test below print the state of its first credential
// and stop: it is then the other replica.
const weakStateEnv = "ARCANE_MCP_TEST_PRINT_WEAK_STATE"

// TestDispatch_Elicitation_StateOfAWeakCredential: a login or a static API key
// may be weak, so the state does not come from it alone, or a client could
// test guesses of it: another process that has the same credential refuses
// the state. So does this one with another credential or another instance,
// and it accepts it when the client's server was reclaimed and built again.
func TestDispatch_Elicitation_StateOfAWeakCredential(t *testing.T) {
	var runs atomic.Int32
	login := arcane.Options{Username: "arcane", Password: "p"}
	stateOf := func(opts arcane.Options) string {
		return callForState(t, &runs, credentialDeps(t, opts), mrtrRequest(nil, "")).RequestState
	}
	if os.Getenv(weakStateEnv) != "" {
		fmt.Println("state=" + stateOf(login) + ".")
		return
	}

	state := stateOf(login)
	for name, opts := range map[string]arcane.Options{
		"another password": {Username: "arcane", Password: "q"},
		"another user":     {Username: "arcane2", Password: "p"},
		"a static API key": {APIKey: "arc_static"},
		"another instance": {BaseURL: "http://other.invalid", Username: "arcane", Password: "p"},
	} {
		res := callForState(t, &runs, credentialDeps(t, opts), acceptState(state))
		if runs.Load() != 0 || !res.IsError || stateOf(opts) == state {
			t.Errorf("%s: the state is good for it too: %q", name, resultText(t, res))
		}
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), weakStateEnv+"=1")
	out, err := cmd.CombinedOutput()
	found := regexp.MustCompile(`state=(arcane-confirm/v2:[0-9a-f]{32})\.`).FindSubmatch(out)
	if err != nil || found == nil {
		t.Fatalf("the other process: %v: %s", err, out)
	}
	res := callForState(t, &runs, credentialDeps(t, login), acceptState(string(found[1])))
	if runs.Load() != 0 || !res.IsError {
		t.Errorf("an answer to another process's question ran: %q", resultText(t, res))
	}
	res = callForState(t, &runs, credentialDeps(t, login), acceptState(state))
	if runs.Load() != 1 || res.IsError {
		t.Errorf("the answer to this process's question: runs = %d: %q", runs.Load(), resultText(t, res))
	}
}
