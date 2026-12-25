// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package s3destination

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Actions of other domains that put a destination to use in a backup policy.
// A domain package imports no other one, so their IDs are written here.
const (
	actionBackupPoliciesUpdate     = "backup.policies_update"
	actionVolumeBackupPolicyUpdate = "volume_backup.policy_update"
)

// Example values the examples share, with the shapes Arcane v3.2.1 uses
// (backend/internal/s3, backend/pkg/s3/s3.go, types/backup.go): a
// destination ID is a random version 4 UUID (database.BaseModel
// BeforeCreate, uuid.New), the same one the backup domain's examples use,
// an endpoint is a host with an optional port (ValidateEndpoint, the scheme
// comes from useSsl), the access key pair is the one AWS documents as an
// example, and times are RFC 3339 as the destination's createdAt is
// serialized. None is a real instance or credential.
//
//nolint:gosec // G101: example values, not credentials
const (
	exampleDestinationID = "b6e2d0f4-1a3c-4e8b-9d27-5f80c4a1e963"
	exampleName          = "Offsite MinIO"
	exampleEndpoint      = "minio.example.com:9000"
	exampleBucket        = "arcane-backups"
	exampleRegion        = "us-east-1"
	exampleAWSRegion     = "eu-west-1"
	exampleAccessKeyID   = "AKIAIOSFODNN7EXAMPLE"
	exampleSecret        = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	exampleNewAccessKey  = "AKIAI44QH8DHBEXAMPLE"
	exampleNewSecret     = "je7MtGbClwBF/2Zp9Utk/h3yCo8nvbEXAMPLEKEY"
	examplePrefix        = "arcane/production"
	exampleCreatedAt     = "2026-03-14T09:26:53Z"
	exampleUpdatedAt     = "2026-05-02T17:40:11Z"
)

// accessKeySource is where an access key ID comes from: no action of the
// catalog issues it.
const accessKeySource = "issued by the S3 provider with the bucket's credentials"

// Notes on the connection settings, shared by create, update, the two tests
// and sync (backend/pkg/s3/s3.go: Normalized, Validate, ValidateEndpoint,
// EndpointURL, newClient, RusticEnvironment, and the s3_destinations table,
// whose name column is UNIQUE).
const (
	nameNote           = "Display name shown when picking a destination for backups, unique among the destinations (a name in use fails with 400). Surrounding spaces are trimmed and an empty or blank name is refused."
	bucketNote         = "Name of a bucket that already exists on the S3 service. Arcane never creates it, so the connection test fails without it."
	endpointNote       = "Host, with an optional port, of an S3-compatible service such as MinIO or Ceph. Leave it out for AWS S3. An http:// or https:// prefix is replaced by the scheme useSsl picks, and any other scheme, credentials, a query or a fragment in it are refused. storage.googleapis.com with useSsl true gets the signing Google Cloud Storage needs. The backup helper containers on the Docker host must reach it too, not only Arcane."
	regionNote         = "Region of the bucket, such as eu-west-1. Required for AWS S3 (no endpoint). With an endpoint it may be empty, and Arcane then signs requests for us-east-1."
	accessKeyIDNote    = "Access key ID of credentials allowed to read, write, list and delete objects in the bucket, paired with secretAccessKey."
	prefixNote         = "Folder inside the bucket under which Arcane keeps its backup repositories and writes the connection test object. Slashes around it are dropped. Left out or empty, the bucket root is used."
	useSslNote         = "true reaches the endpoint over https, false over plain http. It only matters with an endpoint: AWS S3 without one is always reached over https. Left out, it is false."
	forcePathStyleNote = "true puts the bucket in the request path, as MinIO and most self-hosted services need. false uses virtual-hosted style (the bucket as a subdomain of the endpoint), the AWS S3 default. Left out, it is false."
)

// Notes specific to s3_destination.update, a PATCH that changes only the
// fields sent (backend/internal/s3/handler.go update: SubmittedFields,
// MergeS3Destination, TestS3Destination before saving, service.go
// UpdateS3Destination: the fresh-secret rule and the in-use lock on
// endpoint, bucket, region and prefix, which also asks remote environments).
const (
	keptSuffix            = " Left out, the stored value is kept."
	secretSuffix          = " Changing it needs secretAccessKey in the same call (400 otherwise)."
	lockedSuffix          = " It cannot change while the destination is in use here or on a remote environment, nor while a remote environment cannot be asked (see `s3_destination.usage`)."
	updateRotationNote    = "New secret access key paired with accessKeyId. Left out or empty, the stored secret is kept, which is allowed only while endpoint, bucket, region, accessKeyId, useSsl and forcePathStyle keep their stored values: changing any of them without it fails with 400. Stored encrypted, never returned."
	updateClearedEndpoint = "Host, with an optional port, of an S3-compatible service, with the same rules as on `s3_destination.create`. An empty string clears it, turning the destination into AWS S3, which then needs a region." + keptSuffix
	updatePrefixNote      = "Folder inside the bucket under which Arcane keeps its backup repositories. Slashes around it are dropped and an empty string moves it to the bucket root." + keptSuffix
)

// Notes specific to s3_destination.test, whose body is optional: with none
// the saved settings are tested, while a body is a whole configuration that
// is not merged with the saved one (service.go TestS3Destination:
// destinationConfiguration of the body alone, the stored secret only for an
// empty one with the same connection fields).
const (
	testNeededSuffix   = " Needed once any setting is sent, as the saved value is not used then."
	testOptionalSuffix = " Left out while other settings are sent, it counts as empty, not as the saved value."
	testFalseSuffix    = " Left out while other settings are sent, it counts as false, not as the saved value."
	testSecretNote     = "Secret access key to test with. Left out or empty, the stored secret is used, which is allowed only while endpoint, bucket, region, accessKeyId, useSsl and forcePathStyle equal the saved ones (400 otherwise). Nothing is stored."
)

// overlay refines the generated declarations of the s3_destination domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage: "Paged list of the saved S3 destinations (manager-wide, not per environment). search matches name, endpoint, bucket, region and prefix, " +
			"start/limit page it (limit defaults to 20, at most 100, -1 for all). Each item's id is the s3DestinationId that the backup, volume_backup and " +
			"project_backup actions and their policies take. Secrets are never returned, only secretConfigured. " +
			"For the whole list sorted by name without paging use s3_destination.options.",
		RelatedActions: []string{ActionGet, ActionOptions, ActionCreate},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Substring matched against name, endpoint, bucket, region and prefix (not accessKeyId). Empty lists every destination.", Example: "minio"},
			"sort":   {Description: "Field to sort by: name, endpoint, bucket, region, accessKeyId, prefix, useSsl, forcePathStyle or createdAt. Any other value, updatedAt included, leaves the order by id, which is arbitrary.", Example: "createdAt"},
			"limit":  {Description: "Page size, default 20 and at most 100 (a larger value gives 100). -1 returns every destination in one page."},
		},
		Example:   map[string]any{"search": "minio", "sort": "createdAt", "order": "desc"},
		NextSteps: []string{"Pass an item's id as s3DestinationId to `backup.create`, `volume_backup.create` or `project_backup.create`, or to a policy (`backup.policies_update`, `volume_backup.policy_update`, `project_backup.policies_update`) to store backups there.", "Pass an item's id as id to `s3_destination.test` to check its credentials still work."},
	},
	ActionOptions: {
		Usage: "Returns every saved S3 destination as a plain array sorted by name, with no search or paging: use it to pick an " +
			"s3DestinationId for a backup or a backup policy. Secrets are never returned, only secretConfigured. Use s3_destination.list to search or page.",
		RelatedActions: []string{ActionList, actionBackupPoliciesUpdate, actionVolumeBackupPolicyUpdate, "project_backup.policies_update"},
		NextSteps:      []string{"Pass an item's id as s3DestinationId to `backup.create`, `volume_backup.create` or `project_backup.create`, or to a policy (`backup.policies_update`, `backup.volume_config_update`, `backup.project_config_update`, `volume_backup.policy_update`, `project_backup.policies_update`) to store backups on that destination."},
	},
	ActionGet: {
		Usage: "id from s3_destination.list or s3_destination.options. Returns the destination's settings " +
			"(name, endpoint, bucket, region, accessKeyId, prefix, useSsl, forcePathStyle), createdAt, updatedAt and secretConfigured. " +
			"The secret access key is never returned. An unknown id fails with 404.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionUsage},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the S3 destination, from `s3_destination.list` or `s3_destination.options` (the id of an item).", Example: exampleDestinationID},
		},
		Example:   map[string]any{"id": exampleDestinationID},
		NextSteps: []string{"To change it, send only the fields to change to `s3_destination.update`, with secretAccessKey as well when endpoint, bucket, region, accessKeyId, useSsl or forcePathStyle changes."},
	},
	ActionCreate: {
		Usage: "Saves a new manager-wide S3 destination for backups. Arcane first runs the connection test (writes, reads back and deletes a temporary object under the prefix) " +
			"and refuses to save with 400 and the S3 error if it fails, so the bucket must already exist and be writable from Arcane. " +
			"Needed: name (unique, a name in use fails with 400), bucket, accessKeyId, secretAccessKey, and region unless endpoint is set (a missing one fails with 400 naming it). " +
			"Omit endpoint for AWS S3, set it with forcePathStyle true for MinIO-style servers. useSsl and forcePathStyle are false when left out. " +
			"Returns the destination with its id and secretConfigured (never the secret), and the change is then pushed to remote environments in the background.",
		Aliases:        []string{"add s3 bucket", "configure s3 backup storage"},
		RelatedActions: []string{ActionTestConfiguration, ActionList, actionBackupPoliciesUpdate, actionVolumeBackupPolicyUpdate},
		Params: map[string]toolutil.ParamNote{
			"name":            {Description: nameNote, Example: exampleName},
			"bucket":          {Description: bucketNote, Example: exampleBucket},
			"endpoint":        {Description: endpointNote, Example: exampleEndpoint},
			"region":          {Description: regionNote, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"secretAccessKey": {Description: "Secret access key paired with accessKeyId, required. Stored encrypted and never returned: answers show only secretConfigured."},
			"prefix":          {Description: prefixNote, Example: examplePrefix},
			"useSsl":          {Description: useSslNote},
			"forcePathStyle":  {Description: forcePathStyleNote},
		},
		Example: map[string]any{
			"name": exampleName, "endpoint": exampleEndpoint, "bucket": exampleBucket, "region": exampleRegion,
			"accessKeyId": exampleAccessKeyID, "secretAccessKey": exampleSecret, "prefix": examplePrefix, "useSsl": true, "forcePathStyle": true,
		},
		NextSteps: []string{"Pass the returned id as s3DestinationId to a policy (`backup.policies_update`, `volume_backup.policy_update`, `project_backup.policies_update`) or to a backup (`backup.create`, `volume_backup.create`, `project_backup.create`) to start storing backups there."},
	},
	ActionUpdate: {
		Usage: "Partial update of a saved destination by id (from s3_destination.list): only the fields sent change, and an empty string sent for endpoint or prefix clears it. " +
			"Changing endpoint, bucket, region, accessKeyId, useSsl or forcePathStyle needs secretAccessKey in the same call (400 re-enter the secret access key otherwise), " +
			"name and prefix change without it. Every update first runs the connection test on the resulting settings (it writes, reads back and deletes a probe object), " +
			"so even a rename fails with 400 while the bucket is unreachable. endpoint, bucket, region and prefix cannot change while the destination is in use, " +
			"on this instance or on any remote environment, or while a remote environment cannot be asked (400). " +
			"A name in use fails with 400 and an unknown id with 404. Returns the updated destination, and the change is then pushed to remote environments in the background.",
		Aliases:        []string{"rotate s3 access key"},
		RelatedActions: []string{ActionGet, ActionTest, ActionUsage, ActionList},
		// A secretAccessKey replaces a stored secret no action reads back
		// (service.go UpdateS3Destination encrypts the new one over the
		// old), as registry.update's token and podman_secret.update's
		// value do (D10). An empty one keeps the stored secret, but the
		// rule cannot tell "" from a value, so it asks whenever one is
		// passed.
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "secretAccessKey", Present: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A non-empty secretAccessKey replaces the stored secret, which no action can read back. An empty one keeps the stored secret.",
		},
		Params: map[string]toolutil.ParamNote{
			"id":              {Description: "ID of the S3 destination to change, from `s3_destination.list`.", Example: exampleDestinationID},
			"name":            {Description: nameNote + keptSuffix, Example: exampleName},
			"bucket":          {Description: bucketNote + keptSuffix + secretSuffix + lockedSuffix, Example: exampleBucket},
			"endpoint":        {Description: updateClearedEndpoint + secretSuffix + lockedSuffix, Example: exampleEndpoint},
			"region":          {Description: regionNote + keptSuffix + secretSuffix + lockedSuffix, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote + keptSuffix + secretSuffix, Example: exampleNewAccessKey, ExternalID: accessKeySource},
			"secretAccessKey": {Description: updateRotationNote},
			"prefix":          {Description: updatePrefixNote + lockedSuffix, Example: examplePrefix},
			"useSsl":          {Description: "true reaches the endpoint over https, false over plain http (AWS S3 without an endpoint is always https)." + keptSuffix + secretSuffix},
			"forcePathStyle":  {Description: "true puts the bucket in the request path, as MinIO needs, false uses virtual-hosted style." + keptSuffix + secretSuffix},
		},
		Example:   map[string]any{"id": exampleDestinationID, "accessKeyId": exampleNewAccessKey, "secretAccessKey": exampleNewSecret},
		NextSteps: []string{"Remote environments get the change in the background and a failure there is only logged: `environment.sync` pushes it to one environment again."},
	},
	ActionTestConfiguration: {
		Usage: "Tests settings that are not saved yet, with the same body as s3_destination.create (secretAccessKey required). Arcane saves nothing, " +
			"but it writes, reads back and deletes a temporary .arcane-connection-test-* object under the prefix in the bucket (a failed cleanup can leave it behind), " +
			"so it counts as a change like s3_destination.test. A failed test answers 400 with the S3 error. " +
			"A passing test proves only that Arcane reaches the endpoint: backups run in helper containers on the Docker host, which must reach it too. " +
			"To test a saved destination use s3_destination.test.",
		RelatedActions: []string{ActionCreate, ActionTest},
		Params: map[string]toolutil.ParamNote{
			"name":            {Description: "Display name, only checked to be non-empty since the test saves nothing.", Example: exampleName},
			"bucket":          {Description: bucketNote, Example: exampleBucket},
			"endpoint":        {Description: endpointNote, Example: exampleEndpoint},
			"region":          {Description: regionNote, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"secretAccessKey": {Description: "Secret access key paired with accessKeyId, required, used for this test only: nothing is stored."},
			"prefix":          {Description: prefixNote, Example: examplePrefix},
			"useSsl":          {Description: useSslNote},
			"forcePathStyle":  {Description: forcePathStyleNote},
		},
		Example: map[string]any{
			"name": "AWS offsite", "bucket": "acme-arcane-backups", "region": exampleAWSRegion,
			"accessKeyId": exampleAccessKeyID, "secretAccessKey": exampleSecret, "prefix": examplePrefix, "useSsl": true, "forcePathStyle": false,
		},
		NextSteps: []string{"The settings work but nothing is saved: save them with `s3_destination.create`, which runs the same test again before storing them."},
	},
	ActionUsage: {
		Usage: "id from s3_destination.list. Returns inUse true when this Arcane instance holds a backup policy with S3 enabled on this destination " +
			"(system, volume or project, global or per volume or project, enabled or not), or a system, volume or project backup that has a copy stored on it or is still running towards it. " +
			"It checks only this instance, while s3_destination.delete and a change of endpoint, bucket, region or prefix in s3_destination.update " +
			"also ask every remote environment, so they can still be refused with inUse false. An unknown id answers inUse false, not 404.",
		Aliases:        []string{"is s3 destination in use"},
		RelatedActions: []string{ActionDelete, "backup.policies_get", "backup.volume_config_get", "backup.project_config_get", "volume_backup.policy_get", "project_backup.policies_get"},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the S3 destination, from `s3_destination.list`. Arcane does not check that it exists: an unknown id answers inUse false, not 404.", Example: exampleDestinationID},
		},
		Example: map[string]any{"id": exampleDestinationID},
		NextSteps: []string{
			"While inUse is true, turn S3 off for this destination in the policies that use it (`backup.policies_update`, `backup.volume_config_update`, `backup.project_config_update`, `volume_backup.policy_update`, `project_backup.policies_update`).",
			"Then delete the backups stored on it (`backup.delete`, `volume_backup.delete`, `project_backup.delete`) before `s3_destination.delete`.",
		},
	},
	ActionDelete: {
		Usage: "Deletes a saved destination by id (from s3_destination.list): only Arcane's record and its stored credentials, the objects in the bucket stay. " +
			"Refused with 409 while the destination is in use on this instance (see s3_destination.usage) or on any remote environment, " +
			"and while a remote environment cannot be asked (an offline agent blocks it). Turn S3 off in the policies and remove the backups stored there first. " +
			"An unknown id fails with 404. Remote environments then drop their copy in the background. " +
			"Since Arcane v3.3.0, localOnly true removes a destination whose bucket is gone without contacting it: the backups stored there need not be removed first, and instead every backup record with no local copy is deleted, here and on every remote environment, and the others keep only their local copy. " +
			"It is still refused with 409 while a backup policy uses the destination or a backup to it is running, and when a remote environment cannot be asked (environments asked before it have already dropped their records). An Arcane older than v3.3.0 ignores localOnly and deletes as without it.",
		Aliases:        []string{"remove s3 bucket"},
		RelatedActions: []string{ActionUsage, ActionList, actionBackupPoliciesUpdate, actionVolumeBackupPolicyUpdate},
		// ForgetS3Destination (backend/internal/s3/service.go at Arcane
		// v3.3.1, #5281): with localOnly the S3-only rows of
		// system_backup_runs, volume_backups and project_backups are
		// deleted and the rest lose their S3 reference, after each remote
		// environment did the same (EnvironmentService.
		// ForgetS3DestinationReferences, environment/service.go:1402-1422).
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Arcane's record of this S3 destination and its stored credentials are deleted, and remote environments drop their copy. The objects in the bucket stay. With localOnly true, every backup record kept only on this destination is deleted too, here and on every remote environment, and those backups can no longer be restored from Arcane.",
		},
		Params: map[string]toolutil.ParamNote{
			"id":        {Description: "ID of the S3 destination to delete, from `s3_destination.list`. An unknown id answers 404.", Example: exampleDestinationID},
			"localOnly": {Description: "Since Arcane v3.3.0: true removes the destination without contacting its bucket, for one whose bucket is gone. Backup records with no local copy are deleted, here and on every remote environment, and the others keep only their local copy. False or left out refuses while backups are stored there.", Example: true},
		},
		Example:     map[string]any{"id": exampleDestinationID},
		NoNextSteps: "The answer is only a confirmation message: Arcane's record is gone, the objects in the bucket stay, and Arcane pushes the change to remote environments itself.",
	},
	ActionTest: {
		Usage: "With only id, tests the saved settings with the stored secret: Arcane writes, reads back and deletes a temporary .arcane-connection-test-* object under the prefix, and saves nothing. " +
			"To test changed settings before s3_destination.update, send them with the id: a body is a whole configuration, not a patch, so every setting left out counts as empty " +
			"(nothing is merged with the saved settings), name, bucket and accessKeyId must be sent, and region too without an endpoint. " +
			"secretAccessKey may be left out to reuse the stored secret only while endpoint, bucket, region, accessKeyId, useSsl and forcePathStyle equal the saved ones (400 otherwise). " +
			"An unknown id fails with 404 and a failed test with 400 and the S3 error. " +
			"A passing test proves only that Arcane reaches the endpoint: backups run in helper containers on the Docker host, which must reach it too.",
		Aliases:        []string{"check s3 credentials"},
		RelatedActions: []string{ActionTestConfiguration, ActionGet, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"id":              {Description: "ID of the saved S3 destination, from `s3_destination.list`. With no other parameter its saved settings are tested with its stored secret.", Example: exampleDestinationID},
			"name":            {Description: "Display name, only checked to be non-empty since the test saves nothing." + testNeededSuffix, Example: exampleName},
			"bucket":          {Description: bucketNote + testNeededSuffix, Example: exampleBucket},
			"endpoint":        {Description: endpointNote + testOptionalSuffix, Example: exampleEndpoint},
			"region":          {Description: regionNote + testOptionalSuffix, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote + testNeededSuffix, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"secretAccessKey": {Description: testSecretNote},
			"prefix":          {Description: prefixNote + testOptionalSuffix, Example: examplePrefix},
			"useSsl":          {Description: "true reaches the endpoint over https, false over plain http (AWS S3 without an endpoint is always https)." + testFalseSuffix},
			"forcePathStyle":  {Description: "true puts the bucket in the request path, as MinIO needs, false uses virtual-hosted style." + testFalseSuffix},
		},
		Example:   map[string]any{"id": exampleDestinationID},
		NextSteps: []string{"A test of changed settings saved nothing: store them with `s3_destination.update`, which tests them again first."},
	},
	ActionSync: {
		Usage: "Agent-side endpoint a manager uses to push its S3 destinations, run on the instance this server calls. The list REPLACES the destinations there: " +
			"a listed id is created or overwritten (left as it is when nothing differs), and every destination not listed is deleted unless " +
			"s3_destination.delete would refuse it (in use), in which case it is kept and the call answers 400 after the rest is applied. " +
			"Items are applied one by one without a transaction: one that fails validation (id, name, bucket, accessKeyId, secretAccessKey, and region without an endpoint, are all needed) " +
			"or saving (a name another id holds) stops the call with the earlier items saved and nothing deleted. " +
			"No connection test runs, and nothing is pushed on to remote environments. To push a manager's destinations to an agent use environment.sync instead.",
		RelatedActions: []string{"environment.sync", ActionList},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every S3 destination of this instance whose id is not listed is deleted unless it is in use, and each listed id overwrites the destination stored under it, secret included.",
		},
		Params: map[string]toolutil.ParamNote{
			"destinations":                    {Description: "The complete set of S3 destinations the Arcane instance this server talks to must hold afterwards. Every destination not listed is deleted (an empty array or null deletes them all), except one still in use there. An item that fails validation or saving stops the call with the items before it already saved and nothing deleted."},
			"destinations[].id":               {Description: "ID the destination keeps, the manager's id from `s3_destination.list` run on the manager. An existing id is overwritten, a new one is created with it. Must not be empty.", Example: exampleDestinationID},
			"destinations[].createdAt":        {Description: "Creation time to store, RFC 3339, the manager's createdAt. Left out or the zero time 0001-01-01T00:00:00Z keeps the stored one, and a new destination then gets the time of the call.", Example: exampleCreatedAt},
			"destinations[].updatedAt":        {Description: "The manager's updatedAt, RFC 3339. It is never stored: a value different from the stored one only marks the destination as changed, and a new or changed destination is saved with the time of the call as its updatedAt. As that time never equals the manager's value, a destination sent with updatedAt is written again on every sync.", Example: exampleUpdatedAt},
			"destinations[].name":             {Description: "Display name, unique among the destinations of this instance: a name another id holds stops the call. Surrounding spaces are trimmed and a blank name is refused.", Example: exampleName},
			"destinations[].bucket":           {Description: "Name of the bucket on the S3 service, as the manager stores it. Sync runs no connection test, so it is not checked here.", Example: exampleBucket},
			"destinations[].endpoint":         {Description: endpointNote, Example: exampleEndpoint},
			"destinations[].region":           {Description: regionNote, Example: exampleRegion},
			"destinations[].accessKeyId":      {Description: accessKeyIDNote, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"destinations[].secretAccessKey":  {Description: "The secret access key in plain text, as the manager decrypts it to send it. Must not be empty. Stored encrypted on this instance."},
			"destinations[].secretConfigured": {Description: "Read-only flag of Arcane's answers, whether a secret is stored. Ignored here: the secretAccessKey sent is what is stored."},
			"destinations[].prefix":           {Description: prefixNote, Example: examplePrefix},
			"destinations[].useSsl":           {Description: useSslNote},
			"destinations[].forcePathStyle":   {Description: forcePathStyleNote},
		},
		Example: map[string]any{"destinations": []any{map[string]any{
			"id": exampleDestinationID, "createdAt": exampleCreatedAt, "updatedAt": exampleUpdatedAt, "name": exampleName,
			"endpoint": exampleEndpoint, "bucket": exampleBucket, "region": exampleRegion, "accessKeyId": exampleAccessKeyID,
			"secretAccessKey": exampleSecret, "prefix": examplePrefix, "useSsl": true, "forcePathStyle": true,
		}}},
		NoNextSteps: "The answer is only a confirmation message: the instance now holds exactly the destinations sent, and nothing else follows.",
	},
}

// Specs returns the s3_destination domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
