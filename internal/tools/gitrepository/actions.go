// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitrepository

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, with the shapes Arcane v3.2.1 uses
// (backend/internal/gitrepo, backend/pkg/gitutil): repository IDs are
// version 4 UUIDs (uuid.New in database.BaseModel.BeforeCreate), the URL
// one of the forms gitutil.normalizeURL accepts, on a host under
// example.com and with no password in it (validateURLHasNoPassword), the
// provider one of the values of types.GitRepository's enum. The token is
// made up and opens nothing.
const (
	exampleRepositoryID   = "3f6c2a8e-9b1d-4e57-a2c4-7d8e5f1b9a03"
	exampleRepositoryName = "acme-stacks"
	exampleRepositoryURL  = "https://git.example.com/acme/stacks.git"
	exampleUsername       = "deploy-bot"
	exampleToken          = "made-up-access-token-7f3a9c41e2"
	exampleBranch         = "main"
	exampleDirectory      = "stacks/web"
	exampleDescription    = "Compose stacks of the web team"
	exampleAuthorName     = "Arcane GitOps"
	exampleAuthorEmail    = "gitops@example.com"
	exampleTimestamp      = "2026-10-02T09:15:00Z"
	exampleProvider       = "gitea"
	exampleCredentialID   = "8d05b7e1-42fa-4c96-b3d8-1a6e90c7f254" //nolint:gosec // G101: an example ID, not a credential
	exampleCredentialName = "acme-forge"
	exampleCredentialHost = "git.example.com"
)

// Actions of other domains that several actions here relate to.
const (
	actionEnvironmentSync = "environment.sync"
	actionGitOpsCreate    = "gitops.create"
)

// credentialIDNote is the credentialId of git_repository.create and update
// (gitrepo/service.go and credentials.go validateBinding,
// repositoryCredential, handler.go:135 and :185 at Arcane v3.4.1).
//
//nolint:gosec // G101: a note about a credential, not one
const credentialIDNote = "ID of a saved credential to authenticate with, from `git_repository.credential_list` or `git_repository.credential_create` (Arcane v3.4.0 or later). Send it instead of username, token and sshKey, never with them (400), and leave authType out: it is the credential's. The url must name the credential's host, with the same port, and be https:// without a user part for an http credential (http:// is refused) or ssh:// or git@host:path for an ssh one, which also refuses sshHostKeyVerification skip. Each mismatch fails with 400 naming the field."

// pushNote ends the usage of the actions that change what the remote
// environments hold: queueSync (gitrepo/handler.go:100, :155, :209 and :224
// at Arcane v3.4.1) after credential_update and a repository's create,
// update and delete, the health check in every version.
const pushNote = "Since Arcane v3.4.0 a manager pushes the change to every remote environment right away in the background (an older one with its next health check), and environment.sync pushes it to one environment and waits."

// Notes shared by git_repository.create, git_repository.update and the items
// of git_repository.sync. In Arcane v3.2.1 the save checks only a missing
// name, url or authType on create, a password in the url
// (gitrepo/service.go:137-158, :218-222), the signing key
// (encryptSigningKey) and, through Huma, provider's enum on create and
// update (types/gitops.go:15). Nothing else is checked on save: the notes
// say what Arcane does with the values at use (gitutil.getAuth,
// getSSHHostKeyCallback, normalizeURL, ParseSigningKey).
const (
	urlNote         = "Clone URL of the remote: http(s)://, ssh://, git:// or scp-like git@host:path. A URL without a scheme, such as github.com/acme/stacks.git, is used over https. A local path or another scheme is not refused on save but fails at first use, for example in `git_repository.test`. Since Arcane v3.2.1 a URL that embeds a password or token in its user part (a colon and the secret before the @ of the host) is refused with 400: send the secret as token."
	authTypeNote    = "How Arcane authenticates to the remote: none (anonymous), http (username and token as HTTP basic auth, anonymous while no token is stored) or ssh (sshKey, which every git operation then requires). With credentialId leave it out: the credential sets it, and another value fails with 400. Since Arcane v3.3.0 any other value is refused with 422, where an older Arcane saved it and treated it as none."
	usernameNote    = "User name sent with the token for HTTP basic auth when authType is http. Not used for ssh, where the SSH user comes from the url (git when the url names none)."
	hostKeyNote     = "How the remote's SSH host key is checked when authType is ssh: strict (the key must already be in known_hosts), accept_new (an unknown host is trusted and added to known_hosts, a changed key is refused) or skip (no check, insecure). Since Arcane v3.3.0 any other value is refused with 422, where an older Arcane saved it and treated it as accept_new."
	authorNameNote  = "Author name on the commits Arcane pushes to this repository (GitOps syncs in backup or bidirectional mode, `gitops.create`). Empty falls back to Arcane. Surrounding whitespace is trimmed."
	authorEmailNote = "Author email on the commits Arcane pushes to this repository (GitOps syncs in backup or bidirectional mode, `gitops.create`). Empty falls back to arcane@localhost. Surrounding whitespace is trimmed, the address is not validated."
	descriptionNote = "Free-text note on the repository, matched by the search of `git_repository.list`. Surrounding whitespace is trimmed."
	sshKeyFormat    = "Private SSH key in PEM or OpenSSH format, used when authType is ssh. It must not be passphrase-protected: Arcane passes no passphrase, so such a key fails at use."
	providerNote    = "Forge that Arcane's web UI builds links to files and commits for: github, gitlab, gitea (also Gitea forks such as Forgejo and Codeberg) or bitbucket. Empty lets the UI guess from the host name, which works only when the host names its product (github.com, gitlab.example.com), so set it for a self-hosted forge on a neutral host. Stored as given and never checked against the remote. `project.get` shows it as gitRepositoryProvider on a project a GitOps sync manages."
	// enabledNote is true since Arcane v3.2.1 (#5172): gitops/service.go:141
	// errRepositoryDisabled, refused by CreateSync (:609) and PerformSync
	// (:1051), skipped by the scheduler (:318, :364). ImportSyncs
	// (:1312-1374) calls CreateSync per item but only counts the error
	// (failedCount, errors) and answers 200 (handler.go:207-227).
	// The repository's own reads (test, branches, browse_files) never look
	// at the flag, and build/service.go:340 matches only enabled ones.
	enabledNote = "Only an enabled repository lends its credentials to image builds whose git build context URL matches its url, and since Arcane v3.2.1 `gitops.create` and `gitops.sync` refuse a disabled one with 400 repository is disabled, `gitops.import` fails that item only (failedCount and errors), and the scheduled runs of its syncs are skipped. `git_repository.test`, `git_repository.branches` and `git_repository.browse_files` work on a disabled repository."
)

// overlay refines the generated declarations of the git_repository domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          "Lists the git repository configurations of this Arcane instance (manager-wide, not per environment: the credentials Arcane uses for GitOps syncs and git build contexts), 20 per page by default, at most 100, limit -1 for all. search matches name, url and description, page with start/limit. Each item gives the id the other git_repository and gitops actions take, with url, provider, authType, enabled, credentialId when it uses a saved credential (Arcane v3.4.0 or later), and the hasToken, hasSshKey and hasSigningKey flags, which tell the repository's own secrets and not the saved credential's. Secrets are never returned.",
		RelatedActions: []string{ActionGet, ActionCreate, ActionCredentialList, "gitops.list"},
		Params: map[string]toolutil.ParamNote{
			"sort": {Description: "Field to sort by: name, url, provider, authType, username, description, enabled or createdAt. Another value is ignored and the items come in id order.", Example: "createdAt"},
		},
		Example:   map[string]any{"search": "stacks", "limit": 50},
		NextSteps: []string{"Pass an item's id to `git_repository.test` or `git_repository.branches`, or as repositoryId to `gitops.create`."},
	},
	ActionGet: {
		Usage:          "Reads one repository configuration by id (from git_repository.list or git_repository.create): name, url, provider, authType, username, sshHostKeyVerification, commit author, enabled, credentialId when it uses a saved credential (Arcane v3.4.0 or later) and the hasToken, hasSshKey and hasSigningKey flags. A repository with a credentialId keeps no token or SSH key of its own, so hasToken and hasSshKey are false while it still authenticates. The stored token, SSH key and signing key are never returned. An unknown id fails with 404.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionTest, ActionCredentialList},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the repository configuration, from `git_repository.list` or `git_repository.create`.", Example: exampleRepositoryID},
		},
		Example:     map[string]any{"id": exampleRepositoryID},
		NoNextSteps: "The answer is the repository's stored configuration without secrets, nothing in it calls for a follow-up action.",
	},
	ActionCreate: {
		Usage:          "Registers a git repository on this Arcane instance (manager-wide, not per environment). Requires name, url and either authType (none, http or ssh) or credentialId, a saved credential that several repositories share (Arcane v3.4.0 or later): a missing one, a url that embeds a password, or a signingKey that does not parse or unlock fails with 400 naming the field. For http pass username and token (never in the url). For ssh pass sshKey and optionally sshHostKeyVerification (strict, accept_new (default) or skip). With credentialId pass none of them. Optional commitAuthorName/commitAuthorEmail (default Arcane <arcane@localhost>) and an armored OpenPGP signingKey (+ signingKeyPassphrase) apply to commits Arcane pushes, provider tunes the web UI's links, and enabled defaults to true. Nothing is contacted on save, so run git_repository.test next. Names are not unique. The result's id feeds gitops.create (repositoryId). " + pushNote,
		Aliases:        []string{"add git repo", "connect github repository"},
		RelatedActions: []string{ActionTest, ActionBranches, ActionCredentialCreate, actionGitOpsCreate, actionEnvironmentSync},
		Params: map[string]toolutil.ParamNote{
			"name":                   {Description: "Display name of the repository configuration, matched by the search of `git_repository.list`. Names need not be unique, but `gitops.import` finds the repository by name and takes the first match, so keep names distinct when you import. Surrounding whitespace is trimmed.", Example: exampleRepositoryName},
			"url":                    {Description: urlNote, Example: exampleRepositoryURL},
			"authType":               {Description: authTypeNote, Example: "http"},
			"username":               {Description: usernameNote, Example: exampleUsername},
			"token":                  {Description: "Access token or password for HTTP basic auth, used when authType is http. Stored encrypted and never returned: hasToken in the answer shows that one is stored.", Example: exampleToken},
			"sshKey":                 {Description: sshKeyFormat + " Stored encrypted and never returned: hasSshKey shows that one is stored."},
			"sshHostKeyVerification": {Description: hostKeyNote + " Defaults to accept_new when left out or empty.", Example: "strict"},
			"commitAuthorName":       {Description: authorNameNote, Example: exampleAuthorName},
			"commitAuthorEmail":      {Description: authorEmailNote, Example: exampleAuthorEmail},
			"signingKey":             {Description: "ASCII-armored OpenPGP private key that signs the commits Arcane pushes. Checked on save together with signingKeyPassphrase: a key that does not parse, holds no private key or does not unlock fails with 400. Stored encrypted and never returned: hasSigningKey shows that one is stored."},
			"signingKeyPassphrase":   {Description: "Passphrase that unlocks signingKey when the key is protected, checked with it on save. Ignored without a signingKey. Stored encrypted and never returned."},
			"description":            {Description: descriptionNote, Example: exampleDescription},
			"provider":               {Description: providerNote + " Left out, it is empty.", Example: exampleProvider},
			"enabled":                {Description: "Defaults to true. " + enabledNote},
			"credentialId":           {Description: credentialIDNote, Example: exampleCredentialID},
		},
		Example: map[string]any{
			"name": exampleRepositoryName, "url": exampleRepositoryURL, "authType": "http",
			"username": exampleUsername, "token": exampleToken, "description": exampleDescription,
		},
		NextSteps: []string{
			"Arcane contacts nothing on save: run `git_repository.test` with the returned id to check the url and credentials.",
			"Pass the returned id as repositoryId to `gitops.create`, with a branch from `git_repository.branches`.",
		},
	},
	ActionUpdate: {
		// UpdateRepository (gitrepo/service.go at v3.4.1) writes the token,
		// SSH key and signing key sent over the stored ones, and empties
		// username, token and SSH key when it binds a credential. No route
		// returns them (D10, as credential_update). username is readable.
		Usage:          "Partial update of a repository configuration by id (from git_repository.list): only the fields sent change. Sending token, sshKey or signingKey as an empty string clears it, and binding a saved credential with credentialId (since Arcane v3.4.0) erases the stored username, token and SSH key. A repository with a saved credential refuses a token, username or sshKey of its own (400) until credentialId null or an empty string, which may go in the same call, detaches it, and its secret is changed for every repository at once with git_repository.credential_update. No action can read a stored secret back, so a call with token, sshKey, signingKey, signingKeyPassphrase or credentialId needs confirm=true, while any other change does not. Changing url while a token or SSH key is stored fails with 400 (Changing repository URL requires re-entering the token, or the sshKey) unless that credential is sent in the same call, and a url that embeds a password fails with 400 too. enabled false keeps the repository out of image builds and, since Arcane v3.2.1, out of GitOps syncs (refused or skipped). An unknown id fails with 404. Returns the updated repository. Re-run git_repository.test after changing credentials. " + pushNote,
		Aliases:        []string{"rotate git token", "disable git repository"},
		RelatedActions: []string{ActionGet, ActionTest, ActionCredentialList, ActionCredentialUpdate, actionEnvironmentSync},
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "token", Present: true},
			{Param: "sshKey", Present: true},
			{Param: "signingKey", Present: true},
			{Param: "signingKeyPassphrase", Present: true},
			{Param: "credentialId", Present: true},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The stored secrets cannot be read back: a token, key or passphrase sent replaces the stored one (an empty one clears it), and binding a saved credential erases the repository's own username, token and SSH key. GitOps syncs and image builds then use the new ones.",
			// The host the new secrets go to.
			Values: []string{"url"},
		},
		Params: map[string]toolutil.ParamNote{
			"id":                     {Description: "ID of the repository configuration to change, from `git_repository.list` or `git_repository.create`.", Example: exampleRepositoryID},
			"name":                   {Description: "New display name of the repository configuration. Names need not be unique, but `gitops.import` finds the repository by name and takes the first match, so keep names distinct when you import. Surrounding whitespace is trimmed.", Example: exampleRepositoryName},
			"url":                    {Description: urlNote + " Changing it while a token or SSH key is stored fails with 400 unless that credential is sent in the same call (an empty string counts, and clears it).", Example: exampleRepositoryURL},
			"authType":               {Description: authTypeNote, Example: "ssh"},
			"username":               {Description: usernameNote, Example: exampleUsername},
			"token":                  {Description: "New access token or password for HTTP basic auth, used when authType is http. An empty string clears the stored token, leaving it out keeps it. Stored encrypted and never returned.", Example: exampleToken},
			"sshKey":                 {Description: sshKeyFormat + " An empty string clears the stored key, leaving it out keeps it. Stored encrypted and never returned."},
			"sshHostKeyVerification": {Description: hostKeyNote, Example: "strict"},
			"commitAuthorName":       {Description: authorNameNote, Example: exampleAuthorName},
			"commitAuthorEmail":      {Description: authorEmailNote, Example: exampleAuthorEmail},
			"signingKey":             {Description: "New ASCII-armored OpenPGP private key that signs the commits Arcane pushes, checked on save with signingKeyPassphrase (the one sent, else the stored one): a key that does not parse or unlock fails with 400. An empty string clears the key and its passphrase, leaving it out keeps it."},
			"signingKeyPassphrase":   {Description: "New passphrase of the signing key, checked on save against the signingKey sent or the stored one. An empty string means no passphrase, which fails with 400 for a protected key. Leaving it out keeps the stored passphrase."},
			"description":            {Description: descriptionNote + " An empty string empties it, leaving it out keeps it.", Example: exampleDescription},
			"provider":               {Description: providerNote + " An empty string clears it, leaving it out keeps it.", Example: exampleProvider},
			"enabled":                {Description: enabledNote + " Leaving it out keeps the current value."},
			"credentialId":           {Description: credentialIDNote + " Binding one erases the username, token and SSH key stored in the repository itself, so it needs confirm=true. null or an empty string detaches the one in use, which leaves authType none unless authType is sent too (with its token or sshKey), and leaving it out keeps it.", Example: exampleCredentialID},
		},
		Example:   map[string]any{"id": exampleRepositoryID, "token": exampleToken},
		NextSteps: []string{"Saving contacts nothing: after changing url or credentials, run `git_repository.test` to check them."},
	},
	ActionDelete: {
		// DeleteRepository (backend/internal/gitrepo/service.go and
		// handler.go:158-170 at Arcane v3.3.1, #5249): 404 for an unknown id,
		// then every remote environment with an access token is asked
		// (EnvironmentService.CheckGitRepositoryReferences,
		// environment/service.go:1391-1400), then the local syncs, each
		// refusal a 409 with its own message.
		Usage:          "Deletes a repository configuration by id (from git_repository.list), with its stored token, SSH key and signing key. Since Arcane v3.3.0 it is refused with 409 while a GitOps sync uses it, on this instance (repository is used by sync configuration(s)) or on any remote environment (still referenced by environment <name>), and while a remote environment cannot be asked (cannot verify git repository references on environment <name>, restore connectivity before deleting). Find the syncs with gitops.list with repositoryId=<id> on each environment and remove them with gitops.delete first. An unknown id gives 404 Failed to delete git repository. An Arcane older than v3.3.0 checks only this instance's syncs, answers that refusal with the generic Failed to delete git repository, and the next push to each agent then deletes the agent's copy with the GitOps syncs that use it. A saved credential the repository used stays (git_repository.credential_delete). " + pushNote,
		RelatedActions: []string{ActionList, "gitops.list", "gitops.delete", ActionCredentialDelete, actionEnvironmentSync},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The token, SSH key and signing key stored in the repository go with the configuration and Arcane keeps no copy (a saved credential it used stays). The next push to each agent, in the background since Arcane v3.4.0, deletes the agent's copy too.",
		},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the repository configuration to delete, from `git_repository.list`.", Example: exampleRepositoryID},
		},
		Example:     map[string]any{"id": exampleRepositoryID},
		NoNextSteps: "The answer is only a confirmation message: the configuration and its stored credentials are gone and nothing carries over.",
	},
	// The saved credentials of Arcane v3.4.0: backend/internal/gitrepo/
	// credentials.go at v3.4.1 (encryptCredential, SaveCredential,
	// DeleteCredential) and handler.go:75-108.
	ActionCredentialList: {
		Usage:          "Lists the Git credentials saved on this Arcane instance (manager-wide, by name, not paged), which repositories share by sending their id as credentialId to git_repository.create or git_repository.update: id, name, host, authType (http or ssh), repositoryCount (how many repositories use it) and updatedAt. The username, token and SSH key are never returned. A credential a manager pushed to this instance is listed too, with the id it has on the manager, but cannot be changed or deleted here (404 and 409). Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"saved git credentials", "git logins"},
		RelatedActions: []string{ActionCredentialCreate, ActionCredentialUpdate, ActionCredentialDelete, ActionCredentialPublicKey, ActionList},
		NextSteps: []string{
			"Bind one to a repository on its host by passing its id as credentialId to `git_repository.create` or `git_repository.update`.",
			"To see which repositories use one, look for its id as credentialId in `git_repository.list`.",
		},
	},
	ActionCredentialCreate: {
		Usage:          "Saves a Git credential that several repositories can share, bound to one host. name, host and authType are required: with http a token (and a username when the forge asks for one), with ssh an unencrypted or passphrase-protected private key in sshKey. A field of the other method, a host with a scheme or a path, or a key that does not parse or unlock fails with 400 naming the field, and a name already used with 409. Nothing is contacted: bind the returned id to a repository with credentialId and run git_repository.test. An http credential is only ever sent over https://, so a forge reached over plain http needs the token in the repository itself. A remote environment receives the credential with the first repository that uses it. The secrets are stored encrypted and never returned. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"add git credential", "save git token"},
		RelatedActions: []string{ActionCredentialList, ActionCredentialPublicKey, ActionUpdate, ActionCreate, ActionTest},
		Params: map[string]toolutil.ParamNote{
			"name":             {Description: "Name of the credential, unique on this instance.", Example: exampleCredentialName},
			"host":             {Description: "Exact host the credential is sent to, with no scheme, path or wildcard, such as git.example.com or git.example.com:8443. Name the port when the repository url does, because host and port must both match the url's. It cannot change later.", Example: exampleCredentialHost},
			"authType":         {Description: "http (username and token over HTTPS) or ssh (sshKey). It cannot change later.", Example: "http"},
			"username":         {Description: "User name sent with the token when authType is http. Refused with ssh. Stored encrypted and never returned.", Example: exampleUsername},
			"token":            {Description: "Access token or password, required when authType is http and refused with ssh. Stored encrypted and never returned.", Example: exampleToken},
			"sshKey":           {Description: "Private SSH key in PEM or OpenSSH format, required when authType is ssh and refused with http. Stored encrypted and never returned."},
			"sshKeyPassphrase": {Description: "Passphrase of sshKey when the key is protected, checked on save. Stored encrypted and never returned."},
		},
		Example: map[string]any{"name": exampleCredentialName, "host": exampleCredentialHost, "authType": "http", "username": exampleUsername, "token": exampleToken},
		NextSteps: []string{
			"For an ssh credential, `git_repository.credential_public_key` with the returned id gives the public key to register on the git host (Arcane v3.5.0 or later).",
			"Pass the returned id as credentialId to `git_repository.create` or `git_repository.update`, then check it with `git_repository.test`.",
		},
	},
	// CredentialPublicKey (gitrepo/credentials.go:112 at Arcane v3.5.0):
	// looks the id up among the ssh credentials only, derives the key from
	// the stored one (ssh.MarshalAuthorizedKey, no comment) and answers the
	// same 404 for an unknown id and an http credential.
	ActionCredentialPublicKey: {
		Usage:          "Reads the public half of a saved SSH credential by id (from git_repository.credential_list, an item whose authType is ssh), to register it as a deploy key on the git host. The answer is one line in OpenSSH authorized_keys format, the key type and the base64 key without a comment. Arcane derives it from the stored private key, which is never returned, so after git_repository.credential_update sends another sshKey the answer is the new key's. An unknown id and an http credential both fail with 404 SSH credential not found, and an sshKey kept in a repository itself has no such action. Needs Arcane v3.5.0 or later.",
		Aliases:        []string{"deploy key", "ssh public key", "id_ed25519.pub", "authorized_keys line"},
		RelatedActions: []string{ActionCredentialList, ActionCredentialCreate, ActionCredentialUpdate, ActionTest},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of a saved credential whose authType is ssh, from `git_repository.credential_list` or `git_repository.credential_create`. An http credential fails with 404, as an unknown ID does.", Example: exampleCredentialID},
		},
		Example: map[string]any{"id": exampleCredentialID},
		NextSteps: []string{
			"Add the line as a deploy key of the repository, or as an SSH key of the account, on the git host, with write access when a GitOps sync pushes there. Then check it with `git_repository.test` on a repository that uses the credential.",
		},
	},
	ActionCredentialUpdate: {
		Usage:          "Changes a saved Git credential by id (from git_repository.credential_list): only the fields sent change, and a new secret applies at once to every repository that uses the credential. A manager then pushes it to every remote environment in the background (environment.sync pushes to one and waits). The stored secret cannot be read back, so a call with username, token, sshKey or sshKeyPassphrase needs confirm=true, while one that only renames it does not. host and authType cannot change (400, create another credential), a name already used fails with 409, and an unknown id or one a manager pushed to this instance with 404. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"rotate git credential", "change saved git token"},
		RelatedActions: []string{ActionCredentialList, ActionTest, ActionCredentialCreate, actionEnvironmentSync},
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "username", Present: true},
			{Param: "token", Present: true},
			{Param: "sshKey", Present: true},
			{Param: "sshKeyPassphrase", Present: true},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The values sent replace the stored ones, which nobody can read back, for every repository that uses this credential.",
		},
		Params: map[string]toolutil.ParamNote{
			"id":               {Description: "ID of the credential to change, from `git_repository.credential_list`.", Example: exampleCredentialID},
			"name":             {Description: "New name of the credential, unique on this instance.", Example: exampleCredentialName},
			"host":             {Description: "Leave it out: the host cannot change, and another value fails with 400.", Example: exampleCredentialHost},
			"authType":         {Description: "Leave it out: the method cannot change, and another value fails with 400.", Example: "http"},
			"username":         {Description: "New user name of an http credential, an empty string for none. Left out, the stored one is kept, and an ssh credential refuses one with 400.", Example: exampleUsername},
			"token":            {Description: "New access token or password of an http credential. Left out, the stored one is kept, and an empty one fails with 400.", Example: exampleToken},
			"sshKey":           {Description: "New private SSH key of an ssh credential. Left out, the stored one is kept. It is checked with the passphrase sent or stored: send sshKeyPassphrase too when that changes."},
			"sshKeyPassphrase": {Description: "New passphrase of the SSH key, an empty string for a key without one. Left out, the stored one is kept."},
		},
		Example:   map[string]any{"id": exampleCredentialID, "token": exampleToken},
		NextSteps: []string{"Saving contacts nothing: check the new secret with `git_repository.test` on a repository that uses it."},
	},
	ActionCredentialDelete: {
		Usage:          "Deletes a saved Git credential by id (from git_repository.credential_list) with its secret, of which Arcane keeps no copy. It is refused with 409 while a repository uses it (repositoryCount is not 0) and for a credential a manager pushed to this instance: first bind those repositories to another credential, or detach them with credentialId null, with git_repository.update (git_repository.list shows the credentialId of each). An unknown id fails with 404. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"remove git credential"},
		RelatedActions: []string{ActionCredentialList, ActionUpdate, ActionCredentialCreate},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the credential to delete, from `git_repository.credential_list`.", Example: exampleCredentialID},
		},
		Example:     map[string]any{"id": exampleCredentialID},
		NoNextSteps: "The answer is only a confirmation message: the credential and its secret are gone and nothing carries over.",
	},
	ActionTest: {
		Usage:          "Checks that Arcane can reach and authenticate to the repository (optionally a branch) with the stored credentials. It does a shallow clone of branch (the remote default when omitted) and discards it, within gitOperationTimeout (300 s by default). Success returns 'Connection successful', failure a 400 carrying the git error (e.g. authentication required), and an unknown id a 404 (400 on an Arcane older than v3.5.0). Each run on a known id records a success or error event (event.list). With authType ssh and accept_new, the key of a host seen for the first time is added to Arcane's known_hosts. Works on a disabled repository too. id from git_repository.list.",
		RelatedActions: []string{ActionBranches, ActionUpdate, "event.list"},
		Params: map[string]toolutil.ParamNote{
			"id":     {Description: "ID of the repository configuration to test, from `git_repository.list` or `git_repository.create`. An unknown id fails with 404 (400 on an Arcane older than v3.5.0).", Example: exampleRepositoryID},
			"branch": {Description: "Branch name to clone, from `git_repository.branches` (a branch, not a tag or commit). Left out, the remote's default branch is cloned.", Example: exampleBranch},
		},
		Example:   map[string]any{"id": exampleRepositoryID, "branch": exampleBranch},
		NextSteps: []string{"The credentials work: pick a branch with `git_repository.branches` for `gitops.create`."},
	},
	ActionBranches: {
		Usage:          "Lists the remote's branches live (a remote ref listing, like git ls-remote, with the stored credentials, no clone, cut after 60 s) for the repository id from git_repository.list. branches[] holds name and isDefault, the default branch (the one the remote HEAD points to) first, then the others by name. Use a name as branch for git_repository.browse_files, git_repository.test or gitops.create. Fails with 400 when the remote is unreachable or the credentials are wrong, and with 404 when the id is unknown (400 on an Arcane older than v3.5.0).",
		RelatedActions: []string{ActionList, ActionBrowseFiles, actionGitOpsCreate},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the repository configuration whose remote is listed, from `git_repository.list` or `git_repository.create`.", Example: exampleRepositoryID},
		},
		Example:   map[string]any{"id": exampleRepositoryID},
		NextSteps: []string{"Pass a branch name to `git_repository.browse_files` to find the compose file, then to `gitops.create` as branch."},
	},
	ActionBrowseFiles: {
		Usage:          "Lists the files of one branch at a path: Arcane makes a shallow clone of branch with the stored credentials (within gitOperationTimeout, 300 s by default), lists the direct entries of path (the root when empty) and discards the clone. Each entry has name, path, type (file or directory) and size in bytes, .git left out. Pass branch (Arcane answers 400 without it), names come from git_repository.branches. A path that is a file or does not exist, an unreachable remote or wrong credentials fail with 400, and an unknown id with 404 (400 on an Arcane older than v3.5.0). Works on a disabled repository too.",
		RelatedActions: []string{ActionBranches, actionGitOpsCreate},
		Params: map[string]toolutil.ParamNote{
			"id":     {Description: "ID of the repository configuration to browse, from `git_repository.list` or `git_repository.create`.", Example: exampleRepositoryID},
			"branch": {Description: "Branch name to clone and list, from `git_repository.branches` (a branch, not a tag or commit). Required by Arcane although the schema marks it optional: without it the call fails with 400.", Example: exampleBranch},
			"path":   {Description: "Directory to list, relative to the repository root. Empty lists the root. Only its direct entries are returned (name, path, type file or directory, size in bytes), without .git. A file or a missing path fails with 400.", Example: exampleDirectory},
		},
		Example:   map[string]any{"id": exampleRepositoryID, "branch": exampleBranch, "path": exampleDirectory},
		NextSteps: []string{"To look inside a directory, call `git_repository.browse_files` again with its path. A compose file's path is the composePath for `gitops.create`."},
	},
	ActionSync: {
		// SyncRepositories and deleteUnsynced (backend/internal/gitrepo/
		// service.go:539-705 at Arcane v3.3.1, #5249): items applied one
		// by one, then the unlisted repositories no sync uses deleted in
		// one transaction and the others kept, answered with 409.
		Usage:          "Manager-to-agent push: replaces the whole repository set of the instance it runs on (the instance this server calls, manager or agent) with the given list, deleting every repository not listed. Since Arcane v3.3.0 an unlisted repository that a GitOps sync of this instance uses is kept, and the call then answers 409 (repositories [<ids>] are used by sync configuration(s) and were not deleted) after applying everything else. An Arcane older than v3.3.0 deletes it anyway, and the database deletes those syncs with it (the foreign key cascades). Listed repositories that already exist are overwritten field by field, so an omitted token, sshKey, signingKey, provider or description clears the stored one. Unlike git_repository.create, a url with a password is not refused, and no event is recorded. To push a manager's repositories to an agent use environment.sync instead.",
		RelatedActions: []string{actionEnvironmentSync, ActionList},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every repository of this instance whose id is not listed is deleted with its credentials, but one a GitOps sync of this instance uses (an Arcane older than v3.3.0 deletes that one too, with its syncs). A listed repository loses every field and credential its item leaves out. Since Arcane v3.4.0 a saved credential a manager pushed here is deleted too when credentials does not list it, unless a repository kept for a GitOps sync uses it.",
		},
		Params: map[string]toolutil.ParamNote{
			"credentials":                           {Description: "The saved credentials the listed repositories use (Arcane v3.4.0 or later), a map from credential id to the credential with its secrets in plaintext, which this instance encrypts. A manager fills it, and one pushed earlier that is missing here is deleted unless a repository kept for a GitOps sync uses it. They are saved before any repository, all or none. An id this instance created itself, or one pushed earlier with another host or authType, is refused with 400 conflicting credential."},
			"credentials{}.name":                    {Description: "Name of the credential, as `git_repository.credential_create` takes it.", Example: exampleCredentialName},
			"credentials{}.username":                {Description: "User name sent with the token, in plaintext, for a credential whose authType is http.", Example: exampleUsername},
			"credentials{}.token":                   {Description: "Access token or password in plaintext, for a credential whose authType is http. Hidden in this server's previews and questions.", Example: exampleToken},
			"credentials{}.sshKey":                  {Description: "Private SSH key in plaintext, for a credential whose authType is ssh. Hidden in this server's previews and questions."},
			"credentials{}.sshKeyPassphrase":        {Description: "Passphrase of sshKey in plaintext, when the key has one. Hidden in this server's previews and questions."},
			"repositories[].credentialId":           {Description: "ID of the saved credential the repository uses, a key of credentials, the id the manager's `git_repository.credential_list` shows. The whole call is refused with 400 invalid credential binding, before anything is applied, when credentials lacks it, when the item's authType is not the credential's or when the item also has a token or sshKey, and it is refused as well when the url is not on the credential's host and port. Left out, a stored binding is removed.", Example: exampleCredentialID},
			"repositories":                          {Description: "The complete repository set this instance holds afterwards, as a manager sends it. Every repository here whose id is not listed and that no GitOps sync uses is deleted, so an empty list (or null) deletes all those. Items are applied one by one without a transaction: a failing item stops the call after the earlier ones were applied, and then nothing is deleted."},
			"repositories[].id":                     {Description: "ID the repository keeps on this instance: the manager's own id, from `git_repository.list` on the manager. An existing id is overwritten in place, a new one is created with exactly that id.", Example: exampleRepositoryID},
			"repositories[].name":                   {Description: "Display name of the repository. Surrounding whitespace is trimmed.", Example: exampleRepositoryName},
			"repositories[].url":                    {Description: "Clone URL, in the forms `git_repository.create` accepts. Unlike there, a url that embeds a password is not refused here.", Example: exampleRepositoryURL},
			"repositories[].provider":               {Description: "Forge for the web UI's links: github, gitlab, gitea or bitbucket, or empty to guess from the host, as for `git_repository.create`. Not checked against that list here. Left out, the stored one is emptied.", Example: exampleProvider},
			"repositories[].authType":               {Description: "Authentication method: none, http or ssh, as for `git_repository.create`. Not checked here: since Arcane v3.3.0 any other value makes every git operation fail with unsupported authentication type, where an older Arcane treated it as none.", Example: "http"},
			"repositories[].username":               {Description: "User name for HTTP basic auth. Left out, the stored one is emptied.", Example: exampleUsername},
			"repositories[].token":                  {Description: "Access token in plaintext, which this instance encrypts. Left out, a stored token is cleared.", Example: exampleToken},
			"repositories[].sshKey":                 {Description: "Private SSH key in plaintext, which this instance encrypts. Left out, a stored key is cleared."},
			"repositories[].sshHostKeyVerification": {Description: "strict, accept_new or skip, as for `git_repository.create`. Left out, accept_new is stored, for a new repository and an existing one alike (an Arcane older than v3.4.0 emptied it on an existing one, which behaves the same). skip is refused with 400 on an ssh repository with a credentialId.", Example: "accept_new"},
			"repositories[].commitAuthorName":       {Description: "Author name on the commits Arcane pushes. Left out, the stored one is emptied and commits fall back to Arcane.", Example: exampleAuthorName},
			"repositories[].commitAuthorEmail":      {Description: "Author email on the commits Arcane pushes. Left out, the stored one is emptied and commits fall back to arcane@localhost.", Example: exampleAuthorEmail},
			"repositories[].signingKey":             {Description: "ASCII-armored OpenPGP private key in plaintext. Left out, a stored key is cleared. A key that does not parse or unlock with signingKeyPassphrase fails the call for a new repository, but for an existing one it silently clears the stored key."},
			"repositories[].signingKeyPassphrase":   {Description: "Plaintext passphrase of signingKey. Left out, a stored passphrase is cleared."},
			"repositories[].description":            {Description: "Free-text note on the repository. Left out, the stored description is removed.", Example: exampleDescription},
			"repositories[].enabled":                {Description: "Whether the repository is enabled, as for `git_repository.create`. Required here, with no default."},
			"repositories[].createdAt":              {Description: "Required by the schema but not read: a new repository gets the time of this call as its creation time.", Example: exampleTimestamp},
			"repositories[].updatedAt":              {Description: "Required by the schema but not read: this instance records its own update time.", Example: exampleTimestamp},
		},
		Example: map[string]any{"repositories": []any{map[string]any{
			"id": exampleRepositoryID, "name": exampleRepositoryName, "url": exampleRepositoryURL, "authType": "http",
			"username": exampleUsername, "token": exampleToken, "enabled": true,
			"createdAt": exampleTimestamp, "updatedAt": exampleTimestamp,
		}}},
		NoNextSteps: "The answer is only a confirmation message: the instance now holds exactly the listed repositories.",
	},
}

// Specs returns the git_repository domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
