// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package template

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, with the shapes Arcane v3.2.1 gives
// them (backend/internal/template/service.go): local templates and
// registries get uuid.New() IDs (random version 4 UUIDs, made for these
// examples), a remote template's ID is remote:<registry ID>:<template id
// in the manifest> (fetchRegistryTemplates), and a registry URL must be
// http or https on a public host (pkg/httpx/safe_remote.go
// ValidateSafeRemoteURL), here one under example.com.
const (
	exampleTemplateID       = "bd6d6cb5-2c2b-4746-b580-2f6ad579bbfb"
	exampleRegistryID       = "5fd518d9-e7b4-4cf6-9fd7-b596dae3baed"
	exampleRemoteTemplateID = "remote:" + exampleRegistryID + ":uptime-kuma"
	exampleRegistryURL      = "https://templates.example.com/registry.json"
	exampleTemplateName     = "nginx-web"
	exampleTemplateDesc     = "Nginx serving a static site on WEB_PORT"
	exampleCompose          = "services:\n  web:\n    image: nginx:1.27-alpine\n    ports:\n      - \"${WEB_PORT}:80\"\n"
	exampleEnv              = "WEB_PORT=8080\n"
	exampleRegistryName     = "Team templates"
	exampleRegistryDesc     = "Compose templates maintained by the platform team"
)

// Notes shared by several actions.
const (
	templateIDNote   = "ID of the template, from `template.list` or `template.list_all`: a UUID for a local template, remote:<registryId>:<slug> for a template of a registry."
	localIDNote      = "ID of a local template (a UUID), from `template.list` or `template.create`. A remote template ID (remote:...) is not in Arcane's database, so it returns 404."
	registryIDNote   = "ID of the template registry (a UUID), from `template.registry_list` or `template.registry_create`. An unknown ID returns 404."
	registryURLNote  = "URL of the registry's JSON manifest, http or https without user info in it. Arcane fetches it only from a host that resolves to public addresses (not localhost, private or loopback ones), so another URL never yields templates."
	templateDescNote = "Free-text description shown in the template lists, trimmed by Arcane. Left out or empty, the template has none."
	composeNote      = "The template's Docker Compose file as YAML text, stored as given without validation. Left out, the template has no compose text. An icon key in its top-level x-arcane block becomes metadata.iconUrl."

	// remoteCacheNote says how fresh the remote templates of a listing
	// are (service.go remoteTemplates and the remoteCache of
	// NewTemplateService: fresh for 5 minutes, then served stale while it
	// reloads, emptied by invalidateRemoteCache).
	remoteCacheNote = "Remote templates come from a cache: after 5 minutes a listing still answers from it while it reloads in the background, and a registry create, update or delete empties it."

	// registryDownNote: GetTemplate looks an ID up in the database first and
	// then among the remote templates, whose load fails when no enabled
	// registry answers (service.go GetTemplate, loadRemoteTemplates).
	registryDownNote = "While every enabled registry fails to load, an unknown ID fails with that registry error instead (400 for a refused address, 500 otherwise), and a known local template still answers."
)

// Confirmation notes (D10): what a confirmed call loses for good.
const (
	updateConfirmNote   = "The template's compose or env text is replaced and Arcane keeps no earlier version. For a downloaded or folder-imported template the files in its folder of the templates directory are overwritten too. Read the current text with template.content first to keep a copy."
	downloadConfirmNote = "When this remote template was downloaded before, its local copy keeps its id but its compose and env text, in the database and in its folder, are overwritten with the registry's current files, so edits made to it with template.update are lost."
	deleteConfirmNote   = "The template is deleted for every user of this manager, and a downloaded or folder-imported one also loses its folder in the templates directory, files included. Arcane keeps no copy."
	defaultConfirmNote  = "The default compose and env files every new project starts from are overwritten for every user of this manager, and Arcane keeps no copy of the old text."
	registryConfirmNote = "The registry is deleted for every user of this manager and its remote templates leave the template lists at once. Local copies made with template.download stay."
)

// overlay refines the generated declarations of the template domain:
// discovery hints, narrative and confirmation, read at Arcane v3.2.1
// (backend/internal/template/module.go, handler.go, service.go,
// pkg/projects/fs_templates.go).
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          "A page of local and remote templates (id, name, description, isCustom, isRemote, registryId, registry, metadata) plus pagination. Content fields are left empty, so read them with template.get or template.content. search matches name, description and metadata tags. type=false keeps only local templates, type=true only remote registry templates (id remote:<registryId>:<slug>). Sort by name (the default, also for an unknown field), description or isRemote. Paginate with start and limit (default 20, -1 for every template). pagination.grandTotalItems counts every template before search and type. A registry that cannot be fetched adds no templates and no error. " + remoteCacheNote,
		RelatedActions: []string{ActionListAll, ActionGet, ActionContent, ActionRegistryList},
		Params: map[string]toolutil.ParamNote{
			"type":   {Description: "Keeps local or remote templates: false only local ones, true only remote registry templates, false,true both. Also accepts 1, 0, yes, no, on and off. Left out, or a value that is not a boolean, filters nothing.", Example: "false"},
			"sort":   {Description: "Field to sort the results by: name (the default), description (both case-insensitive) or isRemote (local templates first in ascending order). An unknown field sorts by name."},
			"search": {Description: "Text to look for in each template's name, description and metadata tags."},
		},
		Example:   map[string]any{"search": "nginx", "type": "false", "limit": 20},
		NextSteps: []string{"List entries carry no compose text: read a template's compose and env files with `template.content`, or keep an editable local copy of a remote one (isRemote true) with `template.download`."},
	},
	ActionListAll: {
		Usage:          "Every template in one unpaginated array: local ones (custom, downloaded, and folders found in the templates directory, looked for once a minute at most) and the remote templates of all enabled registries (isRemote true, id remote:<registryId>:<slug>), without content. A registry that cannot be fetched is skipped silently, and its error shows as lastFetchError in template.registry_list. " + remoteCacheNote + " Use template.list to search or page.",
		RelatedActions: []string{ActionList, ActionContent, ActionDownload, ActionRegistryList},
		NextSteps:      []string{"Entries carry no compose text: read a template's compose and env files with `template.content`, or keep an editable local copy of a remote one (isRemote true) with `template.download`."},
	},
	ActionGet: {
		Usage:          "id from template.list or template.list_all. A local template returns its stored content and envContent. A remote one (id remote:...) returns only name, description, registry and metadata (version, author, remoteUrl, envUrl, documentationUrl, iconUrl, tags) with empty content, so use template.content for the compose text. A remote id missing from the cache reloads every registry before it answers 404. 404 if the id is unknown. " + registryDownNote,
		RelatedActions: []string{ActionList, ActionContent, ActionUpdate, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: templateIDNote, Example: exampleTemplateID},
		},
		Example:   map[string]any{"id": exampleTemplateID},
		NextSteps: []string{"For a remote template (isRemote true, content empty) fetch the compose text with `template.content`."},
	},
	ActionContent: {
		Usage:          "id from template.list or template.list_all, local or remote. For a remote template Arcane fetches the compose file from its registry URL now (the call fails if that fetch fails) and the env file too (a failed env fetch leaves envContent empty). Returns template, content (compose YAML), envContent, services (service names, empty when the compose text does not parse), envVariables (key/value from the env file) and isFolderTemplate (true when the template lives in a folder of the templates directory, whose name and description template.update keeps): the compose and env text to pass to project.create. " + registryDownNote,
		Aliases:        []string{"template compose file"},
		RelatedActions: []string{ActionList, ActionGet, "project.create"},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: templateIDNote, Example: exampleRemoteTemplateID},
		},
		Example:   map[string]any{"id": exampleRemoteTemplateID},
		NextSteps: []string{"To start a project from the template, pass content and envContent as composeContent and envContent in the project argument of `project.create`."},
	},
	ActionCreate: {
		Usage:          "Saves a custom compose template in Arcane's database (not as a folder in the templates directory). Only name is needed: left out or blank, the call is refused and nothing is saved. content (compose YAML), description and envContent may be left out. Returns the template with its new id, used by template.get, template.update and template.delete.",
		RelatedActions: []string{ActionGet, ActionList, ActionUpdate, ActionDefaultGet},
		Params: map[string]toolutil.ParamNote{
			"name":        {Description: "Display name of the template, needed by Arcane although the schema marks it optional: trimmed and NFC-normalized, at least 1 character left. Names need not be unique.", Example: exampleTemplateName},
			"description": {Description: templateDescNote, Example: exampleTemplateDesc},
			"content":     {Description: composeNote, Example: exampleCompose},
			"envContent":  {Description: "The template's .env text, KEY=value lines that `template.content` parses into envVariables. Left out or empty, no env content is stored.", Example: exampleEnv},
		},
		Example:     map[string]any{"name": exampleTemplateName, "description": exampleTemplateDesc, "content": exampleCompose, "envContent": exampleEnv},
		NoNextSteps: "The answer is the stored template with its new id and the content as sent: nothing is pending, and the Usage already names what takes the id.",
	},
	ActionUpdate: {
		Usage:          "id of a local template from template.list (remote ones, id remote:..., return 404). Changes only the fields sent: name, description, content and envContent each keep their value when left out, and envContent \"\" empties the env text. Sending content or envContent replaces that text and needs confirm=true, a name or description alone does not. For a template backed by a templates-directory folder (downloaded or folder-imported: description 'Imported from <path>', isFolderTemplate true in template.content) content and envContent are written to the folder's files, so the edit lasts, while name and description must be left out or sent unchanged (a changed one fails with 400). A template.create template only changes its database record. Returns the updated template.",
		RelatedActions: []string{ActionGet, ActionList, ActionContent, ActionCreate},
		Destructive:    new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "content", Present: true},
			{Param: "envContent", Present: true},
		},
		ConfirmNote: &toolutil.ConfirmNote{Text: updateConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: localIDNote, Example: exampleTemplateID},
			"name":        {Description: "New display name, trimmed and NFC-normalized by Arcane, at least 1 character left (a blank one fails with 422). Left out, the name stays. For a template backed by a templates-directory folder it must be left out or equal the current name, or the call fails with 400.", Example: exampleTemplateName},
			"description": {Description: "New description, trimmed by Arcane, an empty string for none. Left out, the description stays. For a template backed by a templates-directory folder it must be left out or equal the current one, or the call fails with 400.", Example: exampleTemplateDesc},
			"content":     {Description: "The full new Docker Compose YAML, replacing the old text (written to the folder's compose file for a folder-backed template). Not validated. Left out, the compose text stays. Sending it needs confirm=true.", Example: exampleCompose},
			"envContent":  {Description: "The full new .env text, replacing the old one. An empty string empties it, and left out it stays. Sending it needs confirm=true.", Example: exampleEnv},
		},
		Example:     map[string]any{"id": exampleTemplateID, "envContent": exampleEnv},
		NoNextSteps: "The answer is the template as stored after the update, so it already shows the result and nothing follows from it.",
	},
	ActionDelete: {
		Usage:          "id of a local template from template.list. Remote registry templates cannot be deleted (404), so remove their registry with template.registry_delete instead. For a downloaded or folder-imported template (description 'Imported from <path>') it also deletes its folder in the templates directory, which is how such templates are removed for good. A template.create template that only shares its name with a folder leaves that folder alone. Projects created from the template are not affected. An unknown id returns 404.",
		RelatedActions: []string{ActionList, ActionGet, ActionRegistryDelete},
		ConfirmNote:    &toolutil.ConfirmNote{Text: deleteConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: localIDNote, Example: exampleTemplateID},
		},
		Example:     map[string]any{"id": exampleTemplateID},
		NoNextSteps: "The answer is only a confirmation message: the template is gone and nothing carries over.",
	},
	ActionDefaultGet: {
		Usage:          "Returns the starting files Arcane's UI pre-fills for a new project (composeTemplate, envTemplate) and a new Swarm stack (swarmStackTemplate, swarmStackEnvTemplate), read from the .compose.template, .env.template, .swarm-stack.template and .swarm-stack.env.template files in the templates directory. A missing project file reads as an empty string, a missing Swarm stack file as Arcane's built-in default. Read it before template.default_save, which replaces the compose and env pair.",
		RelatedActions: []string{ActionDefaultSave, ActionList},
		NextSteps:      []string{"To start a project from the defaults, pass composeTemplate and envTemplate as composeContent and envContent in the project argument of `project.create`. To change the defaults, edit them and save with `template.default_save`."},
	},
	ActionDefaultSave: {
		Usage:          "Overwrites the default new-project files .compose.template and .env.template in the templates directory with composeContent and envContent, for every user of this manager. Both are required and written as given (\"\" empties a file). The Swarm stack defaults are not changed by this action. Fetch the current values with template.default_get first to edit rather than replace.",
		RelatedActions: []string{ActionDefaultGet},
		ConfirmNote:    &toolutil.ConfirmNote{Text: defaultConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"composeContent": {Description: "The full text written to .compose.template in the templates directory, the compose file new projects start from. Not validated.", Example: exampleCompose},
			"envContent":     {Description: "The full text written to .env.template in the templates directory, the env file new projects start from. An empty string leaves it empty.", Example: exampleEnv},
		},
		Example:     map[string]any{"composeContent": exampleCompose, "envContent": exampleEnv},
		NoNextSteps: "The answer is only a confirmation message: the two files are written and nothing else changes.",
	},
	ActionRegistryList: {
		Usage:          "Lists the configured template registries (id, name, url, description, enabled). lastFetchError is set when the last attempt to load that registry's templates failed (for example a private-address URL or invalid JSON). It is kept in memory: loading the templates (a listing, or a lookup of a template id) fills it, a successful load clears it, and so does any registry create, update or delete. The id is what template.registry_update and template.registry_delete take and what remote template ids embed (remote:<registryId>:<slug>).",
		RelatedActions: []string{ActionRegistryCreate, ActionRegistryUpdate, ActionRegistryDelete, ActionListAll},
		NextSteps:      []string{"lastFetchError is filled only once the templates are loaded, so call `template.list_all` first to see a fresh one. When a registry shows it, check its url with `template.registry_fetch` and correct it with `template.registry_update`."},
	},
	ActionRegistryCreate: {
		Usage:          "Adds a registry: url of a JSON manifest {name, description, templates:[{id, name, compose_url, env_url, ...}]}. url is required (400 registry URL is required). enabled left out is true since Arcane v3.3.0, so the registry's templates are loaded at once (an older Arcane saved it disabled, so send enabled=true to be sure). A name or description left out or empty is filled from the manifest, which must then be fetched and have a name and at least one template (a refused address or a manifest over 4 MiB fails with 400, anything else with 500). With both given nothing is fetched and any URL is saved. Arcane only fetches public addresses, so a URL resolving to a private or loopback address never yields templates. Its templates then appear in template.list_all as remote templates. Check the URL first with template.registry_fetch.",
		RelatedActions: []string{ActionRegistryFetch, ActionRegistryList, ActionListAll},
		Params: map[string]toolutil.ParamNote{
			"name":        {Description: "Display name of the registry, trimmed by Arcane. Left out or empty, the manifest's name is used.", Example: exampleRegistryName},
			"description": {Description: "Description of the registry, trimmed by Arcane. Left out or empty, the manifest's description is used.", Example: exampleRegistryDesc},
			"url":         {Description: registryURLNote + " Required although the schema marks it optional. Such a URL is still saved when name and description are both given, and the create fails when one of them is empty and must come from the manifest.", Example: exampleRegistryURL},
			"enabled":     {Description: "Whether the registry's templates are loaded into the template lists. Left out it is true since Arcane v3.3.0 and false before, which saved the registry without loading them.", Example: true},
		},
		Example:   map[string]any{"name": exampleRegistryName, "description": exampleRegistryDesc, "url": exampleRegistryURL, "enabled": true},
		NextSteps: []string{"Load the new registry's templates with `template.list_all` (only when enabled is true). If none appear, `template.registry_list` shows why in lastFetchError."},
	},
	ActionRegistryUpdate: {
		Usage:          "id from template.registry_list. Changes only the fields sent: name, url, description and enabled each keep their value when left out (enabled=false hides the registry's templates without deleting it). url cannot be emptied (400 registry URL is required). When the name or description ends up empty, or the url changes, Arcane fetches the manifest and fills the empty ones from it. A failed fetch fails the update only when the url changed and name or description is empty, so with both set a changed url is saved unchecked, even a refused address, and otherwise a field that cannot be filled is saved empty. Clears the cached remote templates and every lastFetchError, so template.list_all reloads every registry.",
		RelatedActions: []string{ActionRegistryList, ActionRegistryFetch, ActionListAll},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: registryIDNote, Example: exampleRegistryID},
			"name":        {Description: "New display name, trimmed by Arcane. Left out, the name stays. An empty string takes the manifest's name when the manifest can be fetched, and stays empty otherwise.", Example: exampleRegistryName},
			"description": {Description: "New description, trimmed by Arcane. Left out, the description stays. An empty string takes the manifest's description when the manifest can be fetched, and stays empty otherwise.", Example: exampleRegistryDesc},
			"url":         {Description: registryURLNote + " Left out, the url stays, and an empty string fails with 400. A changed URL is fetched at once and the update fails if that fetch fails while name or description is empty.", Example: exampleRegistryURL},
			"enabled":     {Description: "Whether the registry's templates are loaded into the template lists. false hides them and keeps the registry. Left out, it stays as it is.", Example: false},
		},
		Example:   map[string]any{"id": exampleRegistryID, "enabled": false},
		NextSteps: []string{"The answer is only a message: reload the templates with `template.list_all` (only an enabled registry's templates appear), and if they are missing, `template.registry_list` shows why in lastFetchError."},
	},
	ActionRegistryDelete: {
		Usage:          "id from template.registry_list. Removes the registry so its remote templates disappear from template.list_all at once, and local copies made with template.download are kept. Use template.registry_update with enabled=false to hide it temporarily instead.",
		RelatedActions: []string{ActionRegistryList, ActionRegistryUpdate},
		ConfirmNote:    &toolutil.ConfirmNote{Text: registryConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: registryIDNote, Example: exampleRegistryID},
		},
		Example:     map[string]any{"id": exampleRegistryID},
		NoNextSteps: "The answer is only a confirmation message: the registry is gone, its remote templates go with it, and nothing carries over.",
	},
	ActionRegistryFetch: {
		Usage:          "Fetches and returns a registry manifest (name, description, version, author, templates with compose_url, env_url, tags) without saving anything, to check a URL before template.registry_create. The URL must resolve to a public address, and a failure comes back as a 502 without the underlying reason: Failed to fetch registry when the fetch fails (refused address, an answer other than 200, more than 4 MiB), Invalid JSON response when the body is not JSON. A registry once added may be up to 32 MiB, so a larger manifest fails here and still loads.",
		RelatedActions: []string{ActionRegistryCreate, ActionRegistryList},
		Params: map[string]toolutil.ParamNote{
			"url": {Description: "URL of a registry's JSON manifest to read, http or https on a host that resolves to public addresses only. The answer must be HTTP 200 and at most 4 MiB, or the call fails with 502.", Example: exampleRegistryURL},
		},
		Example:   map[string]any{"url": exampleRegistryURL},
		NextSteps: []string{"To use the registry, add it with `template.registry_create` and the same url."},
	},
	ActionDownload: {
		Usage:          "Copies a remote template (id remote:<registry>:<template>, from template.list_all) into a local custom template: its compose file is written to compose.yaml, and a non-empty env file to .env.example, in a folder of the templates directory named after the template (the name slugified, with -2, -3 and so on when another folder or template holds that name). The local copy is named after that folder and described as Imported from <folder>/compose.yaml. Downloading it again overwrites the same local copy, so every call needs confirm=true. Returns the local template with its id and content. A local id fails with 400 (Template is already local), an unknown one with 404, and a compose_url that cannot be fetched with 500. Needs templates:create (it writes a template), not just read access.",
		RelatedActions: []string{ActionListAll, ActionGet, ActionContent},
		Destructive:    new(true),
		ConfirmNote:    &toolutil.ConfirmNote{Text: downloadConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of a remote template, remote:<registryId>:<slug>, from `template.list_all` or `template.list` (isRemote true). A local template ID fails with 400.", Example: exampleRemoteTemplateID},
		},
		Example:   map[string]any{"id": exampleRemoteTemplateID},
		NextSteps: []string{"The answer's id is the local copy: read its parsed services and env variables with `template.content`, or change its compose or env text with `template.update`."},
	},
}

// Specs returns the template domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
