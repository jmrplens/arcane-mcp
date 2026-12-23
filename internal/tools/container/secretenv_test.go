// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package container_test

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/container"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const (
	planted = "planted-secret-value"
	marker  = "(hidden: container.get with includeSecretValues true shows it)"
)

// secretArcane is a fake Arcane that answers body to every request and
// records what it was sent.
type secretArcane struct {
	body string
	sent []string // "METHOD uri body" of each request
}

// call dispatches action id of the served declaration.
func (f *secretArcane) call(t *testing.T, id string, args map[string]any) (data map[string]any, text string, isError bool) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.sent = append(f.sent, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		for name := range r.Header {
			if strings.Contains(strings.ToLower(name), "secret") {
				t.Errorf("header %s sent", name)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, f.body)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	res := toolutil.Dispatch(t.Context(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, toolutil.Policy{},
		toolutil.Call{Spec: servedSpec(t, id), Args: args, Confirm: true})
	var texts strings.Builder
	for _, part := range res.Content {
		if tc, ok := part.(*mcp.TextContent); ok {
			texts.WriteString(tc.Text)
		}
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	return data, texts.String(), res.IsError
}

// servedSpec is action id with its operation, and that operation's input
// schema unless the overlay has its own.
func servedSpec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	s := spec(t, id)
	doc, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	op, ok := doc.Operation(s.OperationID)
	if !ok {
		t.Fatalf("no operation %s", s.OperationID)
	}
	s.Operation = op
	if s.InputSchema == nil {
		s.InputSchema = op.InputSchema()
	}
	return s
}

// envelope is Arcane's answer with a container's details: config.env, the
// marked keys (any JSON), and members beside them.
func envelope(t *testing.T, env []string, keys any, more map[string]any) string {
	t.Helper()
	data := map[string]any{"id": "c1", "name": "web", "config": map[string]any{"env": env, "cmd": []string{"serve", "--token", planted}}}
	if keys != nil {
		data["secretEnvKeys"] = keys
	}
	out := map[string]any{"success": true, "data": data}
	maps.Copy(out, more)
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func note(n string) string {
	return "Values hidden in config.env: " + n + ", of variables that secretEnvKeys names. To read them, call container.get with includeSecretValues true. Nothing else is hidden: the command, the healthcheck and its output, and the labels are as Arcane sent them, even where they repeat one."
}

// container.get hides the values of the variables secretEnvKeys names, in
// the structured value and in the text, keeps everything else, and says how
// many it hid.
func TestGet_SecretEnv_HiddenByDefault(t *testing.T) {
	tests := []struct {
		name      string
		env, want []string
		keys      any
		note      any
	}{
		{"one of two", []string{"A=1", "TOKEN=" + planted}, []string{"A=1", "TOKEN=" + marker}, []string{"TOKEN"}, note("1")},
		{"a value with =", []string{"DSN=user=a;pw=" + planted}, []string{"DSN=" + marker}, []string{"DSN"}, note("1")},
		{"a repeated name", []string{"T=" + planted, "B=2", "T=old-" + planted}, []string{"T=" + marker, "B=2", "T=" + marker}, []string{"T", "T"}, note("2")},
		{"nothing to hide in an empty value or a bare name", []string{"EMPTY=", "BARE", "T=" + planted}, []string{"EMPTY=", "BARE", "T=" + marker}, []string{"EMPTY", "BARE", "T"}, note("1")},
		{"only empty values", []string{"EMPTY=", "BARE"}, []string{"EMPTY=", "BARE"}, []string{"EMPTY", "BARE"}, nil},
		{"a key env lacks", []string{"A=1"}, []string{"A=1"}, []string{"GONE"}, nil},
		{"names are compared whole", []string{"token=1", "TOKEN_FILE=/f"}, []string{"token=1", "TOKEN_FILE=/f"}, []string{"TOKEN"}, nil},
		{"an Arcane that marks nothing", []string{"T=v1"}, []string{"T=v1"}, nil, nil},
		{"an empty list", []string{"T=v1"}, []string{"T=v1"}, []string{}, nil},
	}
	for _, tt := range tests {
		for _, args := range []map[string]any{{"containerId": "web"}, {"containerId": "web", "includeSecretValues": false}} {
			t.Run(tt.name, func(t *testing.T) {
				f := &secretArcane{body: envelope(t, tt.env, tt.keys, nil)}
				got, text, isError := f.call(t, container.ActionGet, args)
				if isError {
					t.Fatalf("container.get failed: %s", text)
				}
				if env := jsontree.At[[]any](t, got, "config", "env"); !slices.Equal(strs(env), tt.want) {
					t.Errorf("config.env = %q, want %q", env, tt.want)
				}
				if !reflect.DeepEqual(got["secretEnvNote"], tt.note) {
					t.Errorf("secretEnvNote = %v, want %v", got["secretEnvNote"], tt.note)
				}
				checkHiddenText(t, text, tt.env, tt.note != nil)
				// The limit the note states: the command that repeats the
				// value still shows it.
				if cmd := strs(jsontree.At[[]any](t, got, "config", "cmd")); !slices.Contains(cmd, planted) {
					t.Errorf("config.cmd = %q", cmd)
				}
				if want := []string{"GET /api/agents/0/containers/web "}; !slices.Equal(f.sent, want) {
					t.Errorf("sent %q, want %q", f.sent, want)
				}
			})
		}
	}
}

// checkHiddenText checks that the text of a result holds none of env's
// entries with the planted value and, where one was hidden, the marker.
func checkHiddenText(t *testing.T, text string, env []string, hidden bool) {
	t.Helper()
	for _, entry := range env {
		if strings.Contains(entry, planted) && strings.Contains(text, entry) {
			t.Errorf("the text holds %q: %s", entry, text)
		}
	}
	if hidden && !strings.Contains(text, "="+marker) {
		t.Errorf("the text lacks the marker: %s", text)
	}
}

func strs(list []any) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, _ := v.(string)
		out = append(out, s)
	}
	return out
}

// Asked for, the values come back as Arcane sent them, without a note, and
// the argument is not sent to Arcane.
func TestGet_IncludeSecretValues_ReturnsThem(t *testing.T) {
	f := &secretArcane{body: envelope(t, []string{"A=1", "TOKEN=" + planted}, []string{"TOKEN"}, nil)}
	got, text, isError := f.call(t, container.ActionGet, map[string]any{"containerId": "web", "includeSecretValues": true})
	if isError {
		t.Fatalf("container.get failed: %s", text)
	}
	if env := strs(jsontree.At[[]any](t, got, "config", "env")); !slices.Equal(env, []string{"A=1", "TOKEN=" + planted}) {
		t.Errorf("config.env = %q", env)
	}
	if _, has := got["secretEnvNote"]; has || strings.Contains(text, "hidden") {
		t.Errorf("a note or a marker in an answer that hides nothing: %s", text)
	}
	if want := []string{"GET /api/agents/0/containers/web "}; !slices.Equal(f.sent, want) {
		t.Errorf("sent %q, want %q", f.sent, want)
	}
}

// Each environment's own answer (environments[].data) is hidden too, and
// one note counts them all. A member without the shape is left alone.
func TestGet_SecretEnv_EnvironmentData(t *testing.T) {
	f := &secretArcane{body: envelope(t, []string{"T=" + planted}, []string{"T"}, map[string]any{"environments": []any{
		map[string]any{"environment": map[string]any{"id": "0"}, "data": map[string]any{
			"config": map[string]any{"env": []string{"T=" + planted, "A=1"}}, "secretEnvKeys": []string{"T"},
		}},
		map[string]any{"environment": map[string]any{"id": "1"}, "data": nil},
	}})}
	got, _, _ := f.call(t, container.ActionGet, map[string]any{"containerId": "web"})
	first := jsontree.At[[]any](t, got, "environments")[0]
	env, _ := first.(map[string]any)
	if e := strs(jsontree.At[[]any](t, env, "data", "config", "env")); !slices.Equal(e, []string{"T=" + marker, "A=1"}) {
		t.Errorf("environments[0].data.config.env = %q", e)
	}
	if got["secretEnvNote"] != note("2") {
		t.Errorf("secretEnvNote = %v", got["secretEnvNote"])
	}
}

// An edit and a redeploy answer the new container's details, so they hide
// the same values. They cannot be asked for them: container.get is the one
// place.
func TestEditRedeploy_SecretEnv_Hidden(t *testing.T) {
	for _, id := range []string{container.ActionEdit, container.ActionRedeploy} {
		t.Run(id, func(t *testing.T) {
			f := &secretArcane{body: envelope(t, []string{"T=" + planted}, []string{"T"}, nil)}
			got, text, isError := f.call(t, id, map[string]any{"containerId": "web"})
			if isError {
				t.Fatalf("%s failed: %s", id, text)
			}
			if env := strs(jsontree.At[[]any](t, got, "config", "env")); !slices.Equal(env, []string{"T=" + marker}) || strings.Contains(text, "T="+planted) {
				t.Errorf("config.env = %q, text %s", env, text)
			}
			if got["secretEnvNote"] != note("1") {
				t.Errorf("secretEnvNote = %v", got["secretEnvNote"])
			}

			f = &secretArcane{body: f.body}
			_, text, isError = f.call(t, id, map[string]any{"containerId": "web", "includeSecretValues": true})
			if !isError || len(f.sent) != 0 || !strings.Contains(text, "includeSecretValues") {
				t.Errorf("includeSecretValues accepted: %v %s", f.sent, text)
			}

			// Arcane answers the ID alone when it cannot read the new
			// container (container/handler.go:639-652, v3.4.2).
			f = &secretArcane{body: `{"success":true,"data":{"id":"c2"}}`}
			if got, text, isError = f.call(t, id, map[string]any{"containerId": "web"}); isError || got["id"] != "c2" {
				t.Errorf("minimal answer = %v %s", got, text)
			}
		})
	}
}

// Arcane's failure is returned as it is.
func TestGet_Failure(t *testing.T) {
	f := &secretArcane{body: `not json`}
	if _, text, isError := f.call(t, container.ActionGet, map[string]any{"containerId": "web"}); !isError || !strings.Contains(text, "container.get failed") {
		t.Fatalf("result = %q", text)
	}
}

// A marker copied into an edit or a create is refused before any request,
// so the container keeps the real value.
func TestCopiedMarker_SendsNothing(t *testing.T) {
	for id, args := range map[string]map[string]any{
		container.ActionEdit:   {"containerId": "web", "environment": []any{"A=1", "T=" + marker}},
		container.ActionCreate: {"name": "web", "image": "nginx", "env": []any{"T=[redacted: use container.get]"}},
	} {
		f := &secretArcane{body: envelope(t, nil, nil, nil)}
		_, text, isError := f.call(t, id, args)
		if !isError || !strings.Contains(text, "holds a marker") || len(f.sent) != 0 {
			t.Errorf("%s = %q, sent %q", id, text, f.sent)
		}
	}
}

// container.get's schema is written by hand for the one argument of its
// own: the rest stays its operation's, so a parameter Arcane adds or
// describes anew shows here.
func TestGetSchema_IsTheOperationsPlusOne(t *testing.T) {
	s := servedSpec(t, container.ActionGet)
	own := toolutil.SchemaProperties(s.InputSchema)["includeSecretValues"]
	if p, _ := own.(map[string]any); p["type"] != "boolean" {
		t.Fatalf("includeSecretValues = %v", own)
	}
	// The served schema is shared by every call in the process: compare a
	// copy, so a second run, or a later test, still sees the argument.
	var copied map[string]any
	if err := json.Unmarshal([]byte(asJSON(t, s.InputSchema)), &copied); err != nil {
		t.Fatal(err)
	}
	delete(toolutil.SchemaProperties(copied), "includeSecretValues")
	if toolutil.SchemaProperties(s.InputSchema)["includeSecretValues"] == nil {
		t.Fatal("the comparison changed the served schema")
	}
	if got, want := asJSON(t, copied), asJSON(t, s.Operation.InputSchema()); got != want {
		t.Errorf("schema without includeSecretValues\n%s\nwant the operation's\n%s", got, want)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
