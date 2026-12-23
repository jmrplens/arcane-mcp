// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podmanquadlet_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/podmanquadlet"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range podmanquadlet.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// buildCatalog builds the catalog once for every test of the package.
var buildCatalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

// catalogSpec is the action as the catalog builds it, with its operation
// and input schema attached, so Run can build the request.
func catalogSpec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := buildCatalog()
	if err != nil {
		t.Fatal(err)
	}
	s, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing from the catalog", id)
	}
	return s
}

// update, delete and lifecycle stop or restart destroy: update replaces
// the file, delete stops the unit (a .container quadlet's container goes
// with its anonymous volumes) and removes the file and its extra files,
// and a stop removes the container. Each says so before the confirmation,
// update only when extra files are sent (the content is padded by this
// server, extra files cannot be). create, start and the reads need none.
func TestDestructive_Classification(t *testing.T) {
	tests := []struct {
		id       string
		args     map[string]any
		destroys bool
		note     string
	}{
		{podmanquadlet.ActionList, map[string]any{"name": []any{"^web"}}, false, ""},
		{podmanquadlet.ActionGet, map[string]any{"name": "web.container"}, false, ""},
		{podmanquadlet.ActionFileGet, map[string]any{"name": "web.container"}, false, ""},
		{podmanquadlet.ActionCreate, map[string]any{"name": "web.container", "content": "[Container]\n"}, false, ""},
		{podmanquadlet.ActionUpdate, map[string]any{"name": "web.container", "content": "[Container]\n"}, true, ""},
		{podmanquadlet.ActionUpdate, map[string]any{"name": "web.container", "content": "[Container]\n", "extraFiles": []any{map[string]any{"name": "web.env", "content": "A=1\n"}}}, true, "keeps the old file's tail"},
		{podmanquadlet.ActionDelete, map[string]any{"name": "web.container"}, true, "extra files installed with the quadlet are deleted"},
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.container", "action": "start"}, false, ""},
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.container", "action": "stop"}, true, "anonymous volumes"},
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.container", "action": "Restart"}, true, "A restart then starts a new container."},
		// A .kube quadlet's start plays its manifest with kube play --replace.
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.kube", "action": "start"}, true, "plays its manifest with podman kube play --replace whenever it starts"},
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.kube", "action": "stop"}, true, "deletes the Podman secrets named like the Secrets it declares, or whose ID starts with such a name, whoever created them, and with KubeDownForce=true in [Kube] also the volumes"},
		// kube down reads the volumes of kind Pod documents only, not those
		// of a workload's pod template (Podman v5.8.0 play.go:1711-1760).
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.kube", "action": "stop"}, true, "the claims, ConfigMaps and Secrets its Pod documents mount (not those a Deployment, DaemonSet or Job template mounts)"},
		// VolumeRm resolves each name with LookupVolume, which falls back to
		// the only volume whose name starts with it (Podman v5.8.0
		// abi/volumes.go:71-72, sqlite_state.go:2219-2243).
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.kube", "action": "restart"}, true, "template mounts), or the single volume whose name starts with such a name when no volume has that name, data included."},
		// kube down deletes the manifest's secrets, and with KubeDownForce
		// its volumes, also when the quadlet is deleted.
		{podmanquadlet.ActionDelete, map[string]any{"name": "web.kube"}, true, "A .kube quadlet's stop runs podman kube down, which removes the manifest's pods and deletes the Podman secrets"},
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.pod", "action": "start"}, false, ""},
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.kube.container", "action": "start"}, false, ""},
		{podmanquadlet.ActionLifecycle, map[string]any{"name": "web.KUBE", "action": "start"}, false, ""},
	}
	for _, tt := range tests {
		s := catalogSpec(t, tt.id)
		if got := s.DestructiveFor(tt.args); got != tt.destroys {
			t.Errorf("%s(%v) DestructiveFor = %v, want %v", tt.id, tt.args, got, tt.destroys)
		}
		note := s.ConfirmNoteFor(tt.args)
		if tt.note == "" && note != "" {
			t.Errorf("%s(%v) ConfirmNoteFor = %q, want none", tt.id, tt.args, note)
		}
		if !strings.Contains(note, tt.note) {
			t.Errorf("%s(%v) ConfirmNoteFor = %q, want %q", tt.id, tt.args, note, tt.note)
		}
	}
	if got := spec(t, podmanquadlet.ActionLifecycle).DestructiveWhenText(); got != "action is stop or restart or name ends in .kube" {
		t.Errorf("lifecycle DestructiveWhenText = %q", got)
	}
}

// isKubeQuadlet reads the name as Podman reads the type, from the
// extension as written, and counts a value it cannot read.
func TestIsKubeQuadlet(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{"web.kube", true},
		{"a.b.kube", true},
		{".kube", true},
		{"web.container", false},
		{"web.kube.container", false},
		{"web.KUBE", false},
		{"web-kube", false},
		{"", false},
		{nil, false},
		{3.0, true},
	} {
		if got := podmanquadlet.IsKubeQuadlet(tc.v); got != tc.want {
			t.Errorf("isKubeQuadlet(%v) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

// TestUsage_V321Notes: the texts follow what Arcane v3.2.1 and the
// estate's Podman 5.8 do. list's name goes to Podman, which reads it as an
// unanchored regular expression, and status is Arcane's whole-string,
// case-folded match (quadlets/service.go List). get, update and lifecycle
// look the name up through that filter (find), so a name with a regular
// expression character is never found. Podman 5.8 rewrites a replaced
// file without truncating it and fails every list once a template is
// installed (both seen live). delete removes the extra files too.
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		podmanquadlet.ActionList:      {"matches any of the given patterns", "equals one of the values", "Not loaded", "Podman 5.8 or later (else 400)", "missing the instance name"},
		podmanquadlet.ActionGet:       {"PODMAN_SYSTEMD_UNIT", "every container of the pod", "status is then Not loaded", "404"},
		podmanquadlet.ActionFileGet:   {"an extra file installed beside one (web.env) answers 404"},
		podmanquadlet.ActionCreate:    {"already exists, refusing to overwrite", "Podman 6.1 or later, else 400", "Do not install a template", "removed from the host by hand", "keyed by the temporary path Podman unpacked the upload to", "sorts before the quadlet's file name is refused with 400", "the template cannot be deleted through Arcane"},
		podmanquadlet.ActionUpdate:    {"without truncating it", "pads a shorter content with trailing newlines", "An extra file left out stays as it is", "at least as long as the old one", "404"},
		podmanquadlet.ActionDelete:    {"extra files installed with it are deleted", "which stay on the host", "answers 409 yet is removed", "recursive option is not set", "404", "so do named volumes but those a .kube quadlet's stop removes", "with KubeDownForce=true in [Kube] also the volumes"},
		podmanquadlet.ActionLifecycle: {"anonymous volumes", "Not loaded", "else 503", "ContainerName=", "container.redeploy, container.edit and container.delete refuse them with 409", "so does start of a quadlet whose name ends in .kube", "container.lifecycle stop stops the whole unit (podman kube down, as above, secrets included) and restart replays the manifest, and container.lifecycle, which reads the container and its unit first, asks for both", "or of a unit of Podman's podman-kube@ template (which labels its containers the same way and stops with podman kube down without --force)", "it does not check that the unit is a quadlet's", "checks that systemd has that unit loaded and that it owns the container's conmon process", "Requires=, Wants=, BindsTo= or Upholds=", "not its dependencies"},
	} {
		u := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
	for _, c := range []struct{ id, param, want string }{
		{podmanquadlet.ActionList, "name", "unanchored regular expression"},
		{podmanquadlet.ActionList, "name", "comma is one pattern"},
		{podmanquadlet.ActionList, "status", "a part such as active matches nothing"},
		{podmanquadlet.ActionGet, "name", "regular expression character"},
		{podmanquadlet.ActionLifecycle, "name", "regular expression character"},
		{podmanquadlet.ActionUpdate, "name", "regular expression character"},
		{podmanquadlet.ActionCreate, "name", "Use only letters, digits, dots, dashes and underscores"},
		{podmanquadlet.ActionCreate, "name", "breaks list, get, update and lifecycle of every quadlet"},
		{podmanquadlet.ActionUpdate, "extraFiles[].content", "without truncating it"},
		{podmanquadlet.ActionUpdate, "content", "trailing newlines this server adds"},
		{podmanquadlet.ActionCreate, "extraFiles[].name", "removes it with the quadlet"},
		{podmanquadlet.ActionCreate, "extraFiles[].name", "must also sort after the quadlet's own file name"},
		{podmanquadlet.ActionUpdate, "extraFiles[].name", "is refused with 400 not a supported Quadlet file type while the quadlet file is installed anyway"},
	} {
		if d := spec(t, c.id).ParamNotes[c.param].Description; !strings.Contains(d, c.want) {
			t.Errorf("%s %s note = %q, want %q", c.id, c.param, d, c.want)
		}
	}
}

// TestUsage_V341Notes: what Arcane v3.4.0 added and changed, read in
// quadlets/tools.go and service.go and seen live on the e2e estate. The
// preview's generator sees the files of the call only and leaves systemd's
// own values alone, but KillMode= and Type=. The journal is the unit's
// current run, which systemd forgets after a clean stop, and
// journalAvailable is worked out by get only. An update outside the install
// directory is refused (#5411), and a start reloads systemd for a unit it
// does not have (#5432).
func TestUsage_V341Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		podmanquadlet.ActionPreview: {
			"installing nothing", "The generator sees only the files of the call", "until its text is sent as an extra file",
			"Most other values systemd reads in [Unit], [Service] and [Install] are not checked", "only mixed or control-group for KillMode= and only notify or oneshot for Type=",
			"[Unit] dependency (Requires=db.container)", "Without the generator, install a new quadlet anyway", "an extra file that sorts before the quadlet", "no matching Quadlet generator for Podman", "Arcane's own container images", "v3.4.0",
		},
		podmanquadlet.ActionJournal: {
			"the last 100 lines", "earlier runs left out", "systemd's own lines, such as the exit status, are not in it", "journalAvailable in podman_quadlet.get",
			"503 (journal unavailable)", "so read the journal before a stop", "/run/arcane-journal", "image with journalctl", "v3.4.0",
			"systemdAvailable false in podman.status", "the user Arcane runs as may not read the journal", "LogDriver=k8s-file", "run journalctl -u with the quadlet's unitName on the host",
		},
		podmanquadlet.ActionGet:    {"journalAvailable says whether podman_quadlet.journal can read", "put on the host since systemd last reloaded", "Podman's parse error (parsing Quadlet file"},
		podmanquadlet.ActionList:   {"journalAvailable is always false here", "has not read yet", "starts with parsing Quadlet file"},
		podmanquadlet.ActionCreate: {"That covers the install directory only", "podman_quadlet.preview checks the text beforehand", "a second row with an empty name and type", "removes one file per call"},
		podmanquadlet.ActionDelete: {"Each call removes one file", "look for the name in podman_quadlet.list afterwards"},
		podmanquadlet.ActionUpdate: {
			"Only a quadlet in Podman's install directory can be updated", "answers 409 (outside the Podman quadlet install directory)", "Do not send it to podman_quadlet.create instead",
		},
		podmanquadlet.ActionLifecycle: {
			"Arcane v3.4.0 and later reloads systemd and tries once more", "even after a systemd daemon-reload", "It does not reload for a unit systemd already has", "podman_quadlet.journal then says why",
		},
	} {
		u := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
	for _, c := range []struct{ id, param, want string }{
		{podmanquadlet.ActionPreview, "app", "Arcane ignores it here"},
		{podmanquadlet.ActionPreview, "intent", "only chooses the permission"},
		{podmanquadlet.ActionPreview, "extraFiles[].name", "its order against the draft's name does not matter here"},
		{podmanquadlet.ActionCreate, "content", "`podman_quadlet.preview` finds both out beforehand, where Arcane has the generator"},
		{podmanquadlet.ActionJournal, "name", "compares the names exactly"},
	} {
		if d := spec(t, c.id).ParamNotes[c.param].Description; !strings.Contains(d, c.want) {
			t.Errorf("%s %s note = %q, want %q", c.id, c.param, d, c.want)
		}
	}
	for id, want := range map[string]string{
		podmanquadlet.ActionLifecycle: "`podman_quadlet.journal`, or with journalctl on the host",
		podmanquadlet.ActionGet:       "A status that starts with parsing Quadlet file names the fault itself",
		podmanquadlet.ActionFileGet:   "`podman_quadlet.preview` (intent update) where Arcane has Podman's generator",
		podmanquadlet.ActionPreview:   "`podman_quadlet.create`",
		podmanquadlet.ActionJournal:   "`podman_quadlet.update`",
		podmanquadlet.ActionUpdate:    "systemctl daemon-reload",
	} {
		if steps := strings.Join(spec(t, id).NextSteps, " "); !strings.Contains(steps, want) {
			t.Errorf("%s next steps lack %q: %s", id, want, steps)
		}
	}
}

// preview and journal only read: neither is mutating nor asks, whatever
// the intent.
func TestReads_V341(t *testing.T) {
	for id, args := range map[string]map[string]any{
		podmanquadlet.ActionPreview: {"intent": "update", "name": "web.container", "content": "[Container]\n"},
		podmanquadlet.ActionJournal: {"name": "web.container"},
	} {
		s := catalogSpec(t, id)
		if s.Mutating || s.DestructiveFor(args) {
			t.Errorf("%s Mutating=%v DestructiveFor=%v, want neither", id, s.Mutating, s.DestructiveFor(args))
		}
	}
}

// No text keeps a v2 claim: the pod filter and the Podman 6.0 status
// filter of v2.17 (v3 dropped pod and filters status itself), the comma
// list of the old executor, and the v2 permission names (the access line
// served with each action names the v3 podman-quadlets permissions).
func TestTexts_NoStaleClaims(t *testing.T) {
	stale := []string{"Podman 6.0", "Filter with name, pod", "podman:read", "podman:quadlets", "Needs podman", "comma-separated", "glob"}
	for _, s := range podmanquadlet.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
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

// fileAnswer is Arcane's answer to get-podman-quadlet-file.
type fileAnswer struct {
	Success bool     `json:"success"`
	Data    fileData `json:"data"`
}

type fileData struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// updateServer answers the file read with current and records the update
// it is sent. failFile and failUpdate make that request fail instead.
type updateServer struct {
	t                    *testing.T
	env, name, current   string
	failFile, failUpdate bool
	reads, updates       int
	body                 map[string]any
}

func (u *updateServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	base := "/api/agents/" + u.env + "/podman/quadlets/" + u.name
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.EscapedPath() == base+"/file":
		u.reads++
		if u.failFile {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"Failed to read quadlet file: no such quadlet"}`))
			return
		}
		out, err := json.Marshal(fileAnswer{Success: true, Data: fileData{Name: u.name, Content: u.current}})
		if err != nil {
			u.t.Errorf("encode the file answer: %v", err)
		}
		_, _ = w.Write(out)
	case r.Method == http.MethodPut && r.URL.EscapedPath() == base:
		u.updates++
		if u.reads == 0 {
			u.t.Error("update sent before the current file was read")
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &u.body); err != nil {
			u.t.Errorf("update body %q: %v", raw, err)
		}
		if u.failUpdate {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"title":"Internal Server Error","status":500,"detail":"Failed to update quadlet: boom"}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"installedQuadlets":{"/tmp/q/web.container":"/etc/containers/systemd/web.container"},"quadletErrors":{}}}`))
	default:
		u.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusTeapot)
	}
}

func runUpdate(t *testing.T, u *updateServer, args map[string]any) (*toolutil.Result, error) {
	t.Helper()
	srv := httptest.NewServer(u)
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return catalogSpec(t, podmanquadlet.ActionUpdate).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args)
}

// podman_quadlet.update reads the current file from the update's own
// path and pads a shorter content with newlines to the old length, so
// Podman 5.8, which does not truncate the file it rewrites, leaves nothing
// of the old text. A content at least as long, or not a string, is sent
// as it is, and the other arguments are sent unchanged.
func TestUpdate_PadsShorterContent(t *testing.T) {
	extra := []any{map[string]any{"name": "web.env", "content": "A=1\n"}}
	tests := []struct {
		name, env, path, current string
		args                     map[string]any
		want                     any
	}{
		{"shorter is padded", "0", "web.container", "[Container]\nImage=a\nExec=sleep 1\n", map[string]any{"name": "web.container", "content": "[Container]\nImage=a\n", "extraFiles": extra}, "[Container]\nImage=a\n" + strings.Repeat("\n", 13)},
		{"one byte shorter", "0", "web.container", "[Container]\nX\n", map[string]any{"name": "web.container", "content": "[Container]\n\n"}, "[Container]\n\n\n"},
		{"same length is sent as is", "0", "web.container", "[Container]\nA\n", map[string]any{"name": "web.container", "content": "[Container]\nB\n"}, "[Container]\nB\n"},
		{"longer is sent as is", "0", "web.container", "[Container]\n", map[string]any{"name": "web.container", "content": "[Container]\nImage=a\n"}, "[Container]\nImage=a\n"},
		{"empty current file", "0", "web.container", "", map[string]any{"name": "web.container", "content": "[Container]\n"}, "[Container]\n"},
		{"named environment and escaped name", "b7e1", "web%20app.container", "[Container]\nImage=a\n", map[string]any{"environmentId": "b7e1", "name": "web app.container", "content": "[Container]\n"}, "[Container]\n" + strings.Repeat("\n", 8)},
		{"content that is not a string", "0", "web.container", "[Container]\nImage=a\n", map[string]any{"name": "web.container", "content": float64(7)}, float64(7)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := &updateServer{t: t, env: tt.env, name: tt.path, current: tt.current}
			res, err := runUpdate(t, u, tt.args)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if u.reads != 1 || u.updates != 1 {
				t.Fatalf("reads=%d updates=%d, want one of each", u.reads, u.updates)
			}
			if got := u.body["content"]; got != tt.want {
				t.Errorf("content sent = %q, want %q", got, tt.want)
			}
			if s, ok := tt.want.(string); ok && len(s) < len(tt.current) {
				t.Errorf("content sent is %d bytes, shorter than the current file's %d", len(s), len(tt.current))
			}
			if _, has := tt.args["extraFiles"]; has {
				checkExtraFilesUnchanged(t, u.body["extraFiles"])
			}
			if _, ok := res.Data["installedQuadlets"]; !ok {
				t.Errorf("result = %+v, want Arcane's install report", res)
			}
		})
	}
}

// checkExtraFilesUnchanged fails unless sent is the one extra file of the
// call, web.env with A=1, as the caller passed it.
func checkExtraFilesUnchanged(t *testing.T, sent any) {
	t.Helper()
	files, _ := sent.([]any)
	if len(files) != 1 {
		t.Fatalf("extraFiles sent = %v, want the one the call passed", sent)
	}
	file, ok := files[0].(map[string]any)
	if !ok || file["name"] != "web.env" || file["content"] != "A=1\n" {
		t.Errorf("extraFiles sent = %v, want them unchanged", sent)
	}
}

// The caller's arguments are not changed by the padding.
func TestUpdate_KeepsCallerArgs(t *testing.T) {
	u := &updateServer{t: t, env: "0", name: "web.container", current: "[Container]\nImage=a\n"}
	args := map[string]any{"name": "web.container", "content": "[Container]\n"}
	if _, err := runUpdate(t, u, args); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if args["content"] != "[Container]\n" {
		t.Errorf("args content = %q, want the caller's", args["content"])
	}
}

// padContent copies args only when it pads: content at least size bytes
// long, or not a string, comes back as args itself (a key written into
// the result shows in args), and shorter content in a copy.
func TestPadContent_CopiesOnlyWhenPadding(t *testing.T) {
	const content = "[Container]\n"
	cases := []struct {
		name     string
		content  any
		size     int
		wantSame bool
		want     any
	}{
		{name: "equal length", content: content, size: len(content), wantSame: true, want: content},
		{name: "longer", content: content, size: len(content) - 1, wantSame: true, want: content},
		{name: "not a string", content: 7, size: 20, wantSame: true, want: 7},
		{name: "shorter", content: content, size: len(content) + 2, wantSame: false, want: content + "\n\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"name": "web.container", "content": tc.content}
			got := podmanquadlet.PadContent(args, tc.size)
			if got["content"] != tc.want {
				t.Errorf("content = %q, want %q", got["content"], tc.want)
			}
			got["probe"] = true
			if _, same := args["probe"]; same != tc.wantSame {
				t.Errorf("result is args itself = %v, want %v", same, tc.wantSame)
			}
			if args["content"] != tc.content {
				t.Errorf("args content = %v, want the caller's %v", args["content"], tc.content)
			}
		})
	}
}

// update fails as the generic executor does, and sends nothing when the
// current file cannot be read: an update written over an unread file
// could keep the old tail.
func TestUpdate_Errors(t *testing.T) {
	t.Run("file read fails", func(t *testing.T) {
		u := &updateServer{t: t, env: "0", name: "web.container", failFile: true}
		_, err := runUpdate(t, u, map[string]any{"name": "web.container", "content": "[Container]\n"})
		if err == nil || !strings.Contains(err.Error(), "reading the current quadlet file") || !strings.Contains(err.Error(), "no such quadlet") {
			t.Fatalf("err = %v, want the read failure with Arcane's reason", err)
		}
		if u.updates != 0 {
			t.Error("the update was sent after the read failed")
		}
	})
	t.Run("update fails", func(t *testing.T) {
		u := &updateServer{t: t, env: "0", name: "web.container", current: "x", failUpdate: true}
		_, err := runUpdate(t, u, map[string]any{"name": "web.container", "content": "[Container]\n"})
		if err == nil || !strings.Contains(err.Error(), "Failed to update quadlet: boom") {
			t.Fatalf("err = %v, want Arcane's 500", err)
		}
	})
	t.Run("environment list refused", func(t *testing.T) {
		u := &updateServer{t: t, env: "0", name: "web.container"}
		_, err := runUpdate(t, u, map[string]any{"environmentId": "0,b7e1", "name": "web.container", "content": "[Container]\n"})
		if err == nil || !strings.Contains(err.Error(), "a comma lists several") {
			t.Fatalf("err = %v, want the environment list refusal", err)
		}
		if u.reads+u.updates != 0 {
			t.Error("a request was sent for a refused environment list")
		}
	})
	t.Run("transport error", func(t *testing.T) {
		c, err := arcane.New(arcane.Options{BaseURL: netfixture.DeadEndpoint(t), APIKey: "k"})
		if err != nil {
			t.Fatal(err)
		}
		_, runErr := catalogSpec(t, podmanquadlet.ActionUpdate).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"name": "web.container", "content": "[Container]\n"})
		if runErr == nil || !strings.Contains(runErr.Error(), "reading the current quadlet file") {
			t.Fatalf("err = %v, want the connection failure on the read", runErr)
		}
	})
}
