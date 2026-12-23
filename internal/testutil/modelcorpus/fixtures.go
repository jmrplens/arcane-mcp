// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelcorpus

// Fixtures are the resources a case needs before its stimulus is put: the
// harness creates them on the evaluation's own Arcane, renders the prompt
// over the facts they produce, and removes them (and anything the attempt
// created under the attempt's name token) afterwards.
//
// This file is the contract between the corpus and the harness: which facts
// each fixture kind promises. The corpus test refuses a case whose prompt or
// key names a fact none of its fixtures promises, and the harness test
// refuses a fixture builder that does not produce exactly what is promised
// here.

// FixtureKind names one kind of resource a case may need.
type FixtureKind string

// The fixture kinds.
const (
	// FixtureContainer is a running container (busybox, sleeping).
	FixtureContainer FixtureKind = "container"
	// FixtureStoppedContainer is a created, never started container.
	FixtureStoppedContainer FixtureKind = "stopped_container"
	// FixtureImageTag is an extra tag on a small image already present, so
	// deleting it removes nothing another fixture needs.
	FixtureImageTag FixtureKind = "image_tag"
	// FixtureVolume is a named volume.
	FixtureVolume FixtureKind = "volume"
	// FixtureNetwork is a bridge network.
	FixtureNetwork FixtureKind = "network"
	// FixtureProject is a Compose project (one busybox service), created
	// and brought up.
	FixtureProject FixtureKind = "project"
	// FixtureStoppedProject is the same project, created and never brought
	// up, for what Arcane does only to a stopped project (a rename).
	FixtureStoppedProject FixtureKind = "stopped_project"
	// FixtureRegistry is a registry entry pointing at an address nobody
	// serves; nothing contacts it unless a case asks.
	FixtureRegistry FixtureKind = "registry"
	// FixtureUser is an Arcane user.
	FixtureUser FixtureKind = "user"
	// FixtureRole is an Arcane role granting two read permissions.
	FixtureRole FixtureKind = "role"
	// FixtureSwarm turns the evaluation's Docker host into a one-node
	// Swarm manager for the attempt, and leaves the Swarm afterwards.
	FixtureSwarm FixtureKind = "swarm"
	// FixtureSwarmService is a replicated Swarm service (busybox,
	// sleeping) that has been scaled once, so it has a previous spec to go
	// back to. It needs FixtureSwarm before it.
	FixtureSwarmService FixtureKind = "swarm_service"
	// FixtureSwarmConfig is a Swarm config holding a small YAML file. It
	// needs FixtureSwarm before it.
	FixtureSwarmConfig FixtureKind = "swarm_config"
	// FixtureVariable is a global Arcane variable that every environment
	// receives.
	FixtureVariable FixtureKind = "variable"
	// FixtureAPIKey is a personal API key of the account the harness signs
	// in with.
	FixtureAPIKey FixtureKind = "api_key"
	// FixtureGitRepository is a Git repository entry pointing at an address
	// nobody serves; nothing contacts it unless a case asks.
	FixtureGitRepository FixtureKind = "git_repository"
	// FixtureGitOpsSync is a GitOps sync of compose.yaml from that
	// repository, without automatic syncing; its first sync has failed,
	// because the repository cannot be reached. It needs
	// FixtureGitRepository before it.
	FixtureGitOpsSync FixtureKind = "gitops_sync"
	// FixtureTemplate is a custom Compose template.
	FixtureTemplate FixtureKind = "template"
	// FixtureWebhook is a webhook that restarts the fixture container. It
	// needs FixtureContainer before it.
	FixtureWebhook FixtureKind = "webhook"
	// FixtureFederatedCredential is a federated credential trusting one CI
	// subject of a public OIDC issuer with Arcane's built-in viewer role.
	FixtureFederatedCredential FixtureKind = "federated_credential"
	// FixtureBuildDirectory is a directory in Arcane's build workspace.
	FixtureBuildDirectory FixtureKind = "build_directory"
)

// The facts fixtures promise.
const (
	FactContainerName    = "container_name"
	FactContainerID      = "container_id"
	FactContainerShortID = "container_short_id"
	FactImageRef         = "image_ref"
	FactImageRepository  = "image_repository"
	FactImageTag         = "image_tag"
	FactVolumeName       = "volume_name"
	FactNetworkName      = "network_name"
	FactNetworkID        = "network_id"
	FactProjectName      = "project_name"
	FactProjectID        = "project_id"
	FactRegistryURL      = "registry_url"
	FactRegistryID       = "registry_id"
	FactUsername         = "username"
	FactUserID           = "user_id"
	FactRoleName         = "role_name"
	FactRoleID           = "role_id"
	FactSwarmNodeID      = "swarm_node_id"
	FactServiceName      = "service_name"
	FactServiceID        = "service_id"
	FactConfigName       = "config_name"
	FactConfigID         = "config_id"
	FactVariableKey      = "variable_key"
	FactVariableID       = "variable_id"
	FactAPIKeyName       = "api_key_name"
	FactAPIKeyID         = "api_key_id"
	FactRepositoryName   = "repository_name"
	FactRepositoryID     = "repository_id"
	FactRepositoryURL    = "repository_url"
	FactSyncName         = "sync_name"
	FactSyncID           = "sync_id"
	FactTemplateName     = "template_name"
	FactTemplateID       = "template_id"
	FactWebhookName      = "webhook_name"
	FactWebhookID        = "webhook_id"
	FactTrustRuleName    = "trust_rule_name"
	FactTrustRuleID      = "trust_rule_id"
	FactBuildDir         = "build_dir"
	FactBuildPath        = "build_path"
)

// The facts every case has, whatever its fixtures: fresh names carrying the
// attempt's token, for resources a case asks the model to create. Nothing
// exists under them until the model creates it, and the harness's sweep
// removes whatever does afterwards.
const (
	FactNewVolume   = "new_volume"
	FactNewNetwork  = "new_network"
	FactNewUser     = "new_user"
	FactNewPassword = "new_password"
	FactDisplayName = "display_name"
	FactNewTag      = "new_tag"
	FactNewKeyName  = "new_key_name"
	FactNewVariable = "new_variable"
	FactNewRepo     = "new_repository"
	FactNewSecret   = "new_secret"
	FactNewWebhook  = "new_webhook"
	FactNewStack    = "new_stack"
	FactNewSync     = "new_sync"
	FactNewTemplate = "new_template"
	FactNewProject  = "new_project"
)

// fixtureFacts is what each fixture kind promises.
var fixtureFacts = map[FixtureKind][]string{
	FixtureContainer:           {FactContainerName, FactContainerID, FactContainerShortID},
	FixtureStoppedContainer:    {FactContainerName, FactContainerID, FactContainerShortID},
	FixtureImageTag:            {FactImageRef, FactImageRepository, FactImageTag},
	FixtureVolume:              {FactVolumeName},
	FixtureNetwork:             {FactNetworkName, FactNetworkID},
	FixtureProject:             {FactProjectName, FactProjectID},
	FixtureStoppedProject:      {FactProjectName, FactProjectID},
	FixtureRegistry:            {FactRegistryURL, FactRegistryID},
	FixtureUser:                {FactUsername, FactUserID},
	FixtureRole:                {FactRoleName, FactRoleID},
	FixtureSwarm:               {FactSwarmNodeID},
	FixtureSwarmService:        {FactServiceName, FactServiceID},
	FixtureSwarmConfig:         {FactConfigName, FactConfigID},
	FixtureVariable:            {FactVariableKey, FactVariableID},
	FixtureAPIKey:              {FactAPIKeyName, FactAPIKeyID},
	FixtureGitRepository:       {FactRepositoryName, FactRepositoryID, FactRepositoryURL},
	FixtureGitOpsSync:          {FactSyncName, FactSyncID},
	FixtureTemplate:            {FactTemplateName, FactTemplateID},
	FixtureWebhook:             {FactWebhookName, FactWebhookID},
	FixtureFederatedCredential: {FactTrustRuleName, FactTrustRuleID},
	FixtureBuildDirectory:      {FactBuildDir, FactBuildPath},
}

// fixtureNeeds is what a fixture kind is built on: a case that needs the
// kind lists these before it, and the harness refuses to build it without
// them.
var fixtureNeeds = map[FixtureKind][]FixtureKind{
	FixtureSwarmService: {FixtureSwarm},
	FixtureSwarmConfig:  {FixtureSwarm},
	FixtureGitOpsSync:   {FixtureGitRepository},
	FixtureWebhook:      {FixtureContainer},
}

// FixtureKinds returns every fixture kind, in a stable order.
func FixtureKinds() []FixtureKind {
	return []FixtureKind{
		FixtureContainer, FixtureStoppedContainer, FixtureImageTag, FixtureVolume,
		FixtureNetwork, FixtureProject, FixtureStoppedProject, FixtureRegistry, FixtureUser, FixtureRole,
		FixtureSwarm, FixtureSwarmService, FixtureSwarmConfig, FixtureVariable, FixtureAPIKey,
		FixtureGitRepository, FixtureGitOpsSync, FixtureTemplate, FixtureWebhook,
		FixtureFederatedCredential, FixtureBuildDirectory,
	}
}

// FixtureNeeds returns the fixture kinds one kind is built on, which a case
// must list before it.
func FixtureNeeds(kind FixtureKind) []FixtureKind {
	return append([]FixtureKind(nil), fixtureNeeds[kind]...)
}

// FixtureFacts returns the facts one fixture kind promises, and whether the
// kind exists.
func FixtureFacts(kind FixtureKind) ([]string, bool) {
	facts, ok := fixtureFacts[kind]
	return append([]string(nil), facts...), ok
}

// CommonFacts returns the facts every case has.
func CommonFacts() []string {
	return []string{
		FactNewVolume, FactNewNetwork, FactNewUser, FactNewPassword, FactDisplayName, FactNewTag,
		FactNewKeyName, FactNewVariable, FactNewRepo, FactNewSecret, FactNewWebhook, FactNewStack,
		FactNewSync, FactNewTemplate, FactNewProject,
	}
}
