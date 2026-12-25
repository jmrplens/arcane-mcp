// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"slices"
	"strings"
)

// The classes of Access, from the strongest requirement down.
const (
	// AccessAdmin needs a global administrator in Arcane.
	AccessAdmin = "admin"
	// AccessPermission needs every permission of Access.Permissions.
	AccessPermission = "permission"
	// AccessAuthenticated needs a signed-in caller, with one of
	// Access.Credentials: the route checks nothing more (Access.Note says
	// what the handler may check).
	AccessAuthenticated = "authenticated"
	// AccessPublic needs no authentication.
	AccessPublic = "public"
)

// The credentials Arcane's authentication accepts, as arcane-mcp sends
// them.
const (
	// CredentialAPIKey is a user API key in X-API-Key.
	CredentialAPIKey = "api_key"
	// CredentialEnvironmentToken is an environment access token in
	// X-API-Key.
	CredentialEnvironmentToken = "environment_token"
	// CredentialSession is a logged-in session's Bearer token
	// (ARCANE_USERNAME/ARCANE_PASSWORD).
	CredentialSession = "session"
)

// Where Arcane resolves a permission's grant for an action.
const (
	// ResolvedEnvironment: against the environment the request path
	// names, so a grant in that environment satisfies it.
	ResolvedEnvironment = "environment"
	// ResolvedGlobal: against no environment, so only a global grant
	// satisfies it (a global permission, or an environment-scoped one on
	// a route whose path names no environment).
	ResolvedGlobal = "global"
)

// Access is what Arcane requires of the credential that calls an action,
// where it registers the action's route (api/permissions.yaml, generated
// from Arcane's source, D59), and what its handler checks beyond that
// (api/permission-notes.yaml). The catalog fills it for every action
// (tools.AllSpecs); an overlay never sets it.
type Access struct {
	// Class is AccessAdmin, AccessPermission, AccessAuthenticated or
	// AccessPublic; "" only for a spec built outside the catalog.
	Class string
	// Permissions are required together (for an admin action, the ones
	// its route also names, which an administrator holds), sorted.
	Permissions []Permission
	// Credentials are the credentials Arcane takes for the action
	// (CredentialAPIKey, CredentialEnvironmentToken, CredentialSession),
	// sorted; none for AccessPublic.
	Credentials []string
	// Note is the reviewed note on what the handler checks beyond the
	// route, "" when it checks nothing more.
	Note string
	// Argument is the argument whose value chooses the permissions Arcane
	// checks (a merged ?action= operation, D59: one entry per argument
	// value), "" when one set of permissions holds for every call.
	// Permissions are then every value's.
	Argument string
	// ByValue are the permissions each value of Argument needs, by value.
	ByValue []ValuePermissions
	// WholeEnvironment says Note requires the permissions in the whole
	// environment: the hint then leaves out the resource-scoped grants
	// the route alone would take (container.counts).
	WholeEnvironment bool
}

// ValuePermissions are the permissions one value of an access's argument
// needs, by name, sorted.
type ValuePermissions struct {
	Value       string
	Permissions []string
}

// ForValue is the access of a call that passes value for the argument: its
// permissions only those that value needs, and no argument. a itself when
// it has no argument or value is none of its values.
func (a Access) ForValue(value string) Access {
	if a.Argument == "" {
		return a
	}
	for _, v := range a.ByValue {
		if v.Value != value {
			continue
		}
		out := a
		out.Argument, out.ByValue, out.Permissions = "", nil, nil
		for _, p := range a.Permissions {
			if slices.Contains(v.Permissions, p.Name) {
				out.Permissions = append(out.Permissions, p)
			}
		}
		return out
	}
	return a
}

// valueGroups are the values of the argument grouped by the permissions
// they need, in the order of each group's first value: "pause" and
// "unpause" share containers:pause.
func (a Access) valueGroups() (groups [][]string, perms []string) {
	index := map[string]int{}
	for _, v := range a.ByValue {
		key := strings.Join(v.Permissions, " ")
		i, seen := index[key]
		if !seen {
			i = len(groups)
			index[key] = i
			groups = append(groups, nil)
			perms = append(perms, key)
		}
		groups[i] = append(groups[i], v.Value)
	}
	return groups, perms
}

// Permission is one of Arcane's permissions.
type Permission struct {
	// Name is Arcane's name ("containers:list").
	Name string
	// Scope is "environment" (granted per environment) or "global", as
	// Arcane's vocabulary declares it.
	Scope string
	// Resolved is where Arcane resolves the grant for this action:
	// ResolvedEnvironment or ResolvedGlobal.
	Resolved string
	// Roles are Arcane's built-in roles that hold it (role IDs such as
	// "role_editor"), sorted.
	Roles []string
	// ResourceTypes are the types of resource a resource-scoped role
	// assignment can grant this environment permission on (Arcane v3.2.0:
	// project, container, volume, network, image, gitops), in Arcane's
	// order: such a grant passes for that resource only. Empty when only
	// an environment-wide or global grant counts.
	ResourceTypes []string
}

// The words a served access text spells each credential with.
var credentialWords = map[string]string{ //nolint:gosec // G101: words that name credentials, not credentials
	CredentialAPIKey:           "a user API key",
	CredentialEnvironmentToken: "an environment access token",
	CredentialSession:          "a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD)",
}

// credentialOrder is the order a served text names credentials in.
var credentialOrder = []string{CredentialAPIKey, CredentialEnvironmentToken, CredentialSession}

// Summary is what Arcane requires of the credential for the action, in
// one or two sentences served with it (D59): the permissions and where
// each must be granted, a global administrator, any signed-in caller or
// no authentication, then the credentials that can succeed when they are
// fewer than a reader would assume. "" for a spec built outside the
// catalog (no class). Printable ASCII without ';' (D47).
func (a Access) Summary() string {
	var s string
	switch a.Class {
	case AccessPermission:
		s = "Needs the Arcane " + a.permissionsPhrase() + "."
		if a.Argument != "" {
			s = "Needs the Arcane " + a.byValuePhrase() + "."
		}
	case AccessAdmin:
		s = "Needs an Arcane global administrator."
	case AccessAuthenticated:
		s = "Needs a signed-in Arcane caller, the route checks no permission."
	case AccessPublic:
		return "Needs no Arcane authentication."
	default:
		return ""
	}
	if c := a.credentialsSentence(); c != "" {
		s += " " + c
	}
	return s
}

// Line is Summary followed by the note on what the handler checks beyond
// the route, the access text served with the action's description on
// every surface, in find results and in arcane://tools.
func (a Access) Line() string {
	s := a.Summary()
	if s != "" && a.Note != "" {
		s += " " + a.Note
	}
	return s
}

// Tag is the access in a few words, for the one line a meta tool's
// description gives each action: the permissions joined by " + " (one
// only a global grant satisfies marked "(global)"), "global admin",
// "sign-in" or "no auth", the credentials when they are fewer than a
// reader would assume, and "see note" when the handler checks more. ""
// without a class.
func (a Access) Tag() string {
	var parts []string
	switch a.Class {
	case AccessPermission:
		names := make([]string, 0, len(a.Permissions))
		for _, p := range a.Permissions {
			n := p.Name
			if p.Resolved == ResolvedGlobal {
				n += " (global)"
			}
			names = append(names, n)
		}
		if a.Argument != "" {
			parts = append(parts, strings.Join(names, " or ")+" (by "+a.Argument+")")
			break
		}
		parts = append(parts, strings.Join(names, " + "))
	case AccessAdmin:
		parts = append(parts, "global admin")
	case AccessAuthenticated:
		parts = append(parts, "sign-in")
	case AccessPublic:
		parts = append(parts, "no auth")
	default:
		return ""
	}
	if a.restrictsCredentials() {
		names := make([]string, 0, len(a.Credentials))
		for _, c := range credentialOrder {
			if slices.Contains(a.Credentials, c) {
				names = append(names, strings.ReplaceAll(c, "_", " "))
			}
		}
		parts = append(parts, strings.Join(names, " or ")+" only")
	}
	if a.Note != "" {
		parts = append(parts, "see note")
	}
	return strings.Join(parts, ", ")
}

// Roles are the built-in roles that hold every permission of the action,
// sorted: for an admin action the administrator's only.
func (a Access) Roles() []string {
	if a.Class == AccessAdmin {
		return []string{"role_admin"}
	}
	if a.Class != AccessPermission || len(a.Permissions) == 0 {
		return nil
	}
	roles := slices.Clone(a.Permissions[0].Roles)
	for _, p := range a.Permissions[1:] {
		roles = slices.DeleteFunc(roles, func(r string) bool { return !slices.Contains(p.Roles, r) })
	}
	return roles
}

// byValuePhrase names the permission each value of the argument needs,
// and where it is granted: "permission its action argument chooses, in the
// environment it acts on: containers:kill for kill, containers:pause for
// pause or unpause, ...". Where the values' permissions are not all
// granted alike, each says where.
func (a Access) byValuePhrase() string {
	groups, _ := a.valueGroups()
	where := map[string]bool{}
	place := ""
	for _, g := range groups {
		place = a.ForValue(g[0]).placePhrase()
		where[place] = true
	}
	uniform := len(where) == 1
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		sub := a.ForValue(g[0])
		names := make([]string, 0, len(sub.Permissions))
		for _, p := range sub.Permissions {
			names = append(names, p.Name)
		}
		part := joinWords(names, "and")
		if !uniform {
			part += " " + sub.placePhrase()
		}
		parts = append(parts, part+" for "+joinWords(g, "or"))
	}
	s := "permission its " + a.Argument + " argument chooses"
	if uniform {
		s += ", " + place
	}
	return s + ": " + strings.Join(parts, ", ")
}

// placePhrase is where a's permissions are granted, as permissionsPhrase
// words it, without their names: "in the environment it acts on",
// "granted globally", or both for a mixed set.
func (a Access) placePhrase() string {
	inEnv, global, envScopedGlobal := false, false, false
	for _, p := range a.Permissions {
		if p.Resolved == ResolvedGlobal {
			global = true
			if p.Scope == "environment" {
				envScopedGlobal = true
			}
			continue
		}
		inEnv = true
	}
	var parts []string
	if inEnv {
		parts = append(parts, "in the environment it acts on")
	}
	if global {
		g := "granted globally"
		if envScopedGlobal {
			g += " (its route names no environment, so a grant in one does not count)"
		}
		parts = append(parts, g)
	}
	return strings.Join(parts, " or ")
}

// permissionsPhrase names the permissions and where each is granted:
// "permission containers:delete in the environment it acts on",
// "permission environments:create granted globally", or both.
func (a Access) permissionsPhrase() string {
	var inEnv, global []string
	envScopedGlobal := false
	for _, p := range a.Permissions {
		if p.Resolved == ResolvedGlobal {
			global = append(global, p.Name)
			if p.Scope == "environment" {
				envScopedGlobal = true
			}
			continue
		}
		inEnv = append(inEnv, p.Name)
	}
	var parts []string
	if len(inEnv) > 0 {
		parts = append(parts, joinWords(inEnv, "and")+" in the environment it acts on")
	}
	if len(global) > 0 {
		g := joinWords(global, "and") + " granted globally"
		if envScopedGlobal {
			g += " (its route names no environment, so a grant in one does not count)"
		}
		parts = append(parts, g)
	}
	noun := "permission "
	if len(a.Permissions) > 1 {
		noun = "permissions "
	}
	return noun + strings.Join(parts, " and ")
}

// restrictsCredentials reports whether the action takes fewer credentials
// than a reader assumes from its class: any credential but a user API key
// with a session, or those two without an environment access token where
// nothing else says so (a global administrator or a global grant, which
// no environment token holds, do).
func (a Access) restrictsCredentials() bool {
	if a.Class == AccessPublic || len(a.Credentials) == len(credentialOrder) {
		return false
	}
	if !slices.Equal(a.Credentials, []string{CredentialAPIKey, CredentialSession}) {
		return true
	}
	if a.Class == AccessAdmin {
		return false
	}
	return !slices.ContainsFunc(a.Permissions, func(p Permission) bool { return p.Resolved == ResolvedGlobal })
}

// credentialsSentence names the credentials that can succeed when they
// are fewer than a reader assumes (restrictsCredentials), or is "".
func (a Access) credentialsSentence() string {
	if !a.restrictsCredentials() {
		return ""
	}
	words := make([]string, 0, len(a.Credentials))
	for _, c := range credentialOrder {
		if slices.Contains(a.Credentials, c) {
			words = append(words, credentialWords[c])
		}
	}
	return "Only " + joinWords(words, "or") + " can run it."
}

// joinWords joins words as prose: "a", "a and b", "a, b and c".
func joinWords(words []string, conj string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + conj + " " + words[len(words)-1]
}

// ForbiddenHint is what the action id needs, for the hint after Arcane
// answered it 403: the permissions and where each is granted, with the
// built-in roles that hold them, or a global administrator; the
// credentials that can succeed when they are fewer than assumed; what the
// handler checks beyond the route; and how an administrator grants it. It
// opens with the action's ID, for the caller to put after its own words.
// ref spells an action for the calling surface, "" when it is not served
// (RenderOptions.Ref). "" for a spec built outside the catalog.
func (a Access) ForbiddenHint(id string, ref func(string) string) string {
	need := a.needSentence(id)
	if need == "" {
		return ""
	}
	hint := []string{need}
	for _, s := range []string{a.credentialsSentence(), a.resourceSentence(), a.Note, a.grantSentence(ref)} {
		if s != "" {
			hint = append(hint, s)
		}
	}
	return strings.Join(hint, " ")
}

// needSentence says what the action id needs by its class, and for
// permissions the built-in roles that hold them all. "" for a spec built
// outside the catalog, which has no class.
func (a Access) needSentence(id string) string {
	switch a.Class {
	case AccessPermission:
		phrase := a.permissionsPhrase()
		if a.Argument != "" {
			phrase = a.byValuePhrase()
		}
		need := fmt.Sprintf("%s needs the Arcane %s.", id, phrase)
		if roles := a.Roles(); len(roles) > 0 {
			holds := "it"
			if len(a.Permissions) > 1 {
				holds = "them all"
			}
			need += fmt.Sprintf(" Built-in roles that hold %s: %s.", holds, strings.Join(roles, ", "))
		}
		return need
	case AccessAdmin:
		return id + " needs an Arcane global administrator: a user holding every permission globally, as role_admin granted globally does."
	case AccessAuthenticated:
		return id + " checks no permission on its route, so the refusal is its handler's."
	case AccessPublic:
		return id + " needs no authentication, so the refusal is about what the call passed."
	}
	return ""
}

// grantSentence says how an administrator grants what the action needs, or
// is "" when it needs no permission. ref is ForbiddenHint's.
func (a Access) grantSentence(ref func(string) string) string {
	switch a.Class {
	case AccessPermission:
		it := "it"
		if len(a.Permissions) > 1 {
			it = "them"
		}
		grant := "An Arcane administrator grants " + it + " to the user with a role assignment" + inParens(ref(GrantAction)) +
			" or to a group of the user" + inParens(ref(GroupGrantAction)) +
			", and a scoped API key holds only its own list of permissions" + inParens(ref(KeyGrantAction)) + ", within its user's."
		if slices.Contains(a.Credentials, CredentialEnvironmentToken) {
			grant += " An environment access token holds the permissions of its own environment only."
		}
		return grant
	case AccessAdmin:
		return "An Arcane administrator makes a user one by assigning role_admin globally, to the user" + inParens(ref(GrantAction)) +
			" or to a group of the user" + inParens(ref(GroupGrantAction)) +
			", and a scoped API key passes only when its own list of permissions holds every permission globally too."
	}
	return ""
}

// resourceSentence says which of the permissions, resolved in the
// environment, a resource-scoped role assignment can also grant (Arcane
// v3.2.0), and on what: "A role assignment scoped to one resource also
// counts, for that resource only: containers:read on a container or a
// project." "" when none can, or when the action's note needs the
// permissions in the whole environment.
func (a Access) resourceSentence() string {
	if a.WholeEnvironment {
		return ""
	}
	var parts []string
	for _, p := range a.Permissions {
		if p.Resolved != ResolvedEnvironment || len(p.ResourceTypes) == 0 {
			continue
		}
		kinds := make([]string, 0, len(p.ResourceTypes))
		for _, t := range p.ResourceTypes {
			article := "a "
			if strings.ContainsAny(t[:1], "aeiou") {
				article = "an "
			}
			kinds = append(kinds, article+t)
		}
		parts = append(parts, p.Name+" on "+joinWords(kinds, "or"))
	}
	if len(parts) == 0 {
		return ""
	}
	return "A role assignment scoped to one resource also counts, for that resource only: " + joinWords(parts, "and") + "."
}

// The actions an administrator grants a permission through: a role
// assignment for a user or for a group (Arcane v3.2.0), the permissions
// list of a scoped API key.
const (
	GrantAction      = "role.user_assignments_set"
	GroupGrantAction = "group.role_assignments_set"
	KeyGrantAction   = "api_key.update"
)

// inParens is " (s)", or "" for an empty s.
func inParens(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}
