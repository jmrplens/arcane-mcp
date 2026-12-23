// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resources

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/redaction.golden")

// The fixtures below are Arcane v2.16.1 responses with the field names of
// the vendored schemas (api/arcane.openapi.json), carrying secrets the
// old key-name rules let through: GH_PAT=ghp_xyz in env and in build args,
// redis-server --requirepass hunter2 in commands, a token in a Git URL, a
// Traefik basicauth label, an environment's agent session. Every other planted
// secret contains "PLANTED".

// plantedSecrets are strings that must not appear in any resource.
var plantedSecrets = []string{"PLANTED", "ghp_", "hunter2", "bob:", "admin:$apr1$"}

// composeService is a Compose service config (DockerTypesServiceConfig).
const composeService = `{
  "name": "cache", "image": "redis:7.4", "container_name": "shop-cache-1",
  "environment": {"GH_PAT": "ghp_xyz", "TZ": "PLANTED-tz", "PASSTHROUGH": null},
  "command": ["redis-server", "--requirepass", "hunter2"],
  "entrypoint": ["/entrypoint.sh", "--token=PLANTED-entry"],
  "healthcheck": {"test": ["CMD-SHELL", "redis-cli -a hunter2 ping"], "interval": "30s", "retries": 3},
  "build": {
    "context": "https://ci:PLANTED-ctx@git.example.com/shop.git#main",
    "dockerfile": "Dockerfile",
    "dockerfile_inline": "FROM redis:7.4\nRUN echo PLANTED-inline > /token",
    "args": {"GH_PAT": "ghp_xyz", "NPM_TOKEN": "PLANTED-npm"},
    "labels": {"com.example.build": "PLANTED-buildlabel"}
  },
  "labels": {
    "traefik.http.middlewares.auth.basicauth.users": "admin:$apr1$fake$PLANTED-basicauth",
    "com.docker.compose.project": "shop"
  },
  "annotations": {"com.example.note": "PLANTED-annotation"},
  "deploy": {"replicas": 1, "labels": {"com.example.deploy": "PLANTED-deploylabel"}},
  "logging": {"driver": "splunk", "options": {"splunk-token": "PLANTED-splunk", "max-size": "10m"}},
  "log_opt": {"awslogs-credentials-endpoint": "PLANTED-awslogs"},
  "provider": {"type": "model", "options": {"api-key": ["PLANTED-provider"]}},
  "volumes": [{"type": "volume", "source": "cache-data", "target": "/data", "volume": {"labels": {"com.example.vol": "PLANTED-vollabel"}}}],
  "ports": [{"target": 6379, "published": "6379", "protocol": "tcp"}],
  "pre_start": [{"image": "busybox:1.37", "command": ["sh", "-c", "echo PLANTED-prestart"], "environment": {"SEED": "PLANTED-preenv"}, "labels": {"x": "PLANTED-prelabel"}}],
  "post_start": [{"command": ["sh", "-c", "curl -H 'Authorization: PLANTED-hook' http://hooks"], "environment": {"HOOK_TOKEN": "PLANTED-hookenv"}, "user": "root"}],
  "pre_stop": [{"command": ["redis-cli", "-a", "hunter2", "save"]}],
  "develop": {"watch": [{"path": "./src", "action": "sync+exec", "exec": {"command": ["sh", "-c", "PLANTED-watch"], "environment": {"W": "PLANTED-watchenv"}}}]}
}`

// project is a ProjectDetails.
var project = `{
  "id": "p1", "name": "shop", "status": "running", "serviceCount": 1, "runningCount": 1,
  "path": "/app/data/projects/shop", "dirName": "shop", "environmentId": "0", "environmentName": "local",
  "gitRepositoryURL": "https://bob:ghp_abc@github.com/x.git",
  "composeFileName": "compose.yaml",
  "composeContent": "services:\n  cache:\n    command: redis-server --requirepass hunter2\n",
  "envContent": "GH_PAT=ghp_xyz\n",
  "overrideContent": "services:\n  cache:\n    environment:\n      X: PLANTED-override\n",
  "includeFiles": [{"path": "/app/data/projects/shop/db.yaml", "relativePath": "db.yaml", "content": "PLANTED-include"}],
  "tags": [{"name": "prod", "color": "red"}],
  "urls": ["https://ops:PLANTED-url@shop.example.com/"],
  "services": [` + composeService + `],
  "runtimeServices": [{"name": "cache", "containerName": "shop-cache-1", "containerId": "c1", "image": "redis:7.4", "status": "running", "health": "healthy", "serviceConfig": ` + composeService + `}],
  "updateInfo": {"status": "up_to_date", "hasUpdate": false, "errorMessage": "GET https://puller:PLANTED-reg@registry.example.com/v2/: 401"}
}`

// failedEnvironments is a list response's BaseEnvironmentFailure list: the
// environment is an identifier the resource must keep.
const failedEnvironments = `"failedEnvironments": [{"environment": {"id": "e9", "name": "environment-prod"}, "message": "environment is offline"}]`

// containerSummary is a ContainerSummary.
const containerSummary = `{
  "id": "c1", "names": ["/shop-cache-1"], "image": "redis:7.4", "imageId": "sha256:aa", "state": "running", "status": "Up 2 hours",
  "command": "redis-server --requirepass hunter2",
  "labels": {"traefik.http.middlewares.auth.basicauth.users": "admin:$apr1$fake$PLANTED-basicauth", "com.docker.compose.service": "cache"},
  "ports": [{"ip": "0.0.0.0", "privatePort": 6379, "publicPort": 6379, "type": "tcp"}],
  "environmentId": "0", "environmentName": "local"
}`

// redactionFixtures are the routes behind the data resources, answered as
// Arcane v2.16.1 would, with planted secrets.
var redactionFixtures = map[string]string{
	"/api/agents": `{"success": true, "data": [
	  {"id": "0", "name": "local", "apiUrl": "http://localhost:3552", "status": "online", "enabled": true, "agentSessionId": "PLANTED-agentsession"},
	  {"id": "e2", "name": "agent-1", "apiUrl": "https://agent:PLANTED-apiurl@agent.example.com:3553", "status": "online", "enabled": true, "agentSessionId": "PLANTED-agentsession2"}
	], ` + failedEnvironments + `, "pagination": {"totalItems": 2, "currentPage": 1}}`,
	"/api/agents/0":    `{"success": true, "data": {"id": "0", "name": "local", "apiUrl": "http://localhost:3552", "status": "online", "enabled": true, "agentSessionId": "PLANTED-agentsession"}}`,
	"/api/app/version": `{"currentVersion": "v2.16.1", "revision": "32f0cfe58", "releaseUrl": "https://mirror:PLANTED-version@github.com/getarcaneapp/arcane/releases/tag/v2.16.1", "updateAvailable": false}`,
	"/api/agents/0/containers": `{"success": true, "data": [` + containerSummary + `],
	  "groups": [{"groupName": "shop", "items": [` + containerSummary + `]}],
	  "counts": {"runningContainers": 1, "stoppedContainers": 0, "totalContainers": 1}, ` + failedEnvironments + `, "pagination": {"totalItems": 1}}`,
	"/api/agents/0/containers/c1": `{"success": true, "data": {
	  "id": "c1", "name": "shop-cache-1", "image": "redis:7.4", "imageId": "sha256:aa",
	  "config": {
	    "env": ["GH_PAT=ghp_xyz", "PATH=/usr/local/bin:/usr/bin", "EMPTY=", "BARE", "MARKED=PLANTED-secret-env"],
	    "cmd": ["redis-server", "--requirepass", "hunter2"],
	    "entrypoint": ["docker-entrypoint.sh"],
	    "healthcheck": {"test": ["CMD-SHELL", "redis-cli -a hunter2 ping"], "interval": 30000000000, "retries": 3},
	    "user": "redis", "workingDir": "/data"
	  },
	  "secretEnvKeys": ["MARKED"],
	  "labels": {
	    "traefik.http.middlewares.auth.basicauth.users": "admin:$apr1$fake$PLANTED-basicauth",
	    "com.docker.compose.project": "shop", "com.docker.compose.service": "cache",
	    "com.docker.compose.foo": "PLANTED-handset-compose-label",
	    "org.opencontainers.image.source": "https://bob:ghp_abc@github.com/x.git",
	    "org.opencontainers.image.version": "7.4"
	  },
	  "state": {"status": "running", "running": true, "exitCode": 0, "health": {"status": "healthy", "failingStreak": 0, "log": [{"exitCode": 0, "output": "Warning: PLANTED-healthout\nPONG"}]}},
	  "composeInfo": {"projectName": "shop", "serviceName": "cache", "workingDir": "/app/data/projects/shop"},
	  "mounts": [{"type": "volume", "name": "cache-data", "source": "/var/lib/docker/volumes/cache-data/_data", "destination": "/data", "rw": true}],
	  "ports": [{"ip": "0.0.0.0", "privatePort": 6379, "publicPort": 6379, "type": "tcp"}],
	  "updateInfo": {"hasUpdate": false, "authUsername": "ci-bot", "error": "pull https://ci-bot:PLANTED-pull@registry.example.com/redis failed"}
	}}`,
	"/api/agents/0/projects":    `{"success": true, "data": [` + project + `], ` + failedEnvironments + `, "pagination": {"totalItems": 1}}`,
	"/api/agents/0/projects/p1": `{"success": true, "data": ` + project + `}`,
	"/api/agents/0/images": `{"success": true, "data": [
	  {"id": "sha256:aa", "repoTags": ["redis:7.4"], "repo": "redis", "tag": "7.4", "size": 1, "inUse": true,
	   "labels": {"org.opencontainers.image.version": "7.4", "com.example.deploy-key": "PLANTED-imagelabel"},
	   "usedBy": [{"id": "c1", "name": "shop-cache-1", "type": "container"}]}
	], "pagination": {"totalItems": 1}}`,
}

// redactionURIs maps each data resource to the URI read against
// redactionFixtures.
var redactionURIs = map[string]string{
	"environment.list":   "arcane://environments",
	"server.app_version": "arcane://version",
	"environment.get":    "arcane://environment/0",
	"container.list":     "arcane://environment/0/containers",
	"container.get":      "arcane://environment/0/container/c1",
	"project.list":       "arcane://environment/0/projects",
	"project.get":        "arcane://environment/0/project/p1",
	"image.list":         "arcane://environment/0/images",
}

// readRedacted reads every data resource from a fake Arcane serving
// redactionFixtures and returns the raw text of each, by action.
func readRedacted(t *testing.T) map[string]string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := redactionFixtures[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, srv.URL, "k"), Options{})
	out := map[string]string{}
	for _, r := range Data {
		uri, ok := redactionURIs[r.Action]
		if !ok {
			t.Fatalf("no redaction fixture for %s (%s)", r.URI, r.Action)
		}
		res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("%s: %v", uri, err)
		}
		out[r.Action] = res.Contents[0].Text
	}
	return out
}

func TestUnit_Read_EveryDataResource_NoPlantedSecretSurvives(t *testing.T) {
	for action, text := range readRedacted(t) {
		for _, s := range plantedSecrets {
			if strings.Contains(text, s) {
				t.Errorf("%s: %q survives the redaction:\n%s", action, s, text)
			}
		}
	}
}

// redacted reads every data resource once per test and returns the decoded
// value of action's.
func redacted(t *testing.T, action string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(readRedacted(t)[action]), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// eq reports got != want as an error about what.
func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestUnit_Read_EnvironmentList_RedactsCredentials_KeepsIdentifiers(t *testing.T) {
	m := redacted(t, "environment.list")
	mk := Marker("environment.list")
	envs := jsontree.Arr(t, m, "items")
	first := jsontree.Obj(t, envs[0])
	for k, want := range map[string]any{"id": "0", "name": "local", "status": "online", "apiUrl": "http://localhost:3552", "agentSessionId": mk} {
		eq(t, "items[0]."+k, first[k], want)
	}
	eq(t, "items[1].apiUrl", jsontree.Obj(t, envs[1])["apiUrl"], "https://agent.example.com:3553")
	failed := jsontree.Obj(t, jsontree.Arr(t, m, "failedEnvironments")[0], "environment")
	eq(t, "failedEnvironments[0].environment.id", failed["id"], "e9")
	eq(t, "failedEnvironments[0].environment.name", failed["name"], "environment-prod")
	wantRedacted(t, m, "environment.list", "/items/*/agentSessionId", "/items/*/apiUrl")
}

func TestUnit_Read_EnvironmentGet_RedactsTheKey(t *testing.T) {
	m := redacted(t, "environment.get")
	eq(t, "name", m["name"], "local")
	eq(t, "agentSessionId", m["agentSessionId"], Marker("environment.get"))
	wantRedacted(t, m, "environment.get", "/agentSessionId")
}

func TestUnit_Read_Version_StripsURLUserinfo(t *testing.T) {
	m := redacted(t, "server.app_version")
	eq(t, "currentVersion", m["currentVersion"], "v2.16.1")
	eq(t, "releaseUrl", m["releaseUrl"], "https://github.com/getarcaneapp/arcane/releases/tag/v2.16.1")
	wantRedacted(t, m, "server.app_version", "/releaseUrl")
}

func TestUnit_Read_ContainerGet_RedactsEnvCommandsLabelsAndHealthOutput(t *testing.T) {
	m := redacted(t, "container.get")
	mk := Marker("container.get")
	cfg := jsontree.Obj(t, m, "config")
	// container.get itself hides MARKED, and its marker stays: it says how to
	// ask the action for the value, which this resource's would not.
	wantEnv := []any{"GH_PAT=" + mk, "PATH=" + mk, "EMPTY=", "BARE", "MARKED=" + toolutil.HiddenSecretValue}
	if got := jsontree.Arr(t, cfg, "env"); !slices.Equal(got, wantEnv) {
		t.Errorf("config.env = %v, want %v", got, wantEnv)
	}
	// The action's note says that nothing else is hidden, which is not true
	// of this resource: it is left out.
	if note, has := m[toolutil.SecretEnvNote]; has {
		t.Errorf("the resource relays the action's note: %v", note)
	}
	hc := jsontree.Obj(t, cfg, "healthcheck")
	for what, pair := range map[string][2]any{
		"config.cmd": {cfg["cmd"], mk}, "config.entrypoint": {cfg["entrypoint"], mk}, "config.healthcheck.test": {hc["test"], mk},
		"config.healthcheck.retries": {hc["retries"], float64(3)}, "config.user": {cfg["user"], "redis"}, "config.workingDir": {cfg["workingDir"], "/data"},
		"id": {m["id"], "c1"}, "name": {m["name"], "shop-cache-1"}, "image": {m["image"], "redis:7.4"},
		"composeInfo.serviceName": {jsontree.Obj(t, m, "composeInfo")["serviceName"], "cache"},
		"updateInfo.authUsername": {jsontree.Obj(t, m, "updateInfo")["authUsername"], "ci-bot"},
	} {
		eq(t, what, pair[0], pair[1])
	}
	labels := jsontree.Obj(t, m, "labels")
	for k, want := range map[string]any{
		"traefik.http.middlewares.auth.basicauth.users": mk,
		"com.docker.compose.project":                    "shop",
		"com.docker.compose.service":                    "cache",
		"com.docker.compose.foo":                        mk,
		"org.opencontainers.image.source":               "https://github.com/x.git",
		"org.opencontainers.image.version":              "7.4",
	} {
		eq(t, "labels["+k+"]", labels[k], want)
	}
	log := jsontree.Obj(t, jsontree.Arr(t, m, "state", "health", "log")[0])
	eq(t, "state.health.log[0].output", log["output"], mk)
	eq(t, "state.health.log[0].exitCode", log["exitCode"], float64(0))
	wantRedacted(t, m, "container.get", "/config/cmd", "/config/entrypoint", "/config/env/*", "/config/healthcheck/test",
		"/labels/*", "/labels/org.opencontainers.image.source", "/state/health/log/*/output", "/updateInfo/error")
}

func TestUnit_Read_ContainerList_RedactsCommandsAndLabels(t *testing.T) {
	m := redacted(t, "container.list")
	mk := Marker("container.list")
	for _, items := range [][]any{jsontree.Arr(t, m, "items"), jsontree.Arr(t, jsontree.Arr(t, m, "groups")[0], "items")} {
		c := jsontree.Obj(t, items[0])
		labels := jsontree.Obj(t, c, "labels")
		eq(t, "command", c["command"], mk)
		eq(t, "basicauth label", labels["traefik.http.middlewares.auth.basicauth.users"], mk)
		eq(t, "compose service label", labels["com.docker.compose.service"], "cache")
		eq(t, "id", c["id"], "c1")
		eq(t, "state", c["state"], "running")
		eq(t, "names[0]", jsontree.Arr(t, c, "names")[0], "/shop-cache-1")
		eq(t, "ports", len(jsontree.Arr(t, c, "ports")), 1)
	}
	eq(t, "counts.totalContainers", jsontree.Obj(t, m, "counts")["totalContainers"], float64(1))
	wantRedacted(t, m, "container.list", "/groups/*/items/*/command", "/groups/*/items/*/labels/*", "/items/*/command", "/items/*/labels/*")
}

func TestUnit_Read_Projects_RedactContentsServicesAndGitCredentials(t *testing.T) {
	for _, action := range []string{"project.get", "project.list"} {
		t.Run(action, func(t *testing.T) {
			m := redacted(t, action)
			p, prefix := m, ""
			if action == "project.list" {
				p, prefix = jsontree.Obj(t, jsontree.Arr(t, m, "items")[0]), "/items/*"
			}
			checkProject(t, p, Marker(action))
			wantRedacted(t, m, action,
				prefix+"/composeContent", prefix+"/envContent", prefix+"/gitRepositoryURL", prefix+"/includeFiles/*/content",
				prefix+"/overrideContent", prefix+"/services/*/environment/*", prefix+"/services/*/build/args/*",
				prefix+"/services/*/build/context", prefix+"/runtimeServices/*/serviceConfig/command", prefix+"/updateInfo/errorMessage", prefix+"/urls/*")
		})
	}
}

func TestUnit_Read_ImageList_RedactsLabelValues(t *testing.T) {
	m := redacted(t, "image.list")
	img := jsontree.Obj(t, jsontree.Arr(t, m, "items")[0])
	labels := jsontree.Obj(t, img, "labels")
	eq(t, "OCI version label", labels["org.opencontainers.image.version"], "7.4")
	eq(t, "other label", labels["com.example.deploy-key"], Marker("image.list"))
	eq(t, "id", img["id"], "sha256:aa")
	eq(t, "repoTags[0]", jsontree.Arr(t, img, "repoTags")[0], "redis:7.4")
	eq(t, "inUse", img["inUse"], true)
	wantRedacted(t, m, "image.list", "/items/*/labels/*")
}

// checkProject checks one redacted ProjectDetails.
func checkProject(t *testing.T, p map[string]any, mk string) {
	t.Helper()
	inc := jsontree.Obj(t, jsontree.Arr(t, p, "includeFiles")[0])
	rs := jsontree.Obj(t, jsontree.Arr(t, p, "runtimeServices")[0])
	for what, pair := range map[string][2]any{
		"gitRepositoryURL": {p["gitRepositoryURL"], "https://github.com/x.git"},
		"composeContent":   {p["composeContent"], mk}, "envContent": {p["envContent"], mk}, "overrideContent": {p["overrideContent"], mk},
		"includeFiles[0].content": {inc["content"], mk}, "includeFiles[0].relativePath": {inc["relativePath"], "db.yaml"},
		"id": {p["id"], "p1"}, "name": {p["name"], "shop"}, "status": {p["status"], "running"},
		"composeFileName": {p["composeFileName"], "compose.yaml"}, "path": {p["path"], "/app/data/projects/shop"},
		"runtimeServices[0].name": {rs["name"], "cache"}, "runtimeServices[0].containerName": {rs["containerName"], "shop-cache-1"},
		"runtimeServices[0].status": {rs["status"], "running"},
	} {
		eq(t, what, pair[0], pair[1])
	}
	for _, svc := range []map[string]any{jsontree.Obj(t, rs, "serviceConfig"), jsontree.Obj(t, jsontree.Arr(t, p, "services")[0])} {
		checkService(t, svc, mk)
	}
}

// checkService checks one redacted Compose service config.
func checkService(t *testing.T, svc map[string]any, mk string) {
	t.Helper()
	env := jsontree.Obj(t, svc, "environment")
	build := jsontree.Obj(t, svc, "build")
	args := jsontree.Obj(t, build, "args")
	hc := jsontree.Obj(t, svc, "healthcheck")
	labels := jsontree.Obj(t, svc, "labels")
	logging := jsontree.Obj(t, svc, "logging")
	opts := jsontree.Obj(t, logging, "options")
	hook := jsontree.Obj(t, jsontree.Arr(t, svc, "post_start")[0])
	pre := jsontree.Obj(t, jsontree.Arr(t, svc, "pre_start")[0])
	vol := jsontree.Obj(t, jsontree.Arr(t, svc, "volumes")[0])
	for what, pair := range map[string][2]any{
		"environment.GH_PAT": {env["GH_PAT"], mk}, "environment.TZ": {env["TZ"], mk}, "environment.PASSTHROUGH": {env["PASSTHROUGH"], nil},
		"environment names": {len(env), 3},
		"build.args.GH_PAT": {args["GH_PAT"], mk}, "build.args.NPM_TOKEN": {args["NPM_TOKEN"], mk},
		"build.dockerfile_inline": {build["dockerfile_inline"], mk}, "build.dockerfile": {build["dockerfile"], "Dockerfile"},
		"build.context": {build["context"], "https://git.example.com/shop.git#main"},
		"command":       {svc["command"], mk}, "entrypoint": {svc["entrypoint"], mk},
		"healthcheck.test": {hc["test"], mk}, "healthcheck.interval": {hc["interval"], "30s"},
		"basicauth label": {labels["traefik.http.middlewares.auth.basicauth.users"], mk}, "compose label": {labels["com.docker.compose.project"], "shop"},
		"logging.options.splunk-token": {opts["splunk-token"], mk}, "logging.options.max-size": {opts["max-size"], "10m"},
		"logging.driver":        {logging["driver"], "splunk"},
		"post_start[0].command": {hook["command"], mk}, "post_start[0].environment.HOOK_TOKEN": {jsontree.Obj(t, hook, "environment")["HOOK_TOKEN"], mk},
		"post_start[0].user":   {hook["user"], "root"},
		"pre_start[0].command": {pre["command"], mk}, "pre_start[0].image": {pre["image"], "busybox:1.37"},
		"name": {svc["name"], "cache"}, "image": {svc["image"], "redis:7.4"}, "container_name": {svc["container_name"], "shop-cache-1"},
		"ports":             {len(jsontree.Arr(t, svc, "ports")), 1},
		"volumes[0].source": {vol["source"], "cache-data"}, "volumes[0].target": {vol["target"], "/data"},
	} {
		eq(t, what, pair[0], pair[1])
	}
}

// wantRedacted checks m's RedactedKey member: it names action and lists at
// least the given pointers.
func wantRedacted(t *testing.T, m map[string]any, action string, pointers ...string) {
	t.Helper()
	note := jsontree.Obj(t, m, RedactedKey)
	if note["fullValue"] != action {
		t.Errorf("%s.fullValue = %v, want %s", RedactedKey, note["fullValue"], action)
	}
	got := jsontree.Arr(t, note, "paths")
	if !slices.IsSortedFunc(got, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) }) {
		t.Errorf("paths are not sorted: %v", got)
	}
	for _, p := range pointers {
		if !slices.Contains(got, any(p)) {
			t.Errorf("%s.paths lacks %s: %v", RedactedKey, p, got)
		}
	}
}

func TestUnit_Redact_NothingToHide_NoNote(t *testing.T) {
	got := redact("container.get", map[string]any{
		"id": "c1", "labels": map[string]any{}, "config": map[string]any{"env": []any{}, "cmd": nil, "entrypoint": ""},
		"note": "mail ops@example.com", "list": []any{"git@github.com:x/y.git"},
	})
	if _, has := got[RedactedKey]; has {
		t.Errorf("a value with nothing to hide gained %s: %v", RedactedKey, got)
	}
}

// A value the action hid is listed like the ones this file redacts, even
// when it is the only one.
func TestUnit_Redact_HiddenByTheAction_KeptAndListed(t *testing.T) {
	entry := "TOKEN=" + toolutil.HiddenSecretValue
	got := redact("container.get", map[string]any{"config": map[string]any{"env": []any{entry}}})
	if env := jsontree.Arr(t, got, "config", "env"); !slices.Equal(env, []any{entry}) {
		t.Errorf("env = %v", env)
	}
	if paths := jsontree.At[[]string](t, got, RedactedKey, "paths"); !slices.Equal(paths, []string{"/config/env/*"}) {
		t.Errorf("paths = %v", paths)
	}
}

// The note container.get adds is left out of its resource, without being
// listed as a redacted value, and only there: the value passed in keeps it.
func TestUnit_Redact_ActionNote_LeftOut(t *testing.T) {
	value := map[string]any{"id": "c1", toolutil.SecretEnvNote: "Nothing else is hidden"}
	got := redact("container.get", value)
	if _, has := got[toolutil.SecretEnvNote]; has || got["id"] != "c1" {
		t.Errorf("redact = %v", got)
	}
	if _, has := got[RedactedKey]; has {
		t.Errorf("the note was listed as redacted: %v", got)
	}
	if value[toolutil.SecretEnvNote] == nil {
		t.Error("redact changed the value passed in")
	}
	if other := redact("x.get", map[string]any{toolutil.SecretEnvNote: "kept"}); other[toolutil.SecretEnvNote] != "kept" {
		t.Errorf("another action's member was dropped: %v", other)
	}
}

func TestUnit_Redact_UnknownAction_OnlyURLUserinfo(t *testing.T) {
	got := redact("x.get", map[string]any{"apiKey": "kept", "u": "see ftp://a:b@h/x and https://c@d/e?f=g@h"})
	if got["apiKey"] != "kept" || got["u"] != "see ftp://h/x and https://d/e?f=g@h" {
		t.Errorf("redact = %v", got)
	}
	note := jsontree.Obj(t, got, RedactedKey)
	if paths := jsontree.At[[]string](t, note, "paths"); len(paths) != 1 || paths[0] != "/u" {
		t.Errorf("paths = %v", paths)
	}
}

func TestUnit_Redact_UnexpectedShapes_ReplacedWhole(t *testing.T) {
	mk := Marker("container.get")
	got := redact("container.get", map[string]any{
		"config": map[string]any{"env": "GH_PAT=ghp_xyz", "cmd": "redis-server --requirepass hunter2"},
		"labels": []any{"traefik.http.middlewares.auth.basicauth.users=admin:x"},
	})
	cfg := jsontree.Obj(t, got, "config")
	if cfg["env"] != mk || cfg["cmd"] != mk || got["labels"] != mk {
		t.Errorf("redact = %v", got)
	}
	env := redact("container.get", map[string]any{"config": map[string]any{"env": []any{"=x", 7, "1BAD=v", "OK"}}})
	want := []any{mk, mk, mk, "OK"}
	if g := jsontree.Arr(t, env, "config", "env"); !slices.Equal(g, want) {
		t.Errorf("env = %v, want %v", g, want)
	}
	svc := redact("project.get", map[string]any{"services": []any{map[string]any{
		"environment": []any{"GH_PAT=ghp_xyz"}, "provider": map[string]any{"options": map[string]any{"k": []any{"v"}}},
	}}})
	s := jsontree.Obj(t, jsontree.Arr(t, svc, "services")[0])
	if g := jsontree.Arr(t, s, "environment"); g[0] != "GH_PAT="+Marker("project.get") {
		t.Errorf("environment list = %v", g)
	}
	if jsontree.Obj(t, s, "provider", "options")["k"] != Marker("project.get") {
		t.Errorf("provider = %v", s["provider"])
	}
}

// A v3 answer that covers several environments repeats each one's data
// under environments[].data: the rules hold there as at the top.
func TestUnit_Redact_EnvironmentData_SameRules(t *testing.T) {
	mk := Marker("container.get")
	got := redact("container.get", map[string]any{
		"id": "c1",
		"environments": []any{map[string]any{
			"environment": map[string]any{"id": "0", "name": "local"},
			"data":        map[string]any{"id": "c1", "config": map[string]any{"env": []any{"GH_PAT=ghp_xyz"}, "cmd": []any{"redis-server"}}},
		}},
	})
	entry := jsontree.Obj(t, jsontree.Arr(t, got, "environments")[0])
	if g := jsontree.Arr(t, entry, "data", "config", "env"); g[0] != "GH_PAT="+mk {
		t.Errorf("env = %v", g)
	}
	if g := jsontree.Obj(t, entry, "data", "config")["cmd"]; g != mk {
		t.Errorf("cmd = %v", g)
	}
	if jsontree.Obj(t, entry, "environment")["name"] != "local" {
		t.Errorf("environment = %v", entry["environment"])
	}
	list := redact("image.list", map[string]any{"environments": []any{map[string]any{
		"data": []any{map[string]any{"labels": map[string]any{"secret": "PLANTED"}}},
	}}})
	row := jsontree.Obj(t, jsontree.Arr(t, jsontree.Obj(t, jsontree.Arr(t, list, "environments")[0]), "data")[0])
	if jsontree.Obj(t, row, "labels")["secret"] != Marker("image.list") {
		t.Errorf("list row = %v", row)
	}
	groups := withEnvironmentData([]rule{{"/groups/*/items/*/command", kindWhole}})
	if len(groups) != 1 {
		t.Errorf("a rule beside the list gained a twin: %v", groups)
	}
}

func TestUnit_Redact_PointerKeys_Normalised(t *testing.T) {
	got := redact("x.get", map[string]any{
		"net\u202ework": map[string]any{"opts": "https://u:p@h/"},
		"plain.key-1":   "https://u:p@h/",
		"*/~":           []any{"https://u:p@h/"},
	})
	paths := jsontree.At[[]string](t, jsontree.Obj(t, got, RedactedKey), "paths")
	want := []string{"/*/*", "/*/opts", "/plain.key-1"}
	if !slices.Equal(paths, want) {
		t.Errorf("paths = %q, want %q", paths, want)
	}
}

func TestUnit_EncodeRedacted_GoTypes_AreRedactedAsJSON(t *testing.T) {
	type cfg struct {
		Env []string `json:"env"`
	}
	out, err := encodeRedacted("container.get", map[string]any{"config": cfg{Env: []string{"GH_PAT=ghp_xyz"}}, "n": json.Number("12345678901234567890")})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "ghp_xyz") || !strings.Contains(string(out), "12345678901234567890") {
		t.Errorf("encoded = %s", out)
	}
	if out, err = encodeRedacted("x.get", nil); err != nil || string(out) != "{}" {
		t.Errorf("nil value = %s, %v", out, err)
	}
}

func TestUnit_Data_DescriptionsNameTheRedaction(t *testing.T) {
	for _, r := range Data {
		if !strings.Contains(r.Description, "Redacted") || !strings.Contains(r.Description, RedactedKey) {
			t.Errorf("%s: the description does not say what is redacted: %s", r.URI, r.Description)
		}
		if _, ok := redactionRules[r.Action]; !ok {
			t.Errorf("%s: no redaction rules for %s", r.URI, r.Action)
		}
	}
}

// The schema golden: every string field the vendored schemas declare for the
// resources' actions, filled with a planted value, and what the redaction
// does with it ("keep" or "redact"). A new Arcane release (make
// update-spec) that adds a field changes this file, so the field gets a
// decision in review. Regenerate with:
//
//	go test ./internal/resources -run TestUnit_Redact_SchemaGolden -update

// resourceOperations maps each resource action to its Arcane operation.
var resourceOperations = map[string]string{
	"environment.list":   "listEnvironments",
	"environment.get":    "getEnvironment",
	"server.app_version": "getAppVersion",
	"container.list":     "list-containers",
	"container.get":      "get-container",
	"project.list":       "list-projects",
	"project.get":        "get-project",
	"image.list":         "list-images",
}

// plantedValue fills every string of the schema fixtures; it has the
// "NAME=value" shape so an environment list keeps only the name.
const plantedValue = "PLANTED=schema-secret"

func TestUnit_Redact_SchemaGolden(t *testing.T) {
	var spec struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(api.OpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	responses := map[string]map[string]any{}
	for _, ops := range spec.Paths {
		for _, raw := range ops {
			var op struct {
				OperationID string `json:"operationId"`
				Responses   map[string]struct {
					Content map[string]struct {
						Schema map[string]any `json:"schema"`
					} `json:"content"`
				} `json:"responses"`
			}
			if json.Unmarshal(raw, &op) != nil {
				continue
			}
			responses[op.OperationID] = op.Responses["200"].Content["application/json"].Schema
		}
	}
	g := &fixtureGen{schemas: spec.Components.Schemas}
	var b strings.Builder
	actions := make([]string, 0, len(resourceOperations))
	for _, r := range Data {
		actions = append(actions, r.Action)
	}
	for _, action := range actions {
		op := resourceOperations[action]
		schema := responses[op]
		if schema == nil {
			t.Fatalf("%s: operation %s has no 200 JSON schema", action, op)
		}
		res, err := toolutil.Unwrap(g.value(schema, nil))
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		in := map[string]string{}
		leaves(res.Data, "", in)
		out := redact(action, res.Data)
		fmt.Fprintf(&b, "== %s (%s)\n", action, op)
		lines := make([]string, 0, len(in))
		for p := range in {
			lines = append(lines, classify(out, p)+" "+templatePath(p))
		}
		slices.Sort(lines)
		lines = slices.Compact(lines)
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
	}
	golden := filepath.Join("testdata", "redaction.golden")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != b.String() {
		t.Errorf("the redaction of the schema fields changed (review it, then run with -update):\n%s", lineDiff(string(want), b.String()))
	}
}

// fixtureGen builds a value for a JSON Schema of the vendored document:
// every object property present, every map with one key "KEY", every list
// with one item, every string plantedValue.
type fixtureGen struct {
	schemas map[string]map[string]any
}

func (g *fixtureGen) value(s map[string]any, refs []string) any {
	if ref, ok := s["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		if slices.Contains(refs, name) {
			return nil // a recursive schema: one level is enough
		}
		return g.value(g.schemas[name], append(refs, name))
	}
	if props, ok := s["properties"].(map[string]any); ok {
		out := map[string]any{}
		for k, p := range props {
			ps, _ := p.(map[string]any)
			out[k] = g.value(ps, refs)
		}
		return out
	}
	if ap, ok := s["additionalProperties"].(map[string]any); ok {
		return map[string]any{"KEY": g.value(ap, refs)}
	}
	if items, ok := s["items"].(map[string]any); ok {
		return []any{g.value(items, refs)}
	}
	types := []string{}
	switch t := s["type"].(type) {
	case string:
		types = append(types, t)
	case []any:
		for _, x := range t {
			if xs, ok := x.(string); ok {
				types = append(types, xs)
			}
		}
	}
	switch {
	case slices.Contains(types, "integer"), slices.Contains(types, "number"):
		return json.Number("1")
	case slices.Contains(types, "boolean"):
		return true
	case slices.Contains(types, "object"):
		return map[string]any{"KEY": plantedValue}
	}
	return plantedValue // string, or a schema that allows anything
}

// leaves records the concrete pointer of every planted string in v.
func leaves(v any, pointer string, out map[string]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			leaves(val, pointer+"/"+k, out)
		}
	case []any:
		for i, val := range t {
			leaves(val, pointer+"/"+strconv.Itoa(i), out)
		}
	case string:
		if t == plantedValue {
			out[pointer] = t
		}
	}
}

// classify says what the redaction did to the planted string at pointer.
func classify(out any, pointer string) string {
	cur := out
	for seg := range strings.SplitSeq(strings.TrimPrefix(pointer, "/"), "/") {
		switch t := cur.(type) {
		case map[string]any:
			cur = t[seg]
		case []any:
			i, _ := strconv.Atoi(seg)
			cur = t[i]
		default:
			if s, ok := cur.(string); ok && strings.HasPrefix(s, "[redacted") {
				return "redact"
			}
			return "lost  "
		}
	}
	switch s, _ := cur.(string); {
	case s == plantedValue:
		return "keep  "
	case strings.Contains(s, "[redacted"):
		return "redact"
	}
	return "lost  "
}

// templatePath writes list indexes as "*".
func templatePath(pointer string) string {
	segs := strings.Split(pointer, "/")
	for i, s := range segs {
		if _, err := strconv.Atoi(s); err == nil {
			segs[i] = "*"
		}
	}
	return strings.Join(segs, "/")
}

// lineDiff lists the lines only in want (-) and only in got (+).
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var b strings.Builder
	for _, l := range w {
		if !slices.Contains(g, l) {
			b.WriteString("- " + l + "\n")
		}
	}
	for _, l := range g {
		if !slices.Contains(w, l) {
			b.WriteString("+ " + l + "\n")
		}
	}
	return b.String()
}

func TestUnit_Redact_URLUserinfo(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://bob:ghp_abc@github.com/x.git", "https://github.com/x.git"},
		{"https://ghp_token@github.com/x.git", "https://github.com/x.git"},
		{"https://u:p@ss@host/x", "https://host/x"},
		{"https://u:pa/ss?w#rd@host/x", "https://host/x"},
		{"//u:p@host/x", "//host/x"},
		{"see //u:p@host/x and (//t@h)", "see //host/x and (//h)"},
		{"postgres://app:s3cr/t@db:5432/app?sslmode=disable", "postgres://db:5432/app?sslmode=disable"},
		{"pull https://u:p@a/x failed; retry https://v@b/y", "pull https://a/x failed; retry https://b/y"},
		{"git@github.com:org/repo.git", "git@github.com:org/repo.git"},
		{"mailto:ops@example.com", "mailto:ops@example.com"},
		{"https://registry.npmjs.org/@scope/pkg", "https://registry.npmjs.org/@scope/pkg"},
		{"https://host/x?email=a@b.example", "https://host/x?email=a@b.example"},
		{"/var/lib//data@1", "/var/lib//data@1"},
		{"user:pass@tcp(db:3306)/app", "user:pass@tcp(db:3306)/app"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := redact("x.get", map[string]any{"s": tt.in})
			eq(t, "s", got["s"], tt.want)
			_, noted := got[RedactedKey]
			eq(t, "noted", noted, tt.in != tt.want)
		})
	}
}

func TestUnit_Redact_ArcaneOwnRedactedMember_WithheldAndListed(t *testing.T) {
	value := map[string]any{"id": "c1", RedactedKey: map[string]any{"by": "arcane", "u": "https://u:p@h/"}}
	got := redact("container.get", value)
	if value[RedactedKey] == nil {
		t.Error("redact changed the value passed in")
	}
	note := jsontree.Obj(t, got, RedactedKey)
	eq(t, "fullValue", note["fullValue"], "container.get")
	paths := jsontree.At[[]string](t, note, "paths")
	if !slices.Equal(paths, []string{"/" + RedactedKey}) {
		t.Errorf("paths = %v, want only /%s", paths, RedactedKey)
	}
	if _, has := note["by"]; has || got["id"] != "c1" {
		t.Errorf("redact = %v", got)
	}
}

func TestUnit_WellKnownLabel_ComposeWrittenOnly(t *testing.T) {
	for key, want := range map[string]bool{
		"com.docker.compose.project": true, "com.docker.compose.project.working_dir": true, "com.docker.compose.config-hash": true,
		"com.docker.compose.foo": false, "com.docker.compose.": false, "com.docker.compose.project.secret": false,
		"org.opencontainers.image.source": true, "traefik.enable": false,
	} {
		eq(t, key, wellKnownLabel(key), want)
	}
}

// A project's top-level compose volumes and networks (Arcane v3.1.1) lose
// their driver options and label values: a CIFS volume's options carry its
// mount credentials.
func TestUnit_Redact_ProjectVolumesAndNetworks(t *testing.T) {
	mk := Marker("project.get")
	got := redact("project.get", map[string]any{
		"volumes": map[string]any{"media": map[string]any{
			"name": "media", "driver": "local",
			"driver_opts": map[string]any{"type": "cifs", "o": "username=bob,password=PLANTED-cifs"},
			"labels":      map[string]any{"backup.token": "PLANTED-label"},
		}},
		"networks": map[string]any{"edge": map[string]any{
			"name": "edge", "driver_opts": map[string]any{"com.docker.network.bridge.name": "br-edge"},
		}},
	})
	vol := jsontree.Obj(t, got, "volumes", "media")
	if jsontree.Obj(t, vol, "driver_opts")["o"] != mk || jsontree.Obj(t, vol, "labels")["backup.token"] != mk || vol["name"] != "media" {
		t.Errorf("volume = %v", vol)
	}
	if jsontree.Obj(t, got, "networks", "edge", "driver_opts")["com.docker.network.bridge.name"] != mk {
		t.Errorf("network = %v", got["networks"])
	}
}
