// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package role

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionGroupRoleAssignmentsSet grants roles to a group, as
// role.user_assignments_set does to a user. A domain package imports no
// other one, so the ID is written here.
const actionGroupRoleAssignmentsSet = "group.role_assignments_set"

// Example values the examples share, with the shapes Arcane v3.2.1 uses: a
// custom role, a user and a remote environment have random version 4 UUIDs
// (backend/internal/database/model.go, BaseModel), while the built-in roles
// have the fixed IDs of backend/pkg/authz/permissions.go (role_admin,
// role_viewer ...). The permission strings are real ones of
// backend/pkg/authz/catalog.go, which is what Arcane checks them against.
// None of the IDs is a real instance's.
const (
	exampleRoleID        = "8b1f4c2e-6d3a-4f9b-a7e5-2c9d0e1f3a64"
	exampleBuiltInRoleID = "role_viewer"
	exampleUserID        = "5e2a9c71-3f4b-4d8e-9a16-b7c0d4e8f251"
	exampleEnvironmentID = "c4d7e1a9-0b2f-4e63-8d5a-71f9e3b6a208"
	exampleRoleName      = "Staging Deployer"
	exampleRoleDesc      = "Deploys and restarts projects, reads their logs"
)

// exampleRolePermissions is a custom role's permission list: project
// lifecycle plus container logs, all environment-scope permissions.
// Arcane stores it with what each one requires added (projects:list,
// projects:read, containers:list, containers:read, activities:list and
// activities:read, seen live on v3.2.1).
var exampleRolePermissions = []any{"projects:deploy", "projects:restart", "containers:logs"}

// Notes several actions share.
const (
	roleNameNote  = "Display name of the role, 1 to 100 characters: an empty or a longer name is refused before the call is sent, and one of only whitespace, empty once Arcane trims it, answers 422. It must not match another role's name exactly (case-sensitive), else 409."
	rolePermsNote = "Permission strings the role grants: each is the permission field of an action in `role.permissions` (resource:verb, such as projects:deploy). At least one (an empty list answers 400), and any string not in that manifest answers 400, except a plugin's command: the manifest lists plugin:<plugin id>:<command> once the plugin declares it, and one of that form can also be saved before the plugin is installed. " +
		"Arcane adds every permission each one requires (the requires list of the manifest, such as projects:read and projects:list for projects:deploy) and stores the list in the manifest's order, with plugin commands last in the order sent, so the saved list can be longer than the one sent."
	customRoleIDNote = "ID of a custom role, from `role.list` (a UUID). Built-in roles (builtIn true, fixed IDs such as role_admin) answer 403, and an ID that matches no role 404."
)

// overlay refines the generated declarations of the role domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage: "Paginated roles: the seven built-in ones (Admin, Editor, No-Shell Editor, Deployer, Monitor, Plugin User, Viewer: builtIn=true, cannot be edited or deleted) and the custom ones, each with id, name, description, permissions and assignedUserCount (users holding it directly or through a group). " +
			"search matches name or description, and start/limit page. Roles are manager-wide, not per environment. Needs roles:list. The id is the roleId used by role.user_assignments_set, group.role_assignments_set, oidc.role_mapping_create and federated credentials.",
		RelatedActions: []string{ActionGet, ActionCreate, ActionUserAssignmentsSet, ActionPermissions, actionGroupRoleAssignmentsSet},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Substring matched against the role's name or description, after trimming. Arcane uses SQL LIKE, so the match ignores ASCII case on SQLite but not on PostgreSQL. Empty lists every role.", Example: "deploy"},
			"sort":   {Description: "Field to sort by: name, builtIn or createdAt. Any other value, or none, orders by id alone (built-in IDs such as role_admin mixed with the UUIDs of custom roles).", Example: "createdAt"},
			"limit":  {Description: "Page size, default 20 and at most 100 (a larger value gives 100). 0 also gives 20, and -1 returns every role in one page."},
		},
		Example:   map[string]any{"search": "deploy", "sort": "createdAt", "order": "desc"},
		NextSteps: []string{"To grant a role to a user, pass its id as roleId to `role.user_assignments_set` together with the user's current manual assignments (source manual) from `role.user_assignments_get`, since that call replaces every manual assignment. To grant it to every member of a group, use `group.role_assignments_set`."},
	},
	ActionGet: {
		Usage:          "One role by id (from role.list, or a roleId in role.user_assignments_get): name, description, the full stored permissions list, builtIn and assignedUserCount (users holding it directly or through a group). An unknown id answers 404. Needs roles:read.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the role, from `role.list` or a roleId in the answer of `role.user_assignments_get`: a UUID for a custom role, a fixed ID such as role_admin or role_viewer for a built-in one.", Example: exampleRoleID},
		},
		Example:   map[string]any{"id": exampleRoleID},
		NextSteps: []string{"To change a custom role, call `role.update` with only the fields to change. To add or drop a permission, send this permissions list edited, since the list sent replaces the stored one."},
	},
	ActionPermissions: {
		Usage: "Every permission string the server recognizes (resource:action, e.g. containers:list), grouped by resource with scope global or env, each with the permissions it requires transitively (e.g. settings:read for settings:update), " +
			"the permissions installed plugins declare for their commands included (plugin:<plugin id>:<command>, scope env), " +
			"plus presets (editor, global-admin) and accessSurfaces (which UI pages and settings categories each permission opens). Any signed-in caller may read it. " +
			"Use it before writing a role or a scoped API key: role.create and role.update answer 400 on an unknown permission string, api_key.create refuses one with 403, and all of them add the required permissions themselves.",
		Aliases:        []string{"list permissions", "permission names"},
		RelatedActions: []string{ActionCreate, ActionUpdate, "api_key.create"},
		NextSteps:      []string{"Pass the chosen permission strings (the permission field of each action, not its key) to `role.create` or `role.update`, or as the grants of a scoped key to `api_key.create`. The required ones need not be listed: Arcane adds them on save."},
	},
	ActionCreate: {
		Usage: "Global admins only. Creates a custom role from name (unique, else 409, and a name left out answers 400), optional description and permissions (at least one string from role.permissions, else 400, and unknown ones answer 400). " +
			"Arcane adds the permissions each one requires before saving. A role has no effect until assigned: role.user_assignments_set for a user, group.role_assignments_set for a group, oidc.role_mapping_create for an OIDC or LDAP group claim, or a federated credential's roleId. Returns the role with its id and the stored permissions.",
		RelatedActions: []string{ActionPermissions, ActionUserAssignmentsSet, actionGroupRoleAssignmentsSet, "oidc.role_mapping_create", "federated_credential.create"},
		Params: map[string]toolutil.ParamNote{
			"name":        {Description: roleNameNote + " Left out, the call answers 400.", Example: exampleRoleName},
			"description": {Description: "Free text shown with the role, up to 500 characters (a longer one is refused before the call is sent). Left out, the role has no description.", Example: exampleRoleDesc},
			"permissions": {Description: rolePermsNote, Example: exampleRolePermissions},
		},
		Example:   map[string]any{"name": exampleRoleName, "description": exampleRoleDesc, "permissions": exampleRolePermissions},
		NextSteps: []string{"The role grants nothing until assigned: pass the returned id as roleId to `role.user_assignments_set` (with the user's current manual assignments (source manual) from `role.user_assignments_get`, since that call replaces every manual assignment), to `group.role_assignments_set` for a group, or map an OIDC or LDAP group to it with `oidc.role_mapping_create`."},
	},
	ActionUpdate: {
		Usage: "Global admins only. Partial update of a custom role: only the fields sent change, a field left out keeps its value. permissions, when sent, replaces the whole list (Arcane adds what each one requires), which is why a call that passes it needs confirm=true: start from role.get and edit that list. " +
			"Built-in roles answer 403, an unknown id 404, a duplicate name 409, an empty or unknown permission list 400, and 409 when the change would leave no user with global admin. Users holding the role, directly or through a group, get the change on their next request (Arcane drops their cached permissions on save).",
		RelatedActions: []string{ActionGet, ActionPermissions, ActionList},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: customRoleIDNote, Example: exampleRoleID},
			"name":        {Description: roleNameNote + " Left out, the name is kept.", Example: exampleRoleName},
			"description": {Description: "The role's new description, up to 500 characters (a longer one is refused before the call is sent). Left out, the stored one is kept, and an empty string empties it.", Example: exampleRoleDesc},
			"permissions": {Description: "The role's complete new permission list, replacing the stored one: start from the permissions of `role.get` and add or drop strings. Left out, the stored list is kept, and null or an empty list answers 400. " + rolePermsNote, Example: exampleRolePermissions},
		},
		Example:         map[string]any{"id": exampleRoleID, "description": exampleRoleDesc},
		NoNextSteps:     "The answer is the updated role, and its holders get the new permissions on their next request because Arcane drops their cached permissions on save.",
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "permissions", Present: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The role's whole permission list is replaced by the one sent (plus what each permission requires), so every user and group member holding the role loses what the new list leaves out from their next request.",
		},
	},
	ActionDelete: {
		Usage: "Global admins only. Deletes a custom role (id from role.list). Built-in roles answer 403 and an unknown id 404. Every user role assignment, group role assignment and OIDC role mapping using the role is removed with it, so its holders lose those permissions. " +
			"Fails with 409 while a federated credential still uses the role as its roleId (repoint or delete that credential first) and when deleting it would leave no user with global admin.",
		RelatedActions: []string{ActionList, ActionGet, "federated_credential.list", "oidc.role_mapping_list", "group.role_assignments_get"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The role is deleted with every user role assignment, group role assignment and OIDC role mapping that uses it, so everyone who held it loses its permissions from their next request. Nothing restores the assignments.",
		},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: customRoleIDNote, Example: exampleRoleID},
		},
		Example:     map[string]any{"id": exampleRoleID},
		NoNextSteps: "The answer is only the message role deleted: the role, its assignments and its OIDC mappings are gone and nothing carries over.",
	},
	ActionUserAssignmentsGet: {
		Usage: "Global admins only. A user's own role assignments (userId from user.list), ordered by source then roleId, each with id, roleId, source (manual, or oidc or ldap for one an OIDC sign-in or an LDAP sync set from the OIDC role mappings), " +
			"environmentId (absent for a global grant) and resourceType and resourceId for a grant limited to one resource. Roles held through a group are not listed: group.role_assignments_get shows those of each group. An unknown userId returns an empty list, not 404. auth.me shows the caller's own permissions.",
		Aliases:        []string{"user roles"},
		RelatedActions: []string{ActionUserAssignmentsSet, ActionGet, "user.list", "user.get", "group.role_assignments_get", "auth.me"},
		Params: map[string]toolutil.ParamNote{
			"userId": {Description: "ID of the user, from `user.list`. An ID that matches no user returns an empty list, not an error, so an empty answer does not prove the user exists.", Example: exampleUserID},
		},
		Example:   map[string]any{"userId": exampleUserID},
		NextSteps: []string{"To add or remove one grant, send the manual items of this list (roleId, environmentId, resourceType and resourceId of each) with the change to `role.user_assignments_set`, which replaces every manual assignment of the user."},
	},
	ActionUserAssignmentsSet: {
		Usage: "Global admins only. This is how a user gets permissions. Replaces all of the user's manual assignments with assignments ([{roleId, environmentId?, resourceType?, resourceId?}]: roleId from role.list, environmentId from environment.list, omitted for a global grant, " +
			"and since Arcane v3.2.0 resourceType and resourceId to limit the grant to one project, container, volume, network, image or GitOps sync). [] removes them all. Assignments of source oidc or ldap and grants through a group (group.role_assignments_set) stay. " +
			"An unknown role or environment, or an incomplete resource scope, answers 400, an unknown user 404, and 409 if no global admin would remain. Returns the user's resulting assignments.",
		Aliases:        []string{"assign role to user", "grant role"},
		RelatedActions: []string{ActionUserAssignmentsGet, ActionList, "user.list", "environment.list", actionGroupRoleAssignmentsSet},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every manual role assignment of the user is replaced by the list sent (an empty list removes them all), so a grant left out is revoked from the user's next request. Assignments of source oidc or ldap and grants through a group stay.",
		},
		Params: map[string]toolutil.ParamNote{
			"userId":      {Description: "ID of the user, from `user.list`. An ID that matches no user answers 404.", Example: exampleUserID},
			"assignments": {Description: "Every manual assignment the user should hold after the call, one item per role and scope (repeats are dropped). An empty list removes all of them. Start from the source manual items of `role.user_assignments_get` to keep them. Do not resend oidc or ldap items, which stay on their own and would be duplicated as manual grants. Nothing changes when any item is refused."},
			"assignments[].roleId": {
				Description: "ID of the role to grant, from `role.list`: a built-in such as role_viewer or role_admin, or a custom role's UUID. An ID that matches no role answers 400.",
				Example:     exampleBuiltInRoleID,
			},
			"assignments[].resourceType": {
				Description: "Since Arcane v3.2.0, the kind of the one resource the grant is limited to: project, container, volume, network, image or gitops (a GitOps sync), with environmentId and resourceId (either of the pair alone, or a scope without environmentId, answers 400, and another kind is refused before the call is sent). " +
					"The role then grants, on that resource only, those of its permissions a grant on that kind can carry, as the access hint of each action says. A project grant can also cover the project's own containers, volumes, networks, images and GitOps syncs, as those hints say.",
				Example: "project",
			},
			"assignments[].resourceId": {
				Description: "ID of that resource, with environmentId and resourceType: a project ID from `project.list`, the full container ID or a container name from `container.list`, a volume name, a network ID or name, an image ID, repo tag or repo digest, a sync ID from `gitops.list`. Arcane does not check that the resource exists, so a mistyped ID is saved and grants nothing.",
				Example:     "6a1d9e43-2b7c-4f85-a0e3-9c5b8d17f246",
			},
			"assignments[].environmentId": {
				Description: "ID of the environment the grant is limited to, from `environment.list` (the local environment is 0). Leave it out for a global grant: an empty string is looked up as an environment and answers 400. Limited to one environment, the role only grants its env-scope permissions there (scope env in `role.permissions`): its global-scope ones, such as users:list or settings:read, count only from a global grant.",
				Example:     exampleEnvironmentID,
			},
		},
		Example: map[string]any{"userId": exampleUserID, "assignments": []any{
			map[string]any{"roleId": exampleBuiltInRoleID},
			map[string]any{"roleId": exampleRoleID, "environmentId": exampleEnvironmentID},
		}},
		NoNextSteps: "The answer is the user's full resulting assignment list (manual, oidc and ldap), and the change applies from the user's next request because Arcane drops their cached permissions.",
	},
}

// Specs returns the role domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
