// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package group

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. Arcane v3.2.1 gives groups, users,
// IdP mappings, custom roles and remote environments random version 4
// UUIDs (database.BaseModel IDs), and the built-in roles have fixed IDs
// (role_viewer). None is a real instance's.
const (
	exampleGroupID       = "3f6d2b8e-9c41-4a7e-b5d0-1e8a7c2f9b63"
	exampleUserID        = "5e2a9c71-3f4b-4d8e-9a16-b7c0d4e8f251"
	exampleMappingID     = "a1c4e7b2-5d8f-4b3a-9e6c-0f2d7a9b4c18"
	exampleEnvironmentID = "c4d7e1a9-0b2f-4e63-8d5a-71f9e3b6a208"
	exampleProjectID     = "6a1d9e43-2b7c-4f85-a0e3-9c5b8d17f246"
	exampleBuiltInRoleID = "role_viewer"
	exampleGroupName     = "Platform team"
	exampleDescription   = "Owns the production environments"
	exampleClaimValue    = "arcane-platform"
)

// groupIDNote is the id parameter of the group actions. Every route that
// takes it answers 404 for an unknown group (internal/group/service.go
// GetGroup and the locked loads, common.ErrGroupNotFound).
const groupIDNote = "ID of the group, from `group.list`. An ID that matches no group answers 404."

// Notes shared by the three bodies that carry role assignments
// (group.create and group.update's roleAssignments,
// group.role_assignments_set's assignments): Arcane v3.2.1 checks them in
// role.ValidateResourceScope and role.ValidateRoleAndEnvIDsExist.
const (
	roleIDNote  = "ID of the role to grant, from `role.list`: a built-in such as role_viewer or role_admin, or a custom role's UUID. An ID that matches no role answers 400 and nothing changes."
	envIDNote   = "ID of the environment the grant is limited to, from `environment.list` (the local environment is 0). Leave it out for a global grant: an empty string is looked up as an environment and answers 400, unless the same grant without an environment comes earlier in the list, which makes it a repeat that is dropped. Limited to one environment, the role grants only its env-scope permissions there (scope env in `role.permissions`): its global-scope ones, such as users:list or groups:read, count only from a global grant."
	resTypeNote = "The kind of the one resource the grant is limited to: project, container, volume, network, image or gitops (a GitOps sync). It needs environmentId and resourceId too, or Arcane answers 400. The role then grants, on that resource only, those of its permissions a grant on that kind can carry."
	resIDNote   = "ID of that resource, with environmentId and resourceType: a project ID from `project.list`, a container ID or name from `container.list`, a volume or network name, an image ID or reference, a sync ID from `gitops.list`."
)

// memberIDsNote is the list of manual members, the same in group.create
// and group.update's memberUserIds and group.members_set's userIds:
// replaceMembersInTx trims each ID, drops blanks and repeats, and
// role.VerifyIDsExist refuses an unknown user with 400 ("invalid role
// assignment: user ... does not exist") before anything changes.
const memberIDsNote = "IDs of the users, from `user.list`. Blank and repeated IDs are dropped, and an ID that matches no user answers 400 with nothing changed."

// The confirmation notes: what a destructive call takes away beyond what
// its arguments show.
const (
	deleteConfirmNote        = "The group goes with its memberships, role assignments and IdP claim mappings, so every member loses the permissions it granted from their next request, and a directory claim no longer brings anyone into it."
	membersSetConfirmNote    = "Every manual member left out of userIds leaves the group and loses the permissions it grants, unless an OIDC or LDAP claim or the identity provider's SCIM also makes them a member. An empty or null list removes every manual member."
	rolesSetConfirmNote      = "Every role assignment of the group left out of assignments is removed, for every member at once. An empty or null list removes them all, leaving the members only their own assignments and those of other groups."
	updateAccessConfirmNote  = "memberUserIds replaces every manual member of the group and roleAssignments every role assignment it grants: what the list leaves out is removed, and an empty or null list removes all of them."
	mappingDeleteConfirmNote = "Users the mapping brought into the group stay members until their next OIDC sign-in or the next LDAP sync, which then removes them unless another mapping of the group matches."
)

// overlay refines the generated declarations of the group domain (Arcane
// v3.5.0, internal/group): users join groups by hand, through an OIDC or
// LDAP group claim (group.idp_mapping_create) or as an identity provider
// provisions them over SCIM (the source scim, group/model.go, which the
// document's enum lacks: output schemas drop enums, so it is served), and a
// group's role assignments grant its members their permissions
// (role.RoleService.ResolveUserPermissionsInDB joins them in).
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          "Paginated user groups, each with id, name, description, memberCount (distinct users, manual or synced), roleAssignmentCount and createdAt. search matches part of the name or description. Needs groups:list granted globally. A group's members hold the permissions of its role assignments (group.role_assignments_get) on top of their own.",
		Aliases:        []string{"user groups", "teams"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionMembersGet, ActionRoleAssignmentsGet},
		Params: map[string]toolutil.ParamNote{
			"sort": {Description: "Field to sort by: name or createdAt. Any other value is ignored, and without a sort the groups come in the order of their random IDs.", Example: "createdAt"},
		},
		Example:   map[string]any{"search": "platform", "sort": "createdAt", "order": "desc"},
		NextSteps: []string{"Pass a group's id to `group.members_get` for its members or to `group.role_assignments_get` for the permissions it grants."},
	},
	ActionGet: {
		Usage:          "One group by id: name, description, memberCount (distinct users), roleAssignmentCount, createdAt and updatedAt. The member and assignment lists are not in it. Needs groups:read granted globally.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionMembersGet, ActionRoleAssignmentsGet},
		Params:         map[string]toolutil.ParamNote{"id": {Description: groupIDNote, Example: exampleGroupID}},
		Example:        map[string]any{"id": exampleGroupID},
		NextSteps:      []string{"Read who belongs to it with `group.members_get` and what it grants with `group.role_assignments_get`."},
	},
	ActionCreate: {
		Usage:          "Global admins only. Creates a group from name (required, trimmed, unique: a name another group has answers 409) and an optional description, and can set its manual members (memberUserIds) and role assignments (roleAssignments) in the same call, all or nothing: an unknown user, role or environment answers 400 and creates nothing. Empty lists set nothing. Returns the group with its id and counts, not the lists.",
		Aliases:        []string{"new group", "create team"},
		RelatedActions: []string{ActionMembersSet, ActionRoleAssignmentsSet, ActionIdpMappingCreate, "user.list", "role.list"},
		Params: map[string]toolutil.ParamNote{
			"name":                            {Description: "Display name of the group, up to 100 characters, trimmed. Arcane needs it although the schema marks it optional: a call without it answers 400, and one of only spaces 422 (Arcane trims it before checking its length).", Example: exampleGroupName},
			"description":                     {Description: "Free text about the group, up to 500 characters, shown by `group.list` and `group.get`.", Example: exampleDescription},
			"memberUserIds":                   {Description: "Manual members to start with. " + memberIDsNote, Example: []any{exampleUserID}},
			"roleAssignments":                 {Description: "Role assignments the group grants its members from the start, one item per role and scope (repeats are dropped)."},
			"roleAssignments[].roleId":        {Description: roleIDNote, Example: exampleBuiltInRoleID},
			"roleAssignments[].environmentId": {Description: envIDNote, Example: exampleEnvironmentID},
			"roleAssignments[].resourceType":  {Description: resTypeNote, Example: "project"},
			"roleAssignments[].resourceId":    {Description: resIDNote, Example: exampleProjectID},
		},
		Example:   map[string]any{"name": exampleGroupName, "memberUserIds": []any{exampleUserID}, "roleAssignments": []any{map[string]any{"roleId": exampleBuiltInRoleID, "environmentId": exampleEnvironmentID}}},
		NextSteps: []string{"Map an OIDC or LDAP group claim to it with `group.idp_mapping_create` so the directory's members join it at sign-in or at the next LDAP sync."},
	},
	ActionUpdate: {
		Usage:          "Global admins only. Changes the name or description, a field left out keeping its value (a name another group has answers 409, one of only spaces 422). memberUserIds replaces every manual membership and roleAssignments every role assignment of the group, which is why a call that passes either (even empty or null) needs confirm=true. Memberships an OIDC or LDAP claim synced or an identity provider set over SCIM stay, and that provider may set the group's name again on its next update. An unknown user, role or environment answers 400 and 409 means no global administrator would remain, both with nothing changed. Returns the group with its counts.",
		RelatedActions: []string{ActionGet, ActionMembersSet, ActionRoleAssignmentsSet},
		ConfirmNote:    &toolutil.ConfirmNote{Text: updateAccessConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id":                              {Description: groupIDNote, Example: exampleGroupID},
			"name":                            {Description: "New display name, up to 100 characters, trimmed. Left out, the name stays, and one of only spaces answers 422.", Example: exampleGroupName},
			"description":                     {Description: "New description, up to 500 characters. Left out, it stays, and an empty string clears it.", Example: exampleDescription},
			"memberUserIds":                   {Description: "Every manual member the group should have after the call: a manual member left out leaves it, an empty or null list removes them all. " + memberIDsNote, Example: []any{exampleUserID}},
			"roleAssignments":                 {Description: "Every role assignment the group should grant after the call, one item per role and scope (repeats are dropped): an assignment left out is removed, an empty or null list removes them all. Start from `group.role_assignments_get` to keep them."},
			"roleAssignments[].roleId":        {Description: roleIDNote, Example: exampleBuiltInRoleID},
			"roleAssignments[].environmentId": {Description: envIDNote, Example: exampleEnvironmentID},
			"roleAssignments[].resourceType":  {Description: resTypeNote, Example: "project"},
			"roleAssignments[].resourceId":    {Description: resIDNote, Example: exampleProjectID},
		},
		Example:     map[string]any{"id": exampleGroupID, "description": exampleDescription},
		NoNextSteps: "The answer is the updated group, and its members' permissions change from their next request because Arcane drops their cached permissions.",
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "memberUserIds", Present: true},
			{Param: "roleAssignments", Present: true},
		},
	},
	ActionDelete: {
		Usage:          "Global admins only. Deletes a group with its memberships, role assignments and IdP claim mappings, so its members lose the permissions it granted. Answers 409, deleting nothing, when that would leave no global administrator.",
		RelatedActions: []string{ActionList, ActionGet, ActionMembersGet},
		ConfirmNote:    &toolutil.ConfirmNote{Text: deleteConfirmNote},
		Params:         map[string]toolutil.ParamNote{"id": {Description: groupIDNote, Example: exampleGroupID}},
		Example:        map[string]any{"id": exampleGroupID},
		NoNextSteps:    "The answer is only a confirmation message: the group and what it granted are gone.",
	},
	ActionMembersGet: {
		Usage:          "The members of a group, ordered by username, each with userId, username, displayName, email, createdAt and source: manual, or oidc or ldap for a membership a directory claim synced, or scim for one an identity provider set over SCIM. A user who is both a manual and a synced member is listed once per source. Needs groups:read granted globally.",
		RelatedActions: []string{ActionMembersSet, ActionGet, "user.get"},
		Params:         map[string]toolutil.ParamNote{"id": {Description: groupIDNote, Example: exampleGroupID}},
		Example:        map[string]any{"id": exampleGroupID},
		NextSteps:      []string{"To add or remove a member, send the userId of every manual member to keep, with the change, to `group.members_set`."},
	},
	ActionMembersSet: {
		Usage:          "Global admins only. Replaces every manual membership of the group with userIds: a user left out leaves the group, an empty or null list removes every manual member. Memberships an OIDC or LDAP claim synced or an identity provider set over SCIM stay: change those in the directory or the provider. An unknown user answers 400, and 409 means no global administrator would remain, both with nothing changed. Returns the group's resulting member list, synced members included.",
		Aliases:        []string{"add user to group", "remove user from group", "group members"},
		RelatedActions: []string{ActionMembersGet, "user.list"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: membersSetConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id":      {Description: groupIDNote, Example: exampleGroupID},
			"userIds": {Description: "Every manual member the group should have after the call. Start from the source manual items of `group.members_get` to keep them. " + memberIDsNote, Example: []any{exampleUserID}},
		},
		Example:     map[string]any{"id": exampleGroupID, "userIds": []any{exampleUserID}},
		NoNextSteps: "The answer is the group's resulting member list, and the permissions follow from each member's next request.",
	},
	ActionRoleAssignmentsGet: {
		Usage:          "The role assignments a group grants its members, ordered by roleId, each with id, roleId, source (manual: Arcane v3.3.1 creates no other), createdAt and the scope: no environmentId for a global grant, environmentId for one environment, and environmentId with resourceType and resourceId for one resource in it. Needs groups:read granted globally.",
		RelatedActions: []string{ActionRoleAssignmentsSet, "role.get", "role.user_assignments_get"},
		Params:         map[string]toolutil.ParamNote{"id": {Description: groupIDNote, Example: exampleGroupID}},
		Example:        map[string]any{"id": exampleGroupID},
		NextSteps:      []string{"To add or remove a grant, send the items of this list (roleId and scope of each) with the change to `group.role_assignments_set`, which replaces every assignment of the group."},
	},
	ActionRoleAssignmentsSet: {
		Usage:          "Global admins only. Replaces every role assignment of the group with assignments, one item per role and scope: roleId alone for a global grant, with environmentId for one environment, and with resourceType and resourceId too for one project, container, volume, network, image or GitOps sync in it. An empty or null list removes them all. An unknown role or environment, or an incomplete resource scope, answers 400, and 409 means no global administrator would remain, both with nothing changed. Returns the group's resulting assignments.",
		Aliases:        []string{"grant role to group", "group permissions"},
		RelatedActions: []string{ActionRoleAssignmentsGet, "role.list", "environment.list"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: rolesSetConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id":                          {Description: groupIDNote, Example: exampleGroupID},
			"assignments":                 {Description: "Every role assignment the group should grant after the call, one item per role and scope (repeats are dropped). Start from `group.role_assignments_get` to keep the current ones."},
			"assignments[].roleId":        {Description: roleIDNote, Example: exampleBuiltInRoleID},
			"assignments[].environmentId": {Description: envIDNote, Example: exampleEnvironmentID},
			"assignments[].resourceType":  {Description: resTypeNote, Example: "project"},
			"assignments[].resourceId":    {Description: resIDNote, Example: exampleProjectID},
		},
		Example: map[string]any{"id": exampleGroupID, "assignments": []any{
			map[string]any{"roleId": exampleBuiltInRoleID},
			map[string]any{"roleId": exampleBuiltInRoleID, "environmentId": exampleEnvironmentID, "resourceType": "project", "resourceId": exampleProjectID},
		}},
		NoNextSteps: "The answer is the group's resulting assignments, which apply to its members from their next request.",
	},
	ActionIdpMappingList: {
		Usage:          "Global admins only. The mappings from an OIDC or LDAP group claim value to a group, ordered by claimValue, each with id, claimValue, groupId and source (manual: Arcane v3.3.1 creates no other). groupId narrows the list to one group.",
		RelatedActions: []string{ActionIdpMappingCreate, ActionIdpMappingDelete, "oidc.role_mapping_list"},
		Params: map[string]toolutil.ParamNote{
			"groupId": {Description: "ID of a group, from `group.list`, to list only its mappings. An ID that matches no group gives an empty list, not an error.", Example: exampleGroupID},
		},
		Example:   map[string]any{"groupId": exampleGroupID},
		NextSteps: []string{"Remove a mapping with `group.idp_mapping_delete` and its id."},
	},
	ActionIdpMappingCreate: {
		Usage:          "Global admins only. Maps a group claim value (claimValue) to a group (groupId): a user whose claims carry the value, compared trimmed and without regard to case, joins the group as a member of source oidc at each OIDC sign-in, or of source ldap at the next LDAP sync (user.ldap_sync or the scheduled one). OIDC reads the claim the oidcGroupsClaim setting names (groups by default), LDAP the name attribute of the user's directory groups. One value can map to several groups and a group can have several values, but the same pair twice, claimValue compared trimmed, answers 409 Group IdP mapping already exists (since Arcane v3.4.2).",
		Aliases:        []string{"map oidc group", "map ldap group"},
		RelatedActions: []string{ActionIdpMappingList, ActionMembersGet, "user.ldap_sync", "oidc.role_mapping_list"},
		Params: map[string]toolutil.ParamNote{
			"claimValue": {Description: "The group name as the directory sends it, for example an entry of the OIDC groups claim or an LDAP group's cn. Arcane trims it and needs it non-empty (400 otherwise).", Example: exampleClaimValue},
			"groupId":    {Description: "ID of the group the matching users join, from `group.list`. Arcane needs it although the schema marks it optional, and an ID that matches no group answers 400.", Example: exampleGroupID},
		},
		Example:   map[string]any{"groupId": exampleGroupID, "claimValue": exampleClaimValue},
		NextSteps: []string{"Members join at their next sign-in, or for LDAP at `user.ldap_sync`: check them with `group.members_get`."},
	},
	ActionIdpMappingDelete: {
		Usage:          "Global admins only. Deletes an IdP claim mapping by id (from group.idp_mapping_list). The memberships it brought stay until each user's next OIDC sign-in or the next LDAP sync. An unknown id answers 404. Arcane refuses with 409 a mapping of source env, but v3.2.1 creates none.",
		RelatedActions: []string{ActionIdpMappingList, ActionMembersGet},
		ConfirmNote:    &toolutil.ConfirmNote{Text: mappingDeleteConfirmNote},
		Params:         map[string]toolutil.ParamNote{"id": {Description: "ID of the mapping, from `group.idp_mapping_list`. An ID that matches no mapping answers 404.", Example: exampleMappingID}},
		Example:        map[string]any{"id": exampleMappingID},
		NoNextSteps:    "The answer is only a confirmation message: memberships the mapping synced change at the next sign-in or LDAP sync.",
	},
}

// Specs returns the group domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
