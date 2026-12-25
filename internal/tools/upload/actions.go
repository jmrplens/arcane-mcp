// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package upload

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionProjectImport consumes a project archive uploaded here. A domain
// package imports no other one, so the ID is written here.
const actionProjectImport = "project.import"

// Example values the examples share, with the shapes Arcane v3.2.1 uses
// (backend/internal/upload/service.go): an upload ID is the name of the
// session's temporary directory, 16 lowercase hex digits (uploadIDPattern),
// and a chunk is raw file bytes, here the whole of a 67-byte Dockerfile (a
// session of size 67 has one chunk, index 0, of all 67 bytes) as base64. The
// image archive is 187654321 bytes, under the 500 MiB default of the
// maxImageUploadSize setting (settings/model.go:111). None is a real session
// or file.
const (
	exampleUploadID          = "3f9a1c7e5b2d8046"
	exampleWorkspaceUploadID = "a41e07c9d2b85f63"
	exampleImageFilename     = "web-1.4.2.tar.gz"
	exampleImageSize         = 187654321
	exampleChunkSize         = 1048576
	exampleDockerfileBase64  = "RlJPTSBuZ2lueDoxLjI3LWFscGluZQpDT1BZIHNpdGUvIC91c3Ivc2hhcmUvbmdpbngvaHRtbC8KRVhQT1NFIDgwCg=="
	exampleVolumeName        = "mcpdemo_pgdata"
)

// Notes the session actions share. Permissions: upload/handler.go at Arcane
// v3.4.1, listed per action in api/permission-notes.yaml. Lifetime:
// scheduler/upload_sessions_cleanup_job.go (hourly, 24 hours) and
// upload/service.go PurgeExpiredSessions (the last write counts).
const (
	sessionKindNote = "Kind the session was created with in `upload.session_create` (its kind field). A different kind fails with 400. It also picks the permission Arcane checks on the environment: images:upload for image, volumes:upload for volume-backup (or on the session's target volume), build-workspaces:create for build-workspace, projects:create for project-archive (projects:export on the session's project also deletes it)."
	readKindNote    = "project-archive, the only kind whose file can be read back: since Arcane v3.4.0 another kind answers 403 (permission denied, that kind's uploads cannot be downloaded)."
	uploadIDNote    = "ID of the upload session, the id in the answer of `upload.session_create`, `project.export` or `volume.export`: 16 lowercase hex digits. Any other form, or a session already consumed, downloaded, deleted or purged (24 hours after its last write, checked hourly), fails with 404. Sessions live on the node that serves the environment, so use the same environmentId as at creation."
)

// overlay refines the generated declarations of the upload domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	// upload/handler.go:111-123 CreateSession, upload/service.go:89-192
	// (sessionFilename, validateSize, budget), pkg/projects/archive.go:226-233
	// (the reserve).
	ActionSessionCreate: {
		Usage:          "First step of every chunked file upload: creates an empty session on the node that serves the environment. kind picks the consumer and the permission: image for image.upload (needs images:upload), volume-backup for volume_backup.upload (volumes:upload), build-workspace for build.workspace_upload (build-workspaces:create) or project-archive for project.import (projects:create). Give filename and size in bytes. An image larger than the maxImageUploadSize setting (500 MiB by default) fails with 422, and so does, since Arcane v3.2.0, a project-archive or volume-backup session larger than the free space on the disk of Arcane's temporary directory less a reserve of 5% of that disk and at least 1 GiB. target names the volume a volume-backup upload will restore into, so a volumes:upload grant on that one volume is enough. chunkSize defaults to 10 MiB and must be 1 to 50 MiB (1048576 keeps each upload.chunk_put small). Returns id (the uploadId of every later call), chunkSize and totalChunks, with no chunk received yet. Use the same kind and environment for the chunks and the consuming action. A session never completed is purged 24 hours after its last write.",
		Aliases:        []string{"chunked upload", "upload file", "start upload"},
		RelatedActions: []string{ActionChunkPut, ActionSessionGet, ActionSessionDelete, "image.upload", "volume_backup.upload", "build.workspace_upload", actionProjectImport},
		Params: map[string]toolutil.ParamNote{
			"kind": {
				Description: "Which action will consume the file: image for `image.upload`, volume-backup for `volume_backup.upload`, build-workspace for `build.workspace_upload`, project-archive for `project.import`. It sets the file names allowed and the permission Arcane checks (images:upload, volumes:upload, build-workspaces:create or projects:create), and every later call for the session must pass the same kind.",
				Example:     "image",
			},
			"filename": {
				Description: "Name of the file being uploaded. Any directory part (up to the last / or \\) is dropped. The suffix is checked case-insensitively per kind: image needs .tar, .tar.gz, .tgz or .tar.xz, volume-backup and project-archive .tar.gz or .tgz, build-workspace takes any name. Another suffix or an empty name fails with 422. For build-workspace it becomes the file's name in the workspace, surrounding spaces trimmed: `build.workspace_upload` refuses .. or a blank name only after it has used the session up, so give a plain file name.",
				Example:     exampleImageFilename,
			},
			"size": {
				Description: "Exact size of the whole file in bytes: the chunks must add up to it. For kind image at most the maxImageUploadSize setting in MiB (500 by default), and for project-archive and volume-backup at most the free space of the disk Arcane stages uploads on less its reserve, else 422.",
				Example:     exampleImageSize,
			},
			"chunkSize": {
				Description: "Size in bytes of every chunk but the last. Left out or 0 means 10485760 (10 MiB), and any other value must be 1048576 to 52428800 (1 to 50 MiB), else 422. The answer's totalChunks follows from it. Base64 makes each chunk a third larger, so 1048576 keeps every `upload.chunk_put` call small.",
				Example:     exampleChunkSize,
			},
			"target": {
				Description: "For a volume-backup session, the name of the volume (from `volume.list`) the upload will restore into, surrounding spaces trimmed: a volumes:upload grant on that volume is then enough for the session, and `volume_backup.upload` refuses with 403 to restore it into another volume. For project-archive it names the project whose projects:export grant may download or delete the session, as `project.export` sets it. Image and build-workspace sessions keep it unused.",
				Example:     exampleVolumeName,
			},
		},
		Example:   map[string]any{"kind": "image", "filename": exampleImageFilename, "size": exampleImageSize, "chunkSize": exampleChunkSize},
		NextSteps: []string{"Send chunks 0 to totalChunks minus 1 with `upload.chunk_put`, passing the returned id as uploadId and the same kind: each exactly chunkSize bytes, the last one the remainder of size."},
	},
	// upload/handler.go ReadChunk with requireDownloadPermission (:102-114
	// at Arcane v3.4.1, #5341: project-archive only, projects:export, agent
	// environments included), upload/service.go ReadChunk (complete sessions
	// only).
	ActionChunkGet: {
		Usage:          "Reads one chunk (index, 0-based) of a complete project-archive session without changing the session. Since Arcane v3.4.0 that is the only kind it reads: any other answers 403, so an archive from volume.export cannot be copied with it. Arcane answers 409 while any chunk of the session is missing and 422 for an index out of range. The answer is the chunk as an embedded blob (base64), or as content text when it is valid UTF-8 without a NUL byte in its first 8 KiB. A binary chunk over ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default) comes back with no bytes, only a note, and a text chunk over it comes back cut at the limit with truncated true (or with no bytes when the cut splits a character), so raise that limit to at least the session's chunkSize (10485760 for the sessions project.export makes). It copies a project bundle from project.export chunk by chunk, from the local or an agent environment, into a session of the same kind and size on another environment with upload.chunk_put, where project.import consumes it. The call needs projects:export in the environment or on the session's project.",
		Aliases:        []string{"download upload chunk", "read chunk", "copy upload"},
		RelatedActions: []string{ActionSessionGet, ActionChunkPut, ActionSessionDownload, "project.export"},
		Params: map[string]toolutil.ParamNote{
			"kind":     {Description: readKindNote, Example: projectArchiveKind},
			"uploadId": {Description: uploadIDNote, Example: exampleUploadID},
			"index":    {Description: "0-based position of the chunk, below the session's totalChunks (from `upload.session_get`). An index out of range fails with 422.", Example: 0},
		},
		Example: map[string]any{"kind": projectArchiveKind, "uploadId": exampleUploadID, "index": 0},
		NextSteps: []string{
			"Send the bytes as the same index of a session of the same kind, size and chunkSize on another environment with `upload.chunk_put` (contentBase64 for a blob, content for text), one index at a time, then consume it there.",
			"Drop the source session with `upload.session_delete` once every chunk is copied, or it stays on disk until it is purged.",
		},
	},
	// upload/handler.go:125-137 UploadChunk, upload/service.go:233-266
	// WriteChunk (exact sizes, overwrite in place). Consumers: image
	// handler.go:580-608, build workspace handler.go:102-117,
	// project/children/bundle/service.go:388-440 and project/service.go:1866,
	// volume backup restore handler.go:140-199 and service.go:672.
	ActionChunkPut: {
		Usage:          "Sends chunk index (0-based, below totalChunks) of the session from upload.session_create, raw bytes as contentBase64 (or content for text). Every chunk must be exactly chunkSize bytes except the last, which holds the remainder, or the call fails with 422. Chunks may arrive in any order, and re-sending one overwrites it with the new bytes, which is harmless when they are the same. The result is the session, with receivedChunks and complete. When complete is true, pass the id as uploadId to image.upload, volume_backup.upload, build.workspace_upload or project.import. Those answer 409 while chunks are missing and keep the session when they refuse the call before reading the file (such as a permission, a volume-backup session whose target names another volume, or a project bundle project.import refuses after reading its manifest), but once they read it the session is used up, even if the import or restore then fails: send the file again in a new session. A session is purged 24 hours after its last write.",
		Aliases:        []string{"send chunk", "resume upload"},
		RelatedActions: []string{ActionSessionCreate, ActionSessionGet, "image.upload", "volume_backup.upload", "build.workspace_upload", actionProjectImport},
		Params: map[string]toolutil.ParamNote{
			"kind":     {Description: sessionKindNote, Example: "build-workspace"},
			"uploadId": {Description: uploadIDNote, Example: exampleWorkspaceUploadID},
			"index": {
				Description: "0-based position of the chunk in the file, below the session's totalChunks (from `upload.session_create` or `upload.session_get`). Arcane writes the bytes at offset index times chunkSize. An index out of range fails with 422.",
				Example:     0,
			},
		},
		Example: map[string]any{"kind": "build-workspace", "uploadId": exampleWorkspaceUploadID, "index": 0, "contentBase64": exampleDockerfileBase64},
		NextSteps: []string{
			"While complete is false, send the indexes missing from receivedChunks with `upload.chunk_put`.",
			"Once complete is true, pass the id as uploadId to the consumer of the session's kind, `image.upload`, `volume_backup.upload`, `build.workspace_upload` or `project.import`, within 24 hours of the last chunk sent, after which the idle session is purged.",
		},
	},
	// upload/handler.go:170-192 DownloadSession, upload/service.go:431-470
	// (the session goes once its file was read to the end),
	// pkg/handlerutil/handlerutil.go:303-313. Mutating, not destructive:
	// its purpose is the download, and the usage says that the session goes.
	ActionSessionDownload: {
		Usage:          "Streams the file of a complete project-archive session (the .tar.gz or .arcane.tar.gz project bundle project.export made, or one sent with upload.chunk_put) as an embedded blob, capped by ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default). Arcane deletes the session once it has read the whole file into the connection, so a second call answers 404 and project.import can no longer use it: import first, or copy it with upload.chunk_get instead. A session with chunks missing answers 409. The session's size is read first, and a file over the cap is refused before the download, so the session stays. That check reads the session, which needs projects:create: without it the file is downloaded unchecked, and one over the cap that fits Arcane's send buffers is gone with nothing delivered. Another kind answers 403, and the call needs projects:export in the environment or on the session's project.",
		Aliases:        []string{"download project archive", "download export"},
		RelatedActions: []string{"project.export", ActionChunkGet, ActionSessionGet, actionProjectImport},
		Params: map[string]toolutil.ParamNote{
			"kind":     {Description: readKindNote, Example: projectArchiveKind},
			"uploadId": {Description: uploadIDNote, Example: exampleUploadID},
		},
		Example:     map[string]any{"kind": projectArchiveKind, "uploadId": exampleUploadID},
		NoNextSteps: "The answer is the archive file itself, and the session is gone once it was sent whole.",
		Handler:     sessionDownload,
	},
	// upload/handler.go:156-168 GetSession, upload/service.go:201-219.
	ActionSessionGet: {
		Usage:          "Checks an upload session (uploadId from upload.session_create, project.export or volume.export, same kind) before consuming it or to resume an interrupted upload: receivedChunks lists the chunk indexes already stored and complete says whether all totalChunks are in, so re-send only the missing ones with upload.chunk_put. The answer also gives filename, size, chunkSize, target and createdAt. Fails with 404 once the session is consumed, downloaded, deleted or purged 24 hours after its last write, and with 400 if kind differs from the session's.",
		Aliases:        []string{"upload progress", "upload status"},
		RelatedActions: []string{ActionChunkPut, ActionSessionCreate, ActionSessionDelete},
		Params: map[string]toolutil.ParamNote{
			"kind":     {Description: sessionKindNote, Example: "image"},
			"uploadId": {Description: uploadIDNote, Example: exampleUploadID},
		},
		Example: map[string]any{"kind": "image", "uploadId": exampleUploadID},
		NextSteps: []string{
			"Re-send each index missing from receivedChunks with `upload.chunk_put`, each chunk whole.",
			"Once complete is true, pass the id as uploadId to the consumer of the session's kind, `image.upload`, `volume_backup.upload`, `build.workspace_upload` or `project.import`, or drop an upload you will not finish with `upload.session_delete`.",
		},
	},
	// upload/handler.go:194-210 DeleteSession, upload/service.go:305-315.
	ActionSessionDelete: {
		Usage:          "Aborts an upload session (uploadId from upload.session_create, project.export or volume.export, same kind) and deletes its file and received chunks from the disk of the node that serves the environment. Use it to abandon an upload you will not consume, or to free the space of an export you have copied. Not needed after image.upload, volume_backup.upload, build.workspace_upload, project.import or upload.session_download, which remove the session themselves. A project-archive session can also be deleted with projects:export in the environment or on its project. A consumed, deleted or purged session gives 404.",
		Aliases:        []string{"abort upload", "cancel upload"},
		RelatedActions: []string{ActionSessionGet, ActionSessionCreate},
		Params: map[string]toolutil.ParamNote{
			"kind":     {Description: sessionKindNote, Example: "image"},
			"uploadId": {Description: uploadIDNote, Example: exampleUploadID},
		},
		Example:     map[string]any{"kind": "image", "uploadId": exampleUploadID},
		ConfirmNote: &toolutil.ConfirmNote{Text: "The session and every chunk received so far are deleted for good: an upload starts again with upload.session_create, and an archive from project.export or volume.export must be exported again."},
		NoNextSteps: "The answer is only a confirmation message: the session and its chunks are gone and its id cannot be used again.",
	},
}

// Specs returns the upload domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
