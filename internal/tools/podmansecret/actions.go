// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podmansecret

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. Arcane v3.2.1 hands a secretId to
// Podman as given (backend/pkg/podman/secrets.go), and every action takes
// a secret's name, so the examples use one. The value is plainly not a
// real one.
const (
	exampleSecretName  = "db-password"
	exampleSecretValue = "example-db-password-2026"
	exampleDriver      = "file"
)

// exampleLabels is a label map as Podman stores it on a secret.
var exampleLabels = map[string]any{"app": "billing", "env": "staging"}

// Sources cited are Arcane v3.2.1's backend/internal/podman/children/secrets
// (module.go, handler.go, service.go), backend/pkg/podman/secrets.go and
// client.go, types/podman.go (PodmanSecret*), pkg/authz/permissions.go:202-206,
// and for Podman's answers Podman v5.8.2 (the estate's engine):
// pkg/api/handlers/libpod/secrets.go, pkg/api/handlers/compat/secrets.go,
// pkg/domain/infra/abi/secrets.go, libpod/runtime_ctr.go,
// libpod/container_internal_common.go and the vendored
// go.podman.io/common/pkg/secrets (secrets.go, secretsdb.go, the drivers).
// The list route is also an environment aggregate (module.go:24,
// handler.go:57-63), which this server does not offer: it refuses a comma
// in environmentId (toolutil.EnvironmentIDError).
//
//nolint:gosec // G101: help text about secrets, not credentials
const (
	// contentNote: types.PodmanSecret, the libpod inspect report as
	// Podman writes it (abi/secrets.go secretToReportWithData). A secret
	// ID is 25 hex digits (secrets.go:150-163). Labels are omitempty in
	// Arcane's type, so a secret without labels has no spec.labels
	// (seen live).
	contentNote = "id (25 hex digits), createdAt, updatedAt and spec: name, driver (name, and options such as the file driver's path) and labels when it has any"

	// notDetectedNote: the runtime detection every service call starts
	// with (internal/podman/service.go detect, common/errors.go:76-77).
	notDetectedNote = " On a Docker environment Arcane answers 400 Podman was not detected on this environment, and 503 when the Podman engine's API cannot be reached."

	// notFoundNote: Podman's 404 (compat/secrets.go:80 and :112 through
	// utils.SecretNotFound), kept by Arcane's client (pkg/podman/client.go
	// classifies 404 as ErrNotFound).
	notFoundNote = " An unknown secret gives 404 (no such secret)."

	// eventNote: handler.go:94, :104 and :113 call the podman audit,
	// which creates an event (internal/podman/handler.go:69-90).
	eventNote = " Arcane records the change in its event log."

	// secretRefNote: Podman's lookupSecret resolves the exact name or
	// full ID, then a unique prefix of an ID (secretsdb.go:71-120). A
	// name prefix is not found (seen live).
	secretRefNote = "Name or ID of the secret, from `podman_secret.list` (spec.name or id of an item) or the id `podman_secret.create` returns. Podman also takes a unique prefix of the ID, but not part of a name."

	// dataNote: Store refuses an empty value and one of maxSecretSize
	// (512000) bytes or more (secrets.go:174-176, seen live). Arcane
	// sends the text as the request body (pkg/podman/secrets.go:56-61)
	// and never asks Podman for showsecret.
	dataNote = "from 1 to 511999 bytes (Podman answers 500 for 512000 or more), sent to Podman as is. It is never returned by any action."

	// driverNote: pkg/podman/secrets.go:39-41 sends driver only when set,
	// abi/secrets.go:33-35 falls back to containers.conf, and getDriver
	// (secrets.go:340-353) knows file, pass and shell only.
	driverNote = "Podman secret driver: file, pass or shell (Podman answers 500 invalid driver for any other). Left out or empty, Arcane sends none and Podman uses the default driver of the host's containers.conf, file unless it says otherwise."

	// driverOptionsNote: abi/secrets.go:36-47 (v5.8.2: containers.conf
	// options only for its own driver, a path always for file),
	// passdriver ParseOpts (root, key, gpghomedir), shelldriver ParseOpts
	// (list, lookup, store, delete, any other key refused) and its
	// commands, run with /bin/sh -c and SECRET_ID in the environment.
	driverOptionsNote = "Options of the driver as key and value strings, sent to Podman as its driveropts. Left out or empty with the default driver, Podman takes those of containers.conf. The file driver always gets a path, Podman's secrets/filedriver directory unless path is given (spec.driver.options shows it). pass reads root, key and gpghomedir. shell needs exactly list, lookup, store and delete, shell commands that Podman runs on its host as its own user whenever the secret is stored, read or removed."

	// containersNote: a secret mounted as a file is copied into the
	// container when it is created (libpod/runtime_ctr.go:474-484), one
	// taken as an environment variable is read by name at each start
	// (libpod/container_internal_common.go:753-765).
	containersNote = "a container that mounts it as a file holds the copy Podman made when the container was created, and one that takes it as an environment variable (type=env) reads it again at each start"
)

// overlay refines the generated declarations of the podman_secret domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		// service.go:50-65: SecretList with no filter, then
		// secretPagination (service.go:18-44) over name, ID and driver.
		// Podman kube play stores a Secret document under its name after
		// deleting a secret of that name (abi/play.go:1861-1887), and kube
		// down removes the manifest's secrets (abi/play.go:1813).
		Rendering: toolutil.RenderHint{Columns: []string{"id", "spec.name", "spec.driver.name", "createdAt", "updatedAt"}},
		Usage: "Returns a page of the Podman host's secrets, each with " + contentNote + ". The value is never included. " +
			"search matches the name, ID or driver name, sort takes name, driver, createdAt or updatedAt. Paginated with start and limit (20 by default). pagination.totalItems counts the secrets search matched, grandTotalItems every secret. " +
			"These are the engine's own secrets, shared by everything on the host: a Secret document of a podman.kube_play manifest is stored here under its metadata.name (replacing a secret of that name), and podman.kube_down removes it again." + notDetectedNote + " Needs podman-secrets:list.",
		Aliases:        []string{"podman secret ls"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionUpdate, ActionDelete, "podman.status"},
		Params: map[string]toolutil.ParamNote{
			// pkg/pagination/search.go: lower-cased substring of each accessor.
			"search": {Description: "Case-insensitive text matched within each secret's name, ID or driver name before paging. Surrounding spaces are ignored, and empty lists them all.", Example: "db-"},
			// pkg/pagination/sort.go: exact key match, the first binding
			// (name) is the fallback and the tie-break, kept ascending.
			"sort":  {Description: "Field to sort by, spelled exactly: name (also used when sort is left out or unknown), driver, createdAt or updatedAt. Ties are broken by name, ascending whatever the order.", Example: "createdAt"},
			"order": {Description: "Sort direction, asc when left out. Only desc, in lower case, sorts descending: any other value, DESC included, sorts ascending.", Example: "desc"},
			// pkg/pagination/pagination.go paginateItemsFunction.
			"start": {Description: "Index of the first secret of the page, counted from 0 after search and sort. A negative value counts as 0, a value at or past the number of matching secrets gives an empty page, and it is ignored when limit is 0 or -1.", Example: 20},
			// pkg/handlerutil PaginationParams.
			"limit": {Description: "Secrets per page, 20 when left out. 0 or -1 returns every secret, and a value below -1 falls back to 20.", Example: 100},
		},
		Example:   map[string]any{"search": "db-", "sort": "createdAt", "order": "desc"},
		NextSteps: []string{"To give an item a new value, pass its spec.name (not its id) as secretId to `podman_secret.update`."},
	},
	ActionGet: {
		// handler.go:79-86, service.go:67-73, pkg/podman/secrets.go:27-32.
		Usage:          "Reads one secret's metadata: " + contentNote + ". The value can never be read back: Arcane does not ask Podman for it. secretId takes the name, the full ID or a unique prefix of the ID." + notFoundNote + notDetectedNote + " Needs podman-secrets:read.",
		Aliases:        []string{"podman secret inspect"},
		RelatedActions: []string{ActionList, ActionUpdate, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"secretId": {Description: secretRefNote, Example: exampleSecretName},
		},
		Example:     map[string]any{"secretId": exampleSecretName},
		NoNextSteps: "The answer is the secret's metadata only: the value cannot be read, and the update and delete actions are already among the related actions.",
	},
	ActionCreate: {
		// handler.go:88-96, service.go:75-81 (replace false),
		// pkg/podman/secrets.go:34-64. Podman's libpod create answers
		// 500 for every failure (libpod/secrets.go:47-50), which Arcane
		// keeps as 500: name in use (secrets.go:191-193),
		// validateSecretName (:332-337), the size check (:174-176) and
		// getDriver (:340-353), all seen live.
		Usage: "Creates a Podman secret from name and data (the value as plain text, never returned by any action), with optional driver, driverOptions and labels. Returns only its id. " +
			"Podman refuses with 500 a name already in use (secret name in use: replace a secret with podman_secret.update instead), a name with =, / or , or of more than 253 characters (invalid secret name), a value of 512000 bytes or more and an unknown driver. " +
			"Containers use the secret by its name, such as a Secret= line in a quadlet or podman run --secret: " + containersNote + "." + eventNote + notDetectedNote + " Needs podman-secrets:create.",
		Aliases:        []string{"podman secret create"},
		RelatedActions: []string{ActionList, ActionUpdate, "podman_quadlet.create"},
		Params: map[string]toolutil.ParamNote{
			"name":          {Description: "Name of the new secret: 1 to 253 characters without =, / or , (Podman answers 500 invalid secret name otherwise). Containers and the other podman_secret actions refer to the secret by it. A name already in use is refused with 500 secret name in use. Avoid . and .., which this server refuses as a secretId.", Example: exampleSecretName},
			"data":          {Description: "The secret's value as plain text, " + dataNote, Example: exampleSecretValue},
			"driver":        {Description: driverNote, Example: exampleDriver},
			"driverOptions": {Description: driverOptionsNote},
			"labels":        {Description: "Labels to set on the secret as key and value strings, shown later under spec.labels. Left out or empty, the secret has no labels and spec.labels is absent.", Example: exampleLabels},
		},
		Example:   map[string]any{"name": exampleSecretName, "data": exampleSecretValue, "labels": exampleLabels},
		NextSteps: []string{"Containers use the secret by its name: for a quadlet, write a Secret= line with `podman_quadlet.create`, such as Secret=db-password,type=env,target=DB_PASSWORD for an environment variable or Secret=db-password for the file /run/secrets/db-password."},
	},
	ActionUpdate: {
		// handler.go:98-106, service.go:83-98: SecretCreate with
		// replace=true under the name secretId, then SecretInspect by
		// secretId. Podman's Store (secrets.go:186-258): an existing
		// exact name or full ID is looked up and keeps its name and
		// createdAt, gets a new ID and updatedAt, and driver, options
		// and labels are set from the request. No match creates a new
		// secret named secretId. Seen live: an unknown name answers 200
		// with a new secret, a full ID replaces the secret and answers
		// 404 (the ID is gone).
		Usage: "Replaces a secret, as podman secret create --replace does: data becomes the new value and driver, driverOptions and labels are replaced too, so labels not sent again are dropped. " +
			"Podman keeps the name and createdAt and gives the secret a new id and updatedAt. Returns the replaced secret's metadata. The old value cannot be recovered, hence destructive. " +
			"Pass the name as secretId: Arcane sends it to Podman as the name of a create with replace, then reads the secret back by it. So a name no secret has creates a new secret (no 404), a full ID replaces that secret but answers 404 because the ID is gone, and part of an ID creates a secret named after it. " +
			"Containers see the new value as Podman hands secrets over: " + containersNote + ", so the file keeps the old value until the container is created again." + eventNote + notDetectedNote + " Needs podman-secrets:update.",
		Aliases:        []string{"rotate podman secret", "podman secret create --replace"},
		RelatedActions: []string{ActionGet, ActionList, "podman_quadlet.lifecycle"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The secret's current value is overwritten and can never be read back or restored, and labels, driver options and a driver not sent again are dropped. A secretId that is neither a secret's name nor its full ID creates a new secret instead, and a full ID replaces that secret but answers 404.",
		},
		Params: map[string]toolutil.ParamNote{
			"secretId":      {Description: "Name of the secret to replace, its spec.name in `podman_secret.list`. Pass the name, not the id: a name no secret has creates a new secret, a full ID replaces that secret but the answer is 404, and part of an ID creates a secret named after it.", Example: exampleSecretName},
			"data":          {Description: "The new value as plain text, " + dataNote + " The old value is overwritten."},
			"driver":        {Description: driverNote + " The old secret's driver is not kept: send it again.", Example: exampleDriver},
			"driverOptions": {Description: driverOptionsNote + " Options of the old secret are not kept."},
			"labels":        {Description: "Labels of the replaced secret as key and value strings. They replace the old labels: left out or empty, the secret ends with no labels, so send the ones to keep again.", Example: exampleLabels},
		},
		Example:   map[string]any{"secretId": exampleSecretName, "data": exampleSecretValue, "labels": exampleLabels},
		NextSteps: []string{"Containers that mount the secret as a file keep the old value until they are created again: for a quadlet's container, restart its unit with `podman_quadlet.lifecycle` (action restart), which creates the container again."},
	},
	ActionDelete: {
		// handler.go:108-115, service.go:100-106. Podman's SecretRm checks
		// no container (abi/secrets.go:127-160, secrets.go:263-288).
		// Creating a container with a missing secret fails
		// (runtime_ctr.go:479-484), and so does starting one that takes
		// it as an environment variable (container_internal_common.go:759-762).
		Usage: "Removes a Podman secret and its stored value for good (secretId: name, full ID or unique ID prefix). Podman does not check whether containers use it: " + containersNote + ", so a file mount keeps working while a container that takes it as an environment variable no longer starts, and creating a container with it fails (restarting a quadlet's unit creates its container again). " +
			"Returns a confirmation message." + notFoundNote + eventNote + notDetectedNote + " Needs podman-secrets:delete.",
		Aliases:        []string{"podman secret rm"},
		RelatedActions: []string{ActionList, ActionCreate, "podman_quadlet.list"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The secret is deleted for good even while containers use it, and Podman never returns its value, so it can only be created again from a copy kept elsewhere.",
		},
		Params: map[string]toolutil.ParamNote{
			"secretId": {Description: secretRefNote, Example: exampleSecretName},
		},
		Example:     map[string]any{"secretId": exampleSecretName},
		NoNextSteps: "The answer is only a confirmation message: the secret and its value are gone and nothing carries over.",
	},
}

// Specs returns the podman_secret domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
