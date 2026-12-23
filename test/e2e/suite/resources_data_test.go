// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// readResource reads uri through the scenario's session; a JSON content is
// decoded, a protocol error is returned for the caller to check.
func (t *T) readResource(uri string) (map[string]any, *mcp.ReadResourceResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.ctx, callTimeout)
	defer cancel()
	res, err := t.caller.Session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return nil, nil, err
	}
	if len(res.Contents) != 1 || res.Contents[0].URI != uri {
		t.Fatalf("%s: contents %+v", uri, res.Contents)
	}
	if res.Contents[0].MIMEType != resources.JSONType {
		return nil, res, nil
	}
	var out map[string]any
	if err = json.Unmarshal([]byte(res.Contents[0].Text), &out); err != nil {
		t.Fatalf("%s is not JSON: %v", uri, err)
	}
	return out, res, nil
}

// mustRead reads a JSON resource that must exist.
func (t *T) mustRead(uri string) map[string]any {
	t.Helper()
	data, _, err := t.readResource(uri)
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	return data
}

// resourceNotFound is the JSON-RPC code of a missing resource (SEP-2164).
const resourceNotFound = jsonrpc.CodeInvalidParams

// TestResources_Data reads every data resource on a local and a direct
// agent environment, on every surface: each one returns what its action
// returns (a list resource the whole list), an object Arcane does not know
// is a resource-not-found error, and a guide reads as Markdown.
func TestResources_Data(t *testing.T) {
	for _, env := range []Env{Local, Agent} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, resourcesData)
		})
	}
}

func resourcesData(t *T) {
	pullTestImage(t)
	ctrID, ctrName := coreHelper(t, "res-ctr", nil)
	projName := t.Name("res-proj")
	proj := projCreate(t, projName, "services:\n  app:\n    image: "+testImage+"\n    command: [\"sleep\", \"3600\"]\n", "", nil, nil)
	projID := Str(proj, "id")
	env := "arcane://environment/" + t.EnvID()

	if FindItem(Items(t.mustRead("arcane://environments")), "id", t.EnvID()) == nil {
		t.Fatalf("arcane://environments does not list %s", t.EnvID())
	}
	if got := t.mustRead(env); Str(got, "id") != t.EnvID() {
		t.Fatalf("%s = %v", env, coreJSON(got))
	}
	if got := t.mustRead("arcane://version"); Str(got, "currentVersion") == "" {
		t.Fatalf("arcane://version = %v", coreJSON(got))
	}

	containers := t.mustRead(env + "/containers")
	if FindItem(Items(containers), "id", ctrID) == nil {
		t.Fatalf("%s/containers does not list %s", env, ctrID)
	}
	// limit=-1: the resource holds every container the action counts.
	if total := coreNum(containers, "pagination.totalItems"); total != float64(len(Items(containers))) {
		t.Fatalf("%s/containers has %d items of %v", env, len(Items(containers)), total)
	}
	viaAction := t.Must("container.get", map[string]any{"containerId": ctrID})
	for _, ref := range []string{ctrID, ctrName} {
		got := t.mustRead(env + "/container/" + ref)
		if Str(got, "id") != Str(viaAction, "id") || Str(got, "name") != Str(viaAction, "name") {
			t.Fatalf("%s/container/%s = %v, container.get = %v", env, ref, coreJSON(got), coreJSON(viaAction))
		}
		checkContainerRedacted(t, got, viaAction)
	}

	if FindItem(Items(t.mustRead(env+"/projects")), "id", projID) == nil {
		t.Fatalf("%s/projects does not list %s", env, projID)
	}
	if got := t.mustRead(env + "/project/" + projID); Str(got, "name") != projName {
		t.Fatalf("%s/project/%s = %v", env, projID, coreJSON(got))
	}

	found := false
	for _, img := range Items(t.mustRead(env + "/images")) {
		tags, _ := img["repoTags"].([]any)
		found = found || slices.Contains(tags, any(testImage))
	}
	if !found {
		t.Fatalf("%s/images does not list %s", env, testImage)
	}

	for _, uri := range []string{env + "/container/mcpe2e-no-such-container", env + "/project/mcpe2e-no-such-project", "arcane://environment/mcpe2e-no-such-env"} {
		_, _, err := t.readResource(uri)
		if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != resourceNotFound {
			t.Fatalf("%s: err = %v, want code %d", uri, err, resourceNotFound)
		}
	}

	_, guide, err := t.readResource(resources.Guides[0].URI())
	if err != nil || guide.Contents[0].MIMEType != resources.MarkdownType || !strings.HasPrefix(guide.Contents[0].Text, "# ") {
		t.Fatalf("guide = %+v, %v", guide, err)
	}
}

// checkContainerRedacted checks that the container resource hides what
// container.get returns in full (D25): the command line and the label values
// are markers, the redacted positions are listed, and the tool call still
// has the real values.
func checkContainerRedacted(t *T, got, viaAction map[string]any) {
	t.Helper()
	mark := resources.Marker("container.get")
	cfg, _ := got["config"].(map[string]any)
	labels, _ := got["labels"].(map[string]any)
	if cfg["cmd"] != mark || labels["arcane-mcp-e2e"] != mark {
		t.Fatalf("container resource not redacted: config %v, labels %v", coreJSON(cfg), coreJSON(labels))
	}
	note, _ := got[resources.RedactedKey].(map[string]any)
	paths, _ := note["paths"].([]any)
	if note["fullValue"] != "container.get" || !slices.Contains(paths, any("/config/cmd")) || !slices.Contains(paths, any("/labels/*")) {
		t.Fatalf("%s = %v", resources.RedactedKey, coreJSON(note))
	}
	if Str(viaAction, "labels.arcane-mcp-e2e") != runID {
		t.Fatalf("container.get lost the label value: %v", coreJSON(viaAction["labels"]))
	}
}

// TestResources_CatalogOptions checks that resources follow the catalog:
// read-only mode keeps them (they are reads), and an excluded action takes
// its resource with it.
func TestResources_CatalogOptions(t *testing.T) {
	t.Run("read-only", func(t *testing.T) {
		EachSurfaceWith(t, Options{Catalog: &actioncatalog.Options{ReadOnly: true}}, func(t *T) {
			if got := t.mustRead("arcane://environment/" + t.EnvID() + "/containers"); got["items"] == nil {
				t.Fatalf("containers in read-only mode = %v", coreJSON(got))
			}
		})
	})
	t.Run("excluded", func(t *testing.T) {
		EachSurfaceWith(t, Options{Catalog: &actioncatalog.Options{Exclude: []string{"container.list"}}}, func(t *T) {
			uri := "arcane://environment/" + t.EnvID() + "/containers"
			_, _, err := t.readResource(uri)
			if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != resourceNotFound {
				t.Fatalf("%s with container.list excluded: err = %v", uri, err)
			}
			if got := t.mustRead("arcane://environments"); got["items"] == nil {
				t.Fatalf("arcane://environments = %v", coreJSON(got))
			}
		})
	})
}
