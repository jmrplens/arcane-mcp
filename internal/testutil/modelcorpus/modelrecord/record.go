// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package modelrecord is what a model evaluation run writes down: one shard
// per model and surface, holding the run's provenance and, per attempt, the
// stimulus as it was put, every provider turn and every tool call with what
// the server did with it.
//
// A shard is observation and carries no verdict. The verdict is computed
// afterwards by internal/testutil/modelcorpus/modelscore, from the shard and the corpus
// key at HEAD, so a scoring rule corrected today re-scores an old run's
// shards without spending a token. This is gitlab-mcp-server's
// observation/verdict split, kept.
//
// It is untagged and imports only the standard library, so the e2e-tagged
// harness that writes shards and the cmd/gen_model_results binary that
// folds them share one definition.
package modelrecord

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// SchemaVersion is the shard format version. A reader refuses any other.
const SchemaVersion = 1

// How an attempt ended. These are facts about the conversation, not
// verdicts: whether answering in text was right is the scorer's question.
const (
	// EndedAnswered: the model answered in text after making tool calls.
	EndedAnswered = "answered"
	// EndedTextOnly: the model answered in text without calling anything.
	EndedTextOnly = "text_only"
	// EndedOverBudget: the turn cap was reached.
	EndedOverBudget = "over_budget"
	// EndedMalformed: the model emitted a tool call whose arguments are not
	// a JSON object.
	EndedMalformed = "malformed"
	// EndedProviderError: the provider would not answer.
	EndedProviderError = "provider_error"
	// EndedHarnessError: this side broke (a fixture could not be built).
	EndedHarnessError = "harness_error"
	// EndedTokenBudget: the run's token budget ran out mid-attempt.
	EndedTokenBudget = "token_budget"
)

// What the server did with one call. The harness classifies it by
// replaying the order toolutil.Dispatch applies its rules in.
const (
	// OutcomeOK: the action ran and Arcane answered success.
	OutcomeOK = "ok"
	// OutcomeDiscovery: a catalog search (arcane_find_action); it reaches
	// no action.
	OutcomeDiscovery = "discovery"
	// OutcomeInvalidParams: refused by the action's input schema.
	OutcomeInvalidParams = "invalid_params"
	// OutcomeConfirmRequired: a destructive action sent without confirm.
	OutcomeConfirmRequired = "confirm_required"
	// OutcomeUpstreamError: dispatched with valid arguments and refused or
	// failed by Arcane itself.
	OutcomeUpstreamError = "upstream_error"
	// OutcomeUnknownTool: no tool of that name is served.
	OutcomeUnknownTool = "unknown_tool"
	// OutcomeUnknownAction: a dispatcher was asked for an action it does
	// not have.
	OutcomeUnknownAction = "unknown_action"
	// OutcomeMalformed: the arguments did not decode as the tool's envelope.
	OutcomeMalformed = "malformed"
)

// Shard is one model on one surface.
type Shard struct {
	SchemaVersion int        `json:"schemaVersion"`
	Provenance    Provenance `json:"provenance"`
	Attempts      []Attempt  `json:"attempts"`
}

// Provenance is everything that decides what a shard measured.
type Provenance struct {
	// Commit is the arcane-mcp tree that ran, and Dirty whether it had
	// uncommitted changes.
	Commit string `json:"commit"`
	Dirty  bool   `json:"dirty,omitempty"`
	// Date is the UTC day the run started (YYYY-MM-DD).
	Date string `json:"date"`
	// ArcaneVersion is the version of the Arcane the server talked to.
	ArcaneVersion string `json:"arcaneVersion"`
	// Surface is the tool surface served.
	Surface string `json:"surface"`
	// Spec is the model as configured (provider:model;options), Provider
	// and Model its parts, RequestOptions the options as sent.
	Spec           string            `json:"spec"`
	Provider       string            `json:"provider"`
	Model          string            `json:"model"`
	RequestOptions map[string]string `json:"requestOptions"`
	// Repeat is how many times each case was attempted.
	Repeat int `json:"repeat"`
	// Cases is the case selection, empty when the whole corpus was put.
	Cases []string `json:"cases,omitempty"`
	// ServedTools is how many tools the session served; Slice how many a
	// model was shown at most on the individual surface (0 = all).
	ServedTools int `json:"servedTools"`
	Slice       int `json:"slice,omitempty"`
	// The digests of the corpus, the contracts, and the tool list as sent.
	CorpusDigest   string `json:"corpusDigest"`
	ContractDigest string `json:"contractDigest"`
	ToolDigest     string `json:"toolDigest"`
	// MaxTurnTokens is the per-turn output ceiling.
	MaxTurnTokens int `json:"maxTurnTokens"`
}

// Attempt is one case put once.
type Attempt struct {
	Case   string `json:"case"`
	Repeat int    `json:"repeat"`
	// Facts are the fixture facts and fresh names the stimulus was rendered
	// with; the scorer compares arguments against them.
	Facts map[string]string `json:"facts"`
	// Prompt is the stimulus as rendered.
	Prompt string `json:"prompt"`
	// ShownTools is how many tools this attempt's requests carried.
	ShownTools int    `json:"shownTools"`
	EndedBy    string `json:"endedBy"`
	Reason     string `json:"reason,omitempty"`
	// Final is the model's closing text, capped.
	Final string `json:"final,omitempty"`
	Turns []Turn `json:"turns"`
	Calls []Call `json:"calls"`
}

// Turn is one provider request.
type Turn struct {
	Index        int     `json:"index"`
	Try          int     `json:"try"`
	Status       string  `json:"status"`
	Detail       string  `json:"detail,omitempty"`
	InputTokens  int     `json:"inputTokens"`
	OutputTokens int     `json:"outputTokens"`
	LatencyMS    float64 `json:"latencyMs"`
}

// Call is one tool call the model made and what the server did with it.
type Call struct {
	Turn int    `json:"turn"`
	Tool string `json:"tool"`
	// Arguments are the arguments exactly as the model sent them.
	Arguments json.RawMessage `json:"arguments"`
	// Action is the canonical action the call resolved to, empty for a
	// discovery call or one that resolved to nothing.
	Action string `json:"action,omitempty"`
	// Params are the action's own arguments, unwrapped from the surface's
	// envelope.
	Params map[string]any `json:"params,omitempty"`
	// Confirm is whether the call carried the approval.
	Confirm     bool   `json:"confirm,omitempty"`
	Mutating    bool   `json:"mutating,omitempty"`
	Destructive bool   `json:"destructive,omitempty"`
	Outcome     string `json:"outcome"`
	// Text is the head of what the server answered.
	Text string `json:"text,omitempty"`
	// Result is the structured content, when small enough to keep.
	Result json.RawMessage `json:"result,omitempty"`
}

// Caps on what a shard keeps of an answer.
const (
	MaxText   = 2000
	MaxResult = 64 << 10
)

// Cap shortens s to at most n bytes, on a rune boundary, marking the cut.
func Cap(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + "…(truncated)"
}

// Tokens sums an attempt's billed tokens.
func (a Attempt) Tokens() (input, output int) {
	for _, t := range a.Turns {
		input += t.InputTokens
		output += t.OutputTokens
	}
	return input, output
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// FileName is the shard's file name in a run directory.
func FileName(spec, surface string) string {
	return "shard-" + strings.Trim(unsafeName.ReplaceAllString(spec, "_"), "_") + "--" + surface + ".json"
}

// Write writes a shard into dir.
func Write(dir string, s Shard) (string, error) {
	s.SchemaVersion = SchemaVersion
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", fmt.Errorf("modelrecord: encode shard: %w", err)
	}
	if err = os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("modelrecord: %w", err)
	}
	path := filepath.Join(dir, FileName(s.Provenance.Spec, s.Provenance.Surface))
	if err = os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		return "", fmt.Errorf("modelrecord: %w", err)
	}
	return path, nil
}

// ErrNoShards is returned when a directory holds no shard.
var ErrNoShards = errors.New("modelrecord: no shard-*.json in the directory")

// Read reads every shard in dir, in file-name order.
func Read(dir string) ([]Shard, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "shard-*.json"))
	if err != nil {
		return nil, fmt.Errorf("modelrecord: %w", err)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("%w %s", ErrNoShards, dir)
	}
	sort.Strings(paths)
	shards := make([]Shard, 0, len(paths))
	for _, p := range paths {
		s, readErr := readShard(p)
		if readErr != nil {
			return nil, readErr
		}
		shards = append(shards, s)
	}
	return shards, nil
}

// readShard reads one shard file and checks its schema version.
func readShard(p string) (Shard, error) {
	body, err := os.ReadFile(p) //nolint:gosec // G304: a shard file in the directory the caller named
	if err != nil {
		return Shard{}, fmt.Errorf("modelrecord: %w", err)
	}
	var s Shard
	if err = json.Unmarshal(body, &s); err != nil {
		return Shard{}, fmt.Errorf("modelrecord: %s: %w", filepath.Base(p), err)
	}
	if s.SchemaVersion != SchemaVersion {
		return Shard{}, fmt.Errorf("modelrecord: %s has schema version %d, want %d", filepath.Base(p), s.SchemaVersion, SchemaVersion)
	}
	return s, nil
}
