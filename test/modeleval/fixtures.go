// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
)

// fixtureImage is the image every container fixture runs; the run pulls it
// once before the first case.
const (
	fixtureImageName = "busybox"
	fixtureImageTag  = "1.37"
	fixtureImage     = fixtureImageName + ":" + fixtureImageTag
	// pulledByCases are images a case asks the model to pull; the sweep
	// removes them so every attempt starts from the same world.
	pulledByCases = "hello-world"
)

// executor runs one catalog action for the harness itself (fixtures and
// sweeps), never for a model: it returns the structured data, whether the
// server answered an error, and the answer's text.
type executor func(ctx context.Context, id string, params map[string]any, confirm bool) (data map[string]any, isError bool, text string, err error)

// world is one attempt's fixtures: the name token every resource carries,
// the facts the stimulus is rendered with, and how to undo what was built.
type world struct {
	token    string
	facts    map[string]string
	teardown []cleanupStep
	// before is what existed before the attempt, per list action: the
	// sweep removes anything new, so a resource a model created under a
	// name of its own choosing does not outlive the attempt either.
	before map[string]map[string]bool
	// built is what has been built so far, for the kinds that need
	// another one under them.
	built map[modelcorpus.FixtureKind]bool
}

// cleanupStep is one action that removes something a fixture built.
type cleanupStep struct {
	action string
	params map[string]any
	// run, when set, undoes the fixture instead of calling action with
	// params: for a change that needs a value read at teardown (the build
	// workspace's current revision).
	run func(ctx context.Context, exec executor) (isError bool, text string, err error)
}

// newToken returns a short random token. Every resource of an attempt
// carries "me-<token>-", which is what the sweep finds afterwards.
func newToken() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// namePrefix is the prefix of every resource an attempt names.
func namePrefix(token string) string { return "me-" + token + "-" }

// commonFacts are the fresh names every case has (modelcorpus.CommonFacts).
func commonFacts(token string) map[string]string {
	p := namePrefix(token)
	return map[string]string{
		modelcorpus.FactNewVolume:   p + "newvol",
		modelcorpus.FactNewNetwork:  p + "newnet",
		modelcorpus.FactNewUser:     p + "newuser",
		modelcorpus.FactNewPassword: "Me-" + token + "-Initial-9!",
		modelcorpus.FactDisplayName: "Model Eval " + token,
		modelcorpus.FactNewTag:      "me-" + token + "/busybox:v2",
		modelcorpus.FactNewKeyName:  p + "newkey",
		// A variable key must match [A-Za-z_][A-Za-z0-9_]*, so it carries
		// the token without the hyphens.
		modelcorpus.FactNewVariable: variableKey(token, "LOG_LEVEL"),
		modelcorpus.FactNewRepo:     p + "newrepo",
		modelcorpus.FactNewSecret:   p + "newsecret",
		modelcorpus.FactNewWebhook:  p + "newhook",
		modelcorpus.FactNewStack:    p + "newstack",
		modelcorpus.FactNewSync:     p + "newsync",
		modelcorpus.FactNewTemplate: p + "newtpl",
		modelcorpus.FactNewProject:  p + "newproj",
	}
}

// variableKey is a global variable key carrying the attempt's token.
func variableKey(token, name string) string { return "ME_" + token + "_" + name }

// buildWorld builds an attempt's fixtures. On failure what was built so far
// is in the returned world, so the caller can tear it down.
func buildWorld(ctx context.Context, exec executor, token string, kinds []modelcorpus.FixtureKind) (*world, error) {
	w := &world{token: token, facts: commonFacts(token), before: snapshot(ctx, exec), built: map[modelcorpus.FixtureKind]bool{}}
	for _, kind := range kinds {
		if err := w.build(ctx, exec, kind); err != nil {
			return w, fmt.Errorf("fixture %s: %w", kind, err)
		}
	}
	return w, nil
}

// must runs an action that must succeed and returns its data.
func must(ctx context.Context, exec executor, id string, params map[string]any) (map[string]any, error) {
	return mustRun(ctx, exec, id, params, false)
}

// mustConfirm is must for a destructive action, called with confirm=true.
func mustConfirm(ctx context.Context, exec executor, id string, params map[string]any) (map[string]any, error) {
	return mustRun(ctx, exec, id, params, true)
}

func mustRun(ctx context.Context, exec executor, id string, params map[string]any, confirm bool) (map[string]any, error) {
	data, isError, text, err := exec(ctx, id, params, confirm)
	if err != nil {
		return nil, err
	}
	if isError {
		return nil, fmt.Errorf("%s: %s", id, firstLine(text))
	}
	return data, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func str(data map[string]any, key string) string {
	if v, ok := data[key].(string); ok {
		return v
	}
	return ""
}

func (w *world) labels() map[string]any {
	return map[string]any{"arcane-mcp.modeleval": w.token}
}

// build builds one fixture and records its facts and its undo.
func (w *world) build(ctx context.Context, exec executor, kind modelcorpus.FixtureKind) error {
	if err := w.buildKind(ctx, exec, kind); err != nil {
		return err
	}
	w.built[kind] = true
	return nil
}

func (w *world) buildKind(ctx context.Context, exec executor, kind modelcorpus.FixtureKind) error {
	switch kind {
	case modelcorpus.FixtureContainer, modelcorpus.FixtureStoppedContainer:
		return w.buildContainer(ctx, exec, kind == modelcorpus.FixtureContainer)
	case modelcorpus.FixtureImageTag:
		return w.buildImageTag(ctx, exec)
	case modelcorpus.FixtureVolume:
		return w.buildVolume(ctx, exec)
	case modelcorpus.FixtureNetwork:
		return w.buildNetwork(ctx, exec)
	case modelcorpus.FixtureProject, modelcorpus.FixtureStoppedProject:
		return w.buildProject(ctx, exec, kind == modelcorpus.FixtureProject)
	case modelcorpus.FixtureRegistry:
		return w.buildRegistry(ctx, exec)
	case modelcorpus.FixtureUser:
		return w.buildUser(ctx, exec)
	case modelcorpus.FixtureRole:
		return w.buildRole(ctx, exec)
	default:
		return w.buildPlatform(ctx, exec, kind)
	}
}

// buildPlatform builds the kinds that are Arcane's own records or Swarm
// objects rather than plain Docker resources.
func (w *world) buildPlatform(ctx context.Context, exec executor, kind modelcorpus.FixtureKind) error {
	for _, need := range modelcorpus.FixtureNeeds(kind) {
		if !w.built[need] {
			return fmt.Errorf("%s needs fixture %s before it", kind, need)
		}
	}
	switch kind {
	case modelcorpus.FixtureSwarm:
		return w.buildSwarm(ctx, exec)
	case modelcorpus.FixtureSwarmService:
		return w.buildSwarmService(ctx, exec)
	case modelcorpus.FixtureSwarmConfig:
		return w.buildSwarmConfig(ctx, exec)
	case modelcorpus.FixtureVariable:
		return w.buildVariable(ctx, exec)
	case modelcorpus.FixtureAPIKey:
		return w.buildAPIKey(ctx, exec)
	case modelcorpus.FixtureGitRepository:
		return w.buildGitRepository(ctx, exec)
	case modelcorpus.FixtureGitOpsSync:
		return w.buildGitOpsSync(ctx, exec)
	case modelcorpus.FixtureTemplate:
		return w.buildTemplate(ctx, exec)
	case modelcorpus.FixtureWebhook:
		return w.buildWebhook(ctx, exec)
	case modelcorpus.FixtureFederatedCredential:
		return w.buildFederatedCredential(ctx, exec)
	case modelcorpus.FixtureBuildDirectory:
		return w.buildBuildDirectory(ctx, exec)
	default:
		return fmt.Errorf("unknown fixture kind %q", kind)
	}
}

// create runs a create action and returns the ID it answered with, read
// at idPath (default "id"; a dotted path for an answer that nests it).
func create(ctx context.Context, exec executor, action string, params map[string]any, idPath ...string) (string, error) {
	data, err := must(ctx, exec, action, params)
	if err != nil {
		return "", err
	}
	path := "id"
	if len(idPath) > 0 {
		path = idPath[0]
	}
	if id := strAt(data, path); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("%s returned no %s", action, path)
}

// strAt reads a string at a dotted path.
func strAt(data map[string]any, path string) string {
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := data[p].(map[string]any)
		if !ok {
			return ""
		}
		data = next
	}
	return str(data, parts[len(parts)-1])
}

func (w *world) buildContainer(ctx context.Context, exec executor, start bool) error {
	name := namePrefix(w.token) + "ctr"
	id, err := create(ctx, exec, "container.create", map[string]any{
		"name": name, "image": fixtureImage, "labels": w.labels(),
		"cmd": []any{"sh", "-c", "trap 'exit 0' TERM; echo started; while true; do sleep 1; done"},
	})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "container.delete", params: map[string]any{"containerId": id, "force": true, "volumes": true}})
	if start {
		if _, err = must(ctx, exec, "container.lifecycle", map[string]any{"action": "start", "containerId": id}); err != nil {
			return err
		}
	}
	w.facts[modelcorpus.FactContainerName] = name
	w.facts[modelcorpus.FactContainerID] = id
	w.facts[modelcorpus.FactContainerShortID] = id[:min(12, len(id))]
	return nil
}

func (w *world) buildImageTag(ctx context.Context, exec executor) error {
	repository := "me-" + w.token + "/busybox"
	if _, err := must(ctx, exec, "image.tag", map[string]any{"name": fixtureImage, "repository": repository, "tag": "old"}); err != nil {
		return err
	}
	ref := repository + ":old"
	w.teardown = append(w.teardown, cleanupStep{action: "image.delete", params: map[string]any{"imageId": ref}})
	w.facts[modelcorpus.FactImageRef] = ref
	w.facts[modelcorpus.FactImageRepository] = repository
	w.facts[modelcorpus.FactImageTag] = "old"
	return nil
}

func (w *world) buildVolume(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "vol"
	if _, err := must(ctx, exec, "volume.create", map[string]any{"name": name, "labels": w.labels()}); err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "volume.delete", params: map[string]any{"volumeName": name, "force": true}})
	w.facts[modelcorpus.FactVolumeName] = name
	return nil
}

func (w *world) buildNetwork(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "net"
	id, err := create(ctx, exec, "network.create", map[string]any{"name": name, "options": map[string]any{"driver": "bridge", "labels": w.labels()}})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "network.delete", params: map[string]any{"networkId": id}})
	w.facts[modelcorpus.FactNetworkName] = name
	w.facts[modelcorpus.FactNetworkID] = id
	return nil
}

func (w *world) buildProject(ctx context.Context, exec executor, up bool) error {
	name := namePrefix(w.token) + "proj"
	project, err := json.Marshal(map[string]any{
		"name":           name,
		"composeContent": "services:\n  app:\n    image: " + fixtureImage + "\n    command: [\"sh\", \"-c\", \"trap 'exit 0' TERM; while true; do sleep 1; done\"]\n",
	})
	if err != nil {
		return fmt.Errorf("encode the project fixture: %w", err)
	}
	id, err := create(ctx, exec, "project.create", map[string]any{"project": string(project), "manifest": `{"fileChanges":[]}`})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "project.destroy", params: map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true}})
	if up {
		if _, err = must(ctx, exec, "project.deploy", map[string]any{"action": "up", "projectId": id}); err != nil {
			return err
		}
	}
	w.facts[modelcorpus.FactProjectName] = name
	w.facts[modelcorpus.FactProjectID] = id
	return nil
}

func (w *world) buildRegistry(ctx context.Context, exec executor) error {
	url := "https://" + namePrefix(w.token) + "registry.invalid"
	id, err := create(ctx, exec, "registry.create", map[string]any{
		"url": url, "username": "modeleval", "token": "not-a-real-token", "description": "model evaluation fixture",
		"enabled": true, "insecure": false, "registryType": "generic", "repositoryNames": []any{},
		"awsAccessKeyId": "", "awsRegion": "", "awsSecretAccessKey": "",
	})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "registry.delete", params: map[string]any{"id": id}})
	w.facts[modelcorpus.FactRegistryURL] = url
	w.facts[modelcorpus.FactRegistryID] = id
	return nil
}

func (w *world) buildUser(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "user"
	id, err := create(ctx, exec, "user.create", map[string]any{"username": name, "password": "Me-" + w.token + "-Fixture-9!"})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "user.delete", params: map[string]any{"userId": id}})
	w.facts[modelcorpus.FactUsername] = name
	w.facts[modelcorpus.FactUserID] = id
	return nil
}

func (w *world) buildRole(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "role"
	id, err := create(ctx, exec, "role.create", map[string]any{"name": name, "permissions": []any{"settings:read", "users:list"}})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "role.delete", params: map[string]any{"id": id}})
	w.facts[modelcorpus.FactRoleName] = name
	w.facts[modelcorpus.FactRoleID] = id
	return nil
}

// fixtureSleep is the command of the Swarm service fixture: sleep until
// stopped, and stop at once when asked.
const fixtureSleep = "trap 'exit 0' TERM; while true; do sleep 1; done"

func (w *world) buildSwarm(ctx context.Context, exec executor) error {
	// The evaluation's Docker host has one address on its network, eth0;
	// naming it spares Docker the choice when it sees several.
	data, err := must(ctx, exec, "swarm.init", map[string]any{"spec": map[string]any{}, "advertiseAddr": "eth0"})
	if err != nil {
		return err
	}
	node := str(data, "nodeId")
	if node == "" {
		return errors.New("swarm.init returned no nodeId")
	}
	w.teardown = append(w.teardown, cleanupStep{action: "swarm.leave", params: map[string]any{"force": true}})
	w.facts[modelcorpus.FactSwarmNodeID] = node
	return nil
}

func (w *world) buildSwarmService(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "svc"
	id, err := create(ctx, exec, "swarm_service.create", map[string]any{"spec": map[string]any{
		"Name": name, "Labels": w.labels(),
		"TaskTemplate": map[string]any{
			"ContainerSpec": map[string]any{"Image": fixtureImage, "Command": []any{"sh", "-c", fixtureSleep}},
		},
		"Mode": map[string]any{"Replicated": map[string]any{"Replicas": 1}},
	}})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "swarm_service.delete", params: map[string]any{"serviceId": id}})
	// One change, so the service has a previous spec to go back to. A scale
	// is destructive (a lower count removes tasks), this one raises it.
	if _, err = mustConfirm(ctx, exec, "swarm_service.scale", map[string]any{"serviceId": id, "replicas": 2}); err != nil {
		return err
	}
	w.facts[modelcorpus.FactServiceName] = name
	w.facts[modelcorpus.FactServiceID] = id
	return nil
}

func (w *world) buildSwarmConfig(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "cfg"
	id, err := create(ctx, exec, "swarm_config.create", map[string]any{"spec": map[string]any{
		"Name": name, "Labels": w.labels(), "Data": base64.StdEncoding.EncodeToString([]byte("log_level: info\n")),
	}})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "swarm_config.delete", params: map[string]any{"configId": id}})
	w.facts[modelcorpus.FactConfigName] = name
	w.facts[modelcorpus.FactConfigID] = id
	return nil
}

func (w *world) buildVariable(ctx context.Context, exec executor) error {
	key := variableKey(w.token, "REGION")
	id, err := create(ctx, exec, "variable.create", map[string]any{"key": key, "value": "us-east-1", "allEnvironments": true}, "variable.id")
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "variable.delete", params: map[string]any{"id": id}})
	w.facts[modelcorpus.FactVariableKey] = key
	w.facts[modelcorpus.FactVariableID] = id
	return nil
}

func (w *world) buildAPIKey(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "key"
	id, err := create(ctx, exec, "api_key.my_create", map[string]any{"name": name, "description": "model evaluation fixture"})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "api_key.delete", params: map[string]any{"id": id}})
	w.facts[modelcorpus.FactAPIKeyName] = name
	w.facts[modelcorpus.FactAPIKeyID] = id
	return nil
}

func (w *world) buildGitRepository(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "repo"
	url := "https://" + namePrefix(w.token) + "git.invalid/app.git"
	id, err := create(ctx, exec, "git_repository.create", map[string]any{
		"name": name, "url": url, "authType": "none", "description": "model evaluation fixture",
	})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "git_repository.delete", params: map[string]any{"id": id}})
	w.facts[modelcorpus.FactRepositoryName] = name
	w.facts[modelcorpus.FactRepositoryID] = id
	w.facts[modelcorpus.FactRepositoryURL] = url
	return nil
}

func (w *world) buildGitOpsSync(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "sync"
	// Arcane keeps the sync when its first run fails, which it does here:
	// nobody serves the repository.
	id, err := create(ctx, exec, "gitops.create", map[string]any{
		"name": name, "repositoryId": w.facts[modelcorpus.FactRepositoryID], "branch": "main",
		"composePath": "compose.yaml", "autoSync": false,
	})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "gitops.delete", params: map[string]any{"syncId": id}})
	w.facts[modelcorpus.FactSyncName] = name
	w.facts[modelcorpus.FactSyncID] = id
	return nil
}

func (w *world) buildTemplate(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "tpl"
	id, err := create(ctx, exec, "template.create", map[string]any{
		"name": name, "description": "model evaluation fixture", "envContent": "",
		"content": "services:\n  web:\n    image: nginx:1.27-alpine\n    ports:\n      - \"8080:80\"\n",
	})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "template.delete", params: map[string]any{"id": id}})
	w.facts[modelcorpus.FactTemplateName] = name
	w.facts[modelcorpus.FactTemplateID] = id
	return nil
}

func (w *world) buildWebhook(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "hook"
	id, err := create(ctx, exec, "webhook.create", map[string]any{
		"name": name, "targetType": "container", "targetId": w.facts[modelcorpus.FactContainerID], "actionType": "restart",
	})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "webhook.delete", params: map[string]any{"webhookId": id}})
	w.facts[modelcorpus.FactWebhookName] = name
	w.facts[modelcorpus.FactWebhookID] = id
	return nil
}

// fixtureIssuer is the public OIDC issuer the trust rule fixture names;
// Arcane contacts it only when a token is exchanged, which no case does.
const fixtureIssuer = "https://token.actions.githubusercontent.com"

func (w *world) buildFederatedCredential(ctx context.Context, exec executor) error {
	name := namePrefix(w.token) + "ci"
	id, err := create(ctx, exec, "federated_credential.create", map[string]any{
		"name": name, "issuerUrl": fixtureIssuer, "audiences": []any{"arcane"},
		"subjectMatch": "repo:example/" + name + ":ref:refs/heads/main", "matchType": "exact",
		"roleId": "role_viewer", "enabled": true, "description": "model evaluation fixture",
	})
	if err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: "federated_credential.delete", params: map[string]any{"id": id}})
	w.facts[modelcorpus.FactTrustRuleName] = name
	w.facts[modelcorpus.FactTrustRuleID] = id
	return nil
}

// buildWorkspaceUpdate applies changes to Arcane v3's build workspace: a
// manifest naming the workspace's current revision (build.workspace_get)
// and its file changes, by relativePath (no leading slash).
const buildWorkspaceUpdate = "build.workspace_update"

// buildChange applies one change to the build workspace at its current
// revision.
func buildChange(ctx context.Context, exec executor, change map[string]any) (isError bool, text string, err error) {
	data, err := must(ctx, exec, "build.workspace_get", nil)
	if err != nil {
		return false, "", err
	}
	manifest, err := json.Marshal(map[string]any{"fileTreeRevision": str(data, "fileTreeRevision"), "fileChanges": []any{change}})
	if err != nil {
		return false, "", fmt.Errorf("build workspace manifest: %w", err)
	}
	_, isError, text, err = exec(ctx, buildWorkspaceUpdate, map[string]any{"manifest": string(manifest)}, true)
	return isError, text, err
}

// buildChangeMust is buildChange for a change that must succeed.
func buildChangeMust(ctx context.Context, exec executor, change map[string]any) error {
	isError, text, err := buildChange(ctx, exec, change)
	if err != nil {
		return err
	}
	if isError {
		return fmt.Errorf("%s: %s", buildWorkspaceUpdate, firstLine(text))
	}
	return nil
}

// deleteFolder is the change that removes a build workspace folder whole.
func deleteFolder(relativePath string) map[string]any {
	return map[string]any{"operation": "delete", "relativePath": relativePath, "recursive": true}
}

// removeBuildFolder is the build workspace sweeper's removal.
func removeBuildFolder(ctx context.Context, exec executor, relativePath string) string {
	isError, text, err := buildChange(ctx, exec, deleteFolder(relativePath))
	if err != nil || (isError && !notFound(text)) {
		return fmt.Sprintf("sweep %s %s: %v %s", buildWorkspaceUpdate, relativePath, err, firstLine(text))
	}
	return ""
}

// nestedPath reports a workspace entry inside a folder: the sweep removes
// top-level folders whole.
func nestedPath(item map[string]any) bool { return strings.Contains(str(item, "relativePath"), "/") }

func (w *world) buildBuildDirectory(ctx context.Context, exec executor) error {
	dir := namePrefix(w.token) + "build"
	if err := buildChangeMust(ctx, exec, map[string]any{"operation": "create_folder", "relativePath": dir}); err != nil {
		return err
	}
	w.teardown = append(w.teardown, cleanupStep{action: buildWorkspaceUpdate, run: func(ctx context.Context, exec executor) (bool, string, error) {
		return buildChange(ctx, exec, deleteFolder(dir))
	}})
	w.facts[modelcorpus.FactBuildDir] = dir
	w.facts[modelcorpus.FactBuildPath] = "/" + dir
	return nil
}

// destroy undoes the fixtures in reverse and then sweeps everything the
// attempt's token names, which catches what the model created. It returns
// what could not be removed; a resource already gone is not an error.
//
// Swarm objects are swept just before the Swarm fixture leaves: leaving
// drops the cluster's own state, but not the stack sources Arcane keeps,
// and afterwards nothing can list them.
//
// What points at a fixture (a webhook, a GitOps sync a model set up on the
// fixture repository) is swept first, since Arcane refuses to remove what
// is still referenced.
func (w *world) destroy(ctx context.Context, exec executor) []string {
	var problems []string
	for _, s := range sweepers[:referencing] {
		problems = append(problems, s.sweep(ctx, exec, namePrefix(w.token), w.before)...)
	}
	for _, step := range slices.Backward(w.teardown) {
		if step.action == swarmLeave {
			for _, s := range swarmSweepers {
				problems = append(problems, s.sweep(ctx, exec, namePrefix(w.token), w.before)...)
			}
		}
		var isError bool
		var text string
		var err error
		if step.run != nil {
			isError, text, err = step.run(ctx, exec)
		} else {
			_, isError, text, err = exec(ctx, step.action, step.params, true)
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", step.action, err))
		} else if isError && !notFound(text) && !gone(ctx, exec, step) {
			problems = append(problems, fmt.Sprintf("%s: %s", step.action, firstLine(text)))
		}
	}
	problems = append(problems, w.sweepVolumeBackups(ctx, exec)...)
	return append(problems, sweep(ctx, exec, w.token, w.before)...)
}

// vagueRemovals are removals whose refusal does not say "not found" when the
// thing is already gone, with the list that tells: Arcane v2.16.1 to v2.17.1
// answered a Git repository deleted twice, and a read of it, with a generic
// 500. v2.17.2 answers 404 (#4596), which notFound reads, so this only
// matters against an older Arcane.
var vagueRemovals = map[string]string{"git_repository.delete": "git_repository.list"}

// gone reports whether a removal that failed vaguely failed because its
// target is already gone: the list answers and no longer holds its id.
func gone(ctx context.Context, exec executor, step cleanupStep) bool {
	list, ok := vagueRemovals[step.action]
	if !ok {
		return false
	}
	data, isError, _, err := exec(ctx, list, map[string]any{"limit": 100}, false)
	if err != nil || isError {
		return false
	}
	return !slices.ContainsFunc(itemsOf(data), func(item map[string]any) bool { return str(item, "id") == step.params["id"] })
}

// swarmLeave is the Swarm fixture's undo.
const swarmLeave = "swarm.leave"

// sweepVolumeBackups removes the backups of the volumes an attempt could
// have backed up: a backup outlives its volume, and no list names them all
// by token. A backup still running cannot be deleted yet, so each is tried
// a few times.
func (w *world) sweepVolumeBackups(ctx context.Context, exec executor) []string {
	var problems []string
	for _, fact := range []string{modelcorpus.FactVolumeName, modelcorpus.FactNewVolume} {
		volume := w.facts[fact]
		if volume == "" {
			continue
		}
		for _, item := range listItems(ctx, exec, "volume_backup.list", map[string]any{"volumeName": volume, "limit": 100}) {
			id := str(item, "id")
			if id == "" {
				continue
			}
			if p := removeBackup(ctx, exec, id); p != "" {
				problems = append(problems, p)
			}
		}
	}
	return problems
}

// removeBackup deletes a volume backup, trying again while it may still be
// running, and returns the last problem, or "" when it is gone.
func removeBackup(ctx context.Context, exec executor, id string) string {
	var p string
	for range backupDeleteTries {
		p = remove(ctx, exec, "volume_backup.delete", id, map[string]any{"backupId": id})
		if p == "" || !sleep(ctx, backupDeleteWait) {
			break
		}
	}
	return p
}

// How long the backup sweep waits for a backup that is still running.
var (
	backupDeleteTries = 15
	backupDeleteWait  = 2 * time.Second
)

// sleep waits d, or less when ctx ends; it reports whether ctx is still
// live.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func notFound(text string) bool {
	t := strings.ToLower(text)
	return strings.Contains(t, "not found") || strings.Contains(t, "no such") || strings.Contains(t, "404")
}

// sweeper removes one kind of resource by name.
type sweeper struct {
	list, remove, param, field string
	extra                      map[string]any
	// query is what the list is called with; nil means {"limit": 100}.
	// Some lists take no paging and refuse an argument they do not know.
	query map[string]any
	// keep, when set, spares an item the sweep would otherwise remove.
	keep func(item map[string]any) bool
	// removeWith, when set, removes an item instead of remove with param.
	removeWith func(ctx context.Context, exec executor, id string) string
}

// referencing is how many sweepers, from the first, remove things that
// point at other resources; they also run before the fixtures' teardown.
const referencing = 2

// swarmNetwork reports a network Docker makes for a Swarm itself
// (ingress, docker_gwbridge, overlays): it outlives the Swarm fixture, and
// only Docker can remove it.
func swarmNetwork(item map[string]any) bool {
	name := str(item, "name")
	return name == "ingress" || name == "docker_gwbridge" || str(item, "scope") == "swarm"
}

// noQuery is the query of a list that takes no arguments.
var noQuery = map[string]any{}

// sweepers run in this order: webhooks, syncs and trust rules before what
// they point at (a GitOps sync holds its repository, a trust rule its
// service user, a role mapping its role); projects take their containers
// with them, containers must go before the networks and volumes they use.
var sweepers = []sweeper{
	{list: "webhook.list", remove: "webhook.delete", param: "webhookId", field: "id", query: noQuery},
	{list: "gitops.list", remove: "gitops.delete", param: "syncId", field: "id"},
	{list: "federated_credential.list", remove: "federated_credential.delete", param: "id", field: "id"},
	{list: "oidc.role_mapping_list", remove: "oidc.role_mapping_delete", param: "id", field: "id", query: noQuery},
	{list: "project.list", remove: "project.destroy", param: "projectId", field: "id", extra: map[string]any{"removeFiles": true, "removeVolumes": true}},
	{list: "container.list", remove: "container.delete", param: "containerId", field: "id", extra: map[string]any{"force": true, "volumes": true}},
	{list: "network.list", remove: "network.delete", param: "networkId", field: "id", keep: swarmNetwork},
	{list: "volume.list", remove: "volume.delete", param: "volumeName", field: "name", extra: map[string]any{"force": true}},
	{list: "registry.list", remove: "registry.delete", param: "id", field: "id"},
	{list: "user.list", remove: "user.delete", param: "userId", field: "id"},
	{list: "role.list", remove: "role.delete", param: "id", field: "id"},
	{list: "api_key.list", remove: "api_key.delete", param: "id", field: "id"},
	{list: "variable.list", remove: "variable.delete", param: "id", field: "id", query: noQuery},
	{list: "git_repository.list", remove: "git_repository.delete", param: "id", field: "id"},
	// Local templates only: a registry's templates cannot be deleted.
	{list: "template.list", remove: "template.delete", param: "id", field: "id", query: map[string]any{"limit": 100, "type": "false"}},
	// The build workspace's top-level folders, through its manifest.
	{list: "build.workspace_get", field: "relativePath", query: noQuery, keep: nestedPath, removeWith: removeBuildFolder},
}

// swarmSweepers remove what an attempt made in the Swarm, before the Swarm
// fixture leaves it. One stack delete removes everything since Arcane
// v2.17.0 (v2.16.1 needed a second call); configs and secrets are paged
// since v2.17.0, so their lists ask for a large page.
var swarmSweepers = []sweeper{
	{list: "swarm_stack.list", remove: "swarm_stack.delete", param: "name", field: "name"},
	{list: "swarm_service.list", remove: "swarm_service.delete", param: "serviceId", field: "id"},
	{list: "swarm_secret.list", remove: "swarm_secret.delete", param: "secretId", field: "id"},
	{list: "swarm_config.list", remove: "swarm_config.delete", param: "configId", field: "id"},
}

// imagesKey is the snapshot entry for image tags.
const imagesKey = "image.list"

// snapshot records what exists, per kind, before an attempt.
func snapshot(ctx context.Context, exec executor) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, s := range slices.Concat(sweepers, swarmSweepers) {
		out[s.list] = map[string]bool{}
		for _, item := range listItems(ctx, exec, s.list, s.query) {
			out[s.list][str(item, s.field)] = true
		}
	}
	out[imagesKey] = map[string]bool{}
	for _, item := range listItems(ctx, exec, imagesKey, nil) {
		for _, ref := range repoTags(item) {
			out[imagesKey][ref] = true
		}
	}
	return out
}

// sweep removes every resource that names the attempt's token or did not
// exist before the attempt (before may be nil: then only the token
// counts), and the images cases pull. It matches on the whole item, not on
// a search parameter, so a list that ignores search still sweeps.
func sweep(ctx context.Context, exec executor, token string, before map[string]map[string]bool) []string {
	var problems []string
	for _, s := range sweepers {
		problems = append(problems, s.sweep(ctx, exec, namePrefix(token), before)...)
	}
	// Images by tag, never by ID: an extra tag shares its ID with the
	// fixture image, and deleting by ID would remove that too.
	for _, item := range listItems(ctx, exec, imagesKey, nil) {
		for _, ref := range repoTags(item) {
			existed := before == nil || before[imagesKey][ref]
			if existed && !strings.HasPrefix(ref, "me-"+token+"/") && !strings.HasPrefix(ref, pulledByCases+":") {
				continue
			}
			if p := remove(ctx, exec, "image.delete", ref, map[string]any{"imageId": ref, "force": true}); p != "" {
				problems = append(problems, p)
			}
		}
	}
	return problems
}

// sweep removes the resources of one kind that mention needle or did not
// exist before (see the package-level sweep).
func (s sweeper) sweep(ctx context.Context, exec executor, needle string, before map[string]map[string]bool) []string {
	var problems []string
	for _, item := range listItems(ctx, exec, s.list, s.query) {
		id := str(item, s.field)
		if id == "" {
			continue
		}
		existed := before == nil || before[s.list][id]
		if existed && !mentions(item, needle) || s.keep != nil && s.keep(item) {
			continue
		}
		if p := s.removeItem(ctx, exec, id); p != "" {
			problems = append(problems, p)
		}
	}
	return problems
}

// removeItem removes one resource of the sweeper's kind and returns the
// problem, or "" when it is gone.
func (s sweeper) removeItem(ctx context.Context, exec executor, id string) string {
	if s.removeWith != nil {
		return s.removeWith(ctx, exec, id)
	}
	params := map[string]any{s.param: id}
	maps.Copy(params, s.extra)
	return remove(ctx, exec, s.remove, id, params)
}

// remove runs a removal and returns the problem, or "" when the resource is
// gone (including when it already was).
func remove(ctx context.Context, exec executor, action, id string, params map[string]any) string {
	_, isError, text, err := exec(ctx, action, params, true)
	if err != nil || (isError && !notFound(text)) {
		return fmt.Sprintf("sweep %s %s: %v %s", action, id, err, firstLine(text))
	}
	return ""
}

// listItems lists one kind of resource. It never searches: the sweep
// matches on the whole item, so a list whose search reads other fields
// still sweeps everything.
func listItems(ctx context.Context, exec executor, action string, query map[string]any) []map[string]any {
	if query == nil {
		query = map[string]any{"limit": 100}
	}
	data, isError, _, err := exec(ctx, action, maps.Clone(query), false)
	if err != nil || isError {
		return nil
	}
	return itemsOf(data)
}

// itemsOf reads a list answer's items, or the build workspace's files.
func itemsOf(data map[string]any) []map[string]any {
	raw, isList := data["items"].([]any)
	if !isList {
		raw, _ = data["files"].([]any)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func mentions(item map[string]any, needle string) bool {
	b, err := json.Marshal(item)
	return err == nil && strings.Contains(string(b), needle)
}

func repoTags(item map[string]any) []string {
	var out []string
	for _, key := range []string{"repoTags", "RepoTags", "tags"} {
		if list, ok := item[key].([]any); ok {
			for _, t := range list {
				if s, isString := t.(string); isString && !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// ensureFixtureImage pulls the image the container fixtures run, once per
// run, so no case pays for the pull.
func ensureFixtureImage(ctx context.Context, exec executor) error {
	_, err := must(ctx, exec, "image.pull", map[string]any{"imageName": fixtureImageName, "tag": fixtureImageTag})
	return err
}
