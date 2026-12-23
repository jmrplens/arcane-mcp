// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package s3destination_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/s3destination"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the s3_destination action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range s3destination.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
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

// TestDestructive_S3DestinationActions: delete and sync need confirmation
// on every call (delete drops the record and its secret, sync deletes every
// destination it does not list), update only when it passes a
// secretAccessKey (it replaces a stored secret no action reads back, as
// registry.update's token, D10), and the others never: create adds, the
// two tests save nothing and the reads change nothing.
func TestDestructive_S3DestinationActions(t *testing.T) {
	id := map[string]any{"id": "d"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{s3destination.ActionDelete, id, true},
		{s3destination.ActionSync, map[string]any{"destinations": []any{}}, true},
		{s3destination.ActionUpdate, map[string]any{"id": "d", "secretAccessKey": "s"}, true},
		{s3destination.ActionUpdate, map[string]any{"id": "d", "secretAccessKey": ""}, true},
		{s3destination.ActionUpdate, map[string]any{"id": "d", "name": "n"}, false},
		{s3destination.ActionUpdate, map[string]any{"id": "d", "accessKeyId": "a", "prefix": ""}, false},
		{s3destination.ActionCreate, map[string]any{"name": "n", "bucket": "b", "region": "r", "accessKeyId": "a", "secretAccessKey": "s"}, false},
		{s3destination.ActionTest, map[string]any{"id": "d", "secretAccessKey": "s"}, false},
		{s3destination.ActionTestConfiguration, map[string]any{"name": "n", "secretAccessKey": "s"}, false},
		{s3destination.ActionGet, id, false},
		{s3destination.ActionUsage, id, false},
		{s3destination.ActionList, map[string]any{}, false},
		{s3destination.ActionOptions, map[string]any{}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	for _, id := range []string{s3destination.ActionDelete, s3destination.ActionSync} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
	if !spec(t, s3destination.ActionUpdate).ConditionallyDestructive() {
		t.Errorf("%s should be destructive only with secretAccessKey", s3destination.ActionUpdate)
	}
}

// TestConfirmNotes: delete says the objects in the bucket stay, sync that
// unlisted destinations go and listed ones are overwritten with their
// secret, update that a sent secret replaces the stored one, and no other
// action carries a note.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{s3destination.ActionDelete, map[string]any{"id": "d"}, []string{"stored credentials are deleted", "remote environments drop their copy", "objects in the bucket stay"}},
		// Arcane v3.3.0 ForgetS3Destination (#5281): localOnly deletes the
		// S3-only backup records here and on every remote environment.
		{s3destination.ActionDelete, map[string]any{"id": "d", "localOnly": true}, []string{"With localOnly true, every backup record kept only on this destination is deleted too", "can no longer be restored from Arcane"}},
		{s3destination.ActionSync, map[string]any{"destinations": []any{}}, []string{"whose id is not listed is deleted unless it is in use", "secret included"}},
		{s3destination.ActionUpdate, map[string]any{"id": "d", "secretAccessKey": "s"}, []string{"replaces the stored secret", "no action can read back", "An empty one keeps"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if note := spec(t, s3destination.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "d", "name": "n"}); note != "" {
		t.Errorf("update without a secret shows a confirm note: %q", note)
	}
	for _, id := range []string{s3destination.ActionCreate, s3destination.ActionTest, s3destination.ActionTestConfiguration, s3destination.ActionGet, s3destination.ActionList, s3destination.ActionOptions, s3destination.ActionUsage} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/s3/handler.go and service.go, pkg/s3/s3.go,
// pkg/pagination/reflect.go, migrations 00122 and 00123 that move every
// backup policy into backup_policies) and away from what v2 did and the
// earlier text said: update replacing the whole configuration, the 422 of a
// partial test body, the global volume policies left out of the in-use
// check.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{s3destination.ActionList, []string{"manager-wide", "at most 100", "-1 for all", "secretConfigured", "s3_destination.options"}, nil},
		{s3destination.ActionOptions, []string{"sorted by name", "secretConfigured"}, nil},
		{s3destination.ActionGet, []string{"unknown id fails with 404", "never returned"}, []string{"replaces every field"}},
		{s3destination.ActionCreate, []string{"connection test", "400 and the S3 error", "a name in use fails with 400", "region unless endpoint is set", "false when left out", "remote environments in the background"}, []string{"Required: name"}},
		{s3destination.ActionUpdate, []string{"Partial update", "only the fields sent change", "empty string sent for endpoint or prefix clears it", "needs secretAccessKey in the same call", "name and prefix change without it", "even a rename fails with 400", "cannot be asked (400)", "unknown id with 404"}, []string{"Replaces the whole configuration", "send every field"}},
		{s3destination.ActionTestConfiguration, []string{"saves nothing", ".arcane-connection-test-*", "400 with the S3 error", "helper containers"}, nil},
		{s3destination.ActionTest, []string{"With only id", "not a patch", "counts as empty", "nothing is merged", "equal the saved ones (400 otherwise)", "unknown id fails with 404", "helper containers"}, []string{"422"}},
		{s3destination.ActionUsage, []string{"system, volume or project, global or per volume or project, enabled or not", "still running", "checks only this instance", "inUse false, not 404"}, []string{"System-managed volume backup policies", "are not checked"}},
		{s3destination.ActionDelete, []string{"409", "objects in the bucket stay", "offline agent blocks it", "unknown id fails with 404"}, []string{"does not check system-managed"}},
		{s3destination.ActionSync, []string{"REPLACES", "not listed is deleted", "answers 400 after the rest is applied", "without a transaction", "a name another id holds", "No connection test runs", "nothing is pushed on", "environment.sync"}, nil},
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
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: the
// sort fields found by json name (accessKeyId and useSsl sort now), the
// kept and cleared fields of the partial update, the whole-body test, and
// the sync times as gorm stores them (Save fills updatedAt on a new and on
// a changed destination alike, seen live on v3.2.1).
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{s3destination.ActionList, "sort", []string{"accessKeyId", "useSsl", "createdAt", "updatedAt included"}, []string{"accessKeyId and useSsl included"}},
		{s3destination.ActionCreate, "endpoint", []string{"http:// or https:// prefix is replaced", "any other scheme"}, nil},
		{s3destination.ActionCreate, "useSsl", []string{"Left out, it is false"}, nil},
		{s3destination.ActionUpdate, "name", []string{"Left out, the stored value is kept"}, nil},
		{s3destination.ActionUpdate, "endpoint", []string{"An empty string clears it", "needs a region", "needs secretAccessKey", "`s3_destination.usage`"}, []string{"Left out or empty, the stored endpoint is cleared"}},
		{s3destination.ActionUpdate, "prefix", []string{"empty string moves it to the bucket root", "Left out, the stored value is kept", "in use"}, nil},
		{s3destination.ActionUpdate, "accessKeyId", []string{"needs secretAccessKey"}, []string{"cannot change while"}},
		{s3destination.ActionUpdate, "secretAccessKey", []string{"Left out or empty, the stored secret is kept", "fails with 400"}, nil},
		{s3destination.ActionTest, "bucket", []string{"Needed once any setting is sent"}, []string{"422"}},
		{s3destination.ActionTest, "endpoint", []string{"counts as empty, not as the saved value"}, nil},
		{s3destination.ActionTest, "useSsl", []string{"counts as false"}, nil},
		{s3destination.ActionTest, "secretAccessKey", []string{"Left out or empty, the stored secret is used"}, []string{"422"}},
		{s3destination.ActionSync, "destinations[].createdAt", []string{"Left out or the zero time", "time of the call"}, nil},
		{s3destination.ActionSync, "destinations[].updatedAt", []string{"never stored", "only marks the destination as changed", "a new or changed destination is saved with the time of the call"}, []string{"the stored one is kept", "stores it as sent"}},
		{s3destination.ActionSync, "destinations[].name", []string{"a name another id holds stops the call"}, nil},
		{s3destination.ActionSync, "destinations[].secretConfigured", []string{"Ignored here"}, nil},
	}
	for _, c := range cases {
		note, ok := spec(t, c.id).ParamNotes[c.param]
		if !ok {
			t.Errorf("%s has no note on %s", c.id, c.param)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(note.Description, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, note.Description)
			}
		}
		for _, n := range c.not {
			if strings.Contains(note.Description, n) {
				t.Errorf("%s %s still says %q", c.id, c.param, n)
			}
		}
	}
}

// TestServedText_D47 holds every text the overlay serves (usage, aliases,
// confirm notes, parameter notes, next steps) to printable ASCII without a
// semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range s3destination.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.Aliases...)
		texts = append(texts, s.NextSteps...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description, n.ExternalID)
		}
		for _, text := range texts {
			if r := d47(text); r != -1 {
				t.Errorf("%s serves %q outside D47 in %q", s.ID, r, text)
			}
		}
	}
}
