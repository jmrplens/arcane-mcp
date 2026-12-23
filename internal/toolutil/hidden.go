// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// The markers this server writes where it hides a value open with one of
// these texts. markedArgument looks for the opening alone, so that a marker
// that was cut, or whose end came escaped from Markdown, is still caught.
const (
	hiddenSecretOpening = "(hidden: container.get with includeSecretValues"
	redactedOpening     = "[redacted: use "
)

// HiddenSecretValue replaces the value of a variable Arcane marks as secret
// (a container's secretEnvKeys) in a tool's answer. It names the call that
// returns the value, for a reader who sees one entry alone. Parentheses, not
// brackets, so that the Markdown text spells it as the structured value
// does, and no comma, so that a short list stays on its line there.
const HiddenSecretValue = hiddenSecretOpening + " true shows it)"

// SecretEnvNote is the member a container's details gain when values of
// HiddenSecretValue's kind were hidden: how many, how to read them, and what
// else is not hidden. It is true of the tool's answer only: a data resource,
// which redacts more, leaves it out.
const SecretEnvNote = "secretEnvNote"

// RedactedMarker replaces a redacted value of a data resource backed by
// action.
func RedactedMarker(action string) string { return redactedOpening + action + "]" }

// markedArgument is the first argument, by name, that holds one of this
// server's markers in a string at any depth, or "". A caller that copies an
// answer back would otherwise write the marker over the value it stands for.
// Base64 content is not decoded.
func markedArgument(args map[string]any) string {
	for _, name := range SortedKeys(args) {
		if holdsMarker(args[name]) {
			return name
		}
	}
	return ""
}

// holdsMarker reports whether v is or holds a string with a marker.
func holdsMarker(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.Contains(t, hiddenSecretOpening) || strings.Contains(t, redactedOpening)
	case []any:
		return slices.ContainsFunc(t, holdsMarker)
	case map[string]any:
		for _, val := range t {
			if holdsMarker(val) {
				return true
			}
		}
	}
	return false
}

// markedArgumentRefusal ends the refusal of a call that markedArgument
// found a marker in. It never repeats the argument's value.
const markedArgumentRefusal = " holds a marker this server writes in place of a value it hides, not the value itself. Nothing was done. Send the real value: container.get with includeSecretValues true returns those hidden in config.env, container.edit_config returns a container's whole environment, and any other marker names the action that returns the value."

// hiddenValue stands for a value the caller sent and this server does not
// repeat, in a safe-mode preview, a confirmation question or a refusal.
const hiddenValue = "(hidden)"

// envName is a variable's name in a "NAME=value" entry.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]*$`)

// EnvEntryName is the variable's name in entry, an item of a "NAME=value"
// list, or "" when what stands there cannot be a name.
func EnvEntryName(entry string) string {
	name, _, _ := strings.Cut(entry, "=")
	if !envName.MatchString(name) {
		return ""
	}
	return name
}

// hideCredentials returns v without the secrets it may hold, at any depth,
// for a safe-mode preview or a refusal, which a client may show or log:
//   - the value of a credential-like key (secretName: passwords, tokens,
//     keys, a secret's data) is hiddenValue, booleans excepted
//     (rotateManagerToken=true is not a secret);
//   - a file's contents, environment variables, build arguments, request
//     headers and Dockerfile instructions (contentName) are shown by
//     hideContents;
//   - a webhook's URL (webhookURLName) keeps its scheme and host;
//   - every other URL loses its login (hideURLLogins);
//   - JSON sent as text is hidden inside in the same way (hideInText).
//
// A secret in any other text, such as a command, a label, a driver's option,
// a build's cache option or the path or query of another URL, is not found.
func hideCredentials(v any) any {
	switch t := v.(type) {
	case string:
		return hideInText(t)
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = hideCredentials(val)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			_, isBool := val.(bool)
			shown := hideURLLogins(k)
			switch {
			case isBool || val == nil:
				out[shown] = val
			case secretName(k):
				out[shown] = hiddenValue
			case contentName(k):
				out[shown] = hideContents(val)
			case webhookURLName(k):
				out[shown] = hiddenValue
				if text, ok := val.(string); ok {
					out[shown] = hideWebhookURL(text)
				}
			default:
				out[shown] = hideCredentials(val)
			}
		}
		return out
	}
	return v
}

// hideInText is s without the login of any URL in it. When s is a JSON
// object, list or string, which a client may send where one is expected, it
// is s written again without what hideCredentials hides. It is always
// written again: a name given twice is decoded once, so the first value
// would otherwise be shown unjudged.
func hideInText(s string) string {
	var inner any
	if json.Unmarshal([]byte(s), &inner) == nil {
		switch inner.(type) {
		case map[string]any, []any, string:
			return JSONText(hideCredentials(inner), "")
		}
	}
	return hideURLLogins(s)
}

// hideWebhookURL is the scheme and host of a webhook's URL, which say where
// it posts, or hiddenValue when s does not name them for certain.
func hideWebhookURL(s string) string {
	if s == "" {
		return s
	}
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme == "" || u.Host == "" || doubtfulLogin.MatchString(s) {
		return hiddenValue
	}
	return u.Scheme + "://" + u.Host + "/" + hiddenValue
}

// hideContents shows a file's contents as their size, and named values
// (environment variables, build arguments, headers), a "NAME=value" list or
// an object, as their names.
func hideContents(v any) any {
	switch t := v.(type) {
	case string:
		return sizeOf(t)
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			entry, _ := item.(string)
			out[i] = hideEnvEntry(entry)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if val != nil {
				val = hiddenValue
			}
			out[k] = val
		}
		return out
	}
	return v
}

// hideEnvEntry hides the value of a "NAME=value" entry. An entry without a
// value (NAME, NAME=) stays, and one without a name is hidden whole.
func hideEnvEntry(entry string) string {
	name := EnvEntryName(entry)
	switch {
	case name == "":
		return hiddenValue
	case entry == name, entry == name+"=":
		return entry
	}
	return name + "=" + hiddenValue
}

// sizeOf stands for contents that are not shown.
func sizeOf(s string) string { return fmt.Sprintf("(%d bytes)", len(s)) }
