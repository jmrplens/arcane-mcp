// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package build

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. Arcane v3.2.1 serves the build
// workspace (backend/internal/build/children/workspace) as one file tree
// under the buildsDirectory setting: the whole tree with a revision, files
// read by relativePath, and changes applied by a manifest. The upload ID has
// the shape of an upload session ID, the directory name acfs.MkdirTemp makes
// (upload/service.go:104): 16 hex characters as seen live (acfs v0.10.4 is
// not in the module cache to cite); the revision is a hex SHA-256 digest
// (pkg/workspace/tree.go:86). All made up.
const (
	exampleContextDir     = "myapp"
	exampleDockerfile     = "myapp/Dockerfile"
	exampleUploadID       = "3f9c2a7e1b0d4c58"
	exampleRevision       = "4b1e9d07c2a85f36e0d1b7c94a2f68e3d5c0b9a17f4e2d68c3b5a90e1f7d2c46"
	exampleUpdateManifest = `{"fileTreeRevision":"` + exampleRevision + `","fileChanges":[{"operation":"create_folder","relativePath":"myapp"},{"operation":"create_file","relativePath":"myapp/Dockerfile","uploadIndex":0}]}`
	exampleDockerfileText = "FROM alpine:3.20\nCOPY . /app\n"

	// relativePathNote: kit.NormalizeRelativePath refuses an empty,
	// absolute or .. path, which the service answers with 403
	// (workspace/service.go:130-133), a directory with 400 (:138-140) and a
	// missing file with 404 (classifyWorkspaceError).
	relativePathNote = "Path of the file relative to the build workspace root, as files[].relativePath in the answer of `build.workspace_get`. Required in practice: an empty, absolute or .. path is refused with 403, a directory with 400 and a missing file with 404."

	// rootNote: resolveRoot (workspace/service.go:144-157) takes the
	// buildsDirectory setting (environment scope, settings/model.go:130 and
	// :360-368), default /builds, refuses a relative one or one that
	// overlaps the Arcane data directory (settings/service.go:982-1010, 400),
	// and creates it when missing: a failure there is a plain error, 500.
	rootNote = " The workspace is the directory the buildsDirectory setting names (/builds by default) on the host of the environment's Arcane process (an agent's own for a remote environment), changed with settings.environment_update. Arcane creates it when it is missing: 500 failed to ensure builds directory means the process cannot create it there (mount a writable volume at /builds or point buildsDirectory elsewhere), 400 that buildsDirectory is relative or overlaps the Arcane data directory."

	// rollbackNote: workspace.Apply and undoChanges (pkg/workspace/tree.go
	// at Arcane v3.5.0, #5869) undo the changes made so far at the first
	// failure. An undo that fails itself adds "undo workspace changes" to
	// the error. Arcane v3.4.2 and older saved no copy and kept the changes
	// before the failing one.
	rollbackNote = "Changes are applied in order, and since Arcane v3.5.0 a change that fails undoes the ones before it, so a refused call leaves the tree as it was (an error that also says undo workspace changes means the undo failed too: read the tree again with build.workspace_get). An Arcane older than v3.5.0 keeps the earlier changes."
)

// actionImageBuild builds from the files of the workspace.
const actionImageBuild = "image.build"

// overlay refines the generated declarations of the build domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	// GetBuildWorkspace (workspace/handler.go:49) walks the whole tree
	// (pkg/workspace/tree.go:61-212): no folder parameter, directories first
	// then by relativePath, folders named in projectScanSkipDirs and .git
	// left out (:274-287), entries deeper than projectWorkspaceMaxDepth not
	// listed (:153-156), the walk cut at projectWorkspaceMaxEntries (:148-151).
	// path is the absolute host path (:187), the contextDir image.build takes.
	// The revision hashes each listed relativePath with its kind (:179), not
	// sizes or contents.
	ActionWorkspaceGet: {
		Usage:          "The whole file tree of the build workspace, where hand-made build contexts for image.build live. Each entry of files has path (the absolute path on the host, which image.build takes as contextDir for a folder), relativePath (what the other build actions take), name, isDirectory, size (0 for a folder), modTime, mode, editable and readOnlyReason (binary, too_large, symlink or special), directories first. Folders named in the projectScanSkipDirs setting (by default .git, node_modules, vendor, dist, build, target and other tool caches) are left out with everything in them, and so is anything deeper than projectWorkspaceMaxDepth (default 20). fileTreeTruncated=true means the walk stopped at projectWorkspaceMaxEntries (default 2000). fileTreeRevision, a digest of the listed paths and their kinds (not of sizes or contents), is what build.workspace_update requires." + rootNote,
		Aliases:        []string{"build context", "build workspace", "ls builds", "browse build workspace", "list build files"},
		RelatedActions: []string{ActionWorkspaceFileGet, ActionWorkspaceUpdate, ActionWorkspaceUpload, actionImageBuild},
		Example:        map[string]any{"environmentId": "0"},
		NextSteps: []string{
			"Read a file with `build.workspace_file_get`, or change the tree with `build.workspace_update`, copying fileTreeRevision into its manifest.",
			"Build a folder with `image.build`, passing the folder entry's path as contextDir.",
		},
	},
	// GetBuildWorkspaceFile (workspace/handler.go:57, service.go:56-66,
	// pkg/workspace/file.go:19-55): content only for a regular UTF-8 file
	// without NUL bytes and no larger than projectWorkspaceMaxFileSizeMb
	// (default 10 MiB, workspace.go:21-27). A symlink, special or too large
	// file comes back without content and without mimeType, a binary one
	// with the sniffed mimeType. The download (service.go:68-78, acfs
	// OpenRead after Stat) follows a symlink whose target is inside the root
	// and refuses one that leaves it with 403 "path escapes workspace root"
	// (checked live through the project workspace, which runs the same
	// code). A special file was not tried (a FIFO could block the read), so
	// the pointer leaves it out. The executor caps every download at
	// ARCANE_MCP_MAX_DOWNLOAD_BYTES (toolutil.DefaultMaxDownloadBytes, 4
	// MiB), below the 10 MiB too_large threshold, so a too_large file is
	// whole only when that limit is raised above its size.
	ActionWorkspaceFileGet: {
		Usage:          "Content of one build workspace file (relativePath from build.workspace_get), to check a Dockerfile or another context file: name, path, relativePath, size, mimeType (sniffed from the content), editable and readOnlyReason. Only a text file (valid UTF-8 without NUL bytes) no larger than the projectWorkspaceMaxFileSizeMb setting (default 10 MiB) has content. A binary file comes back with readOnlyReason binary and its mimeType, a symlink, special or too large file with its reason and neither. build.workspace_file_download fetches the bytes of a binary file, and of a symlink whose target is inside the workspace (one that points outside is refused with 403), up to the server's ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default): a too large file needs that limit raised above its size. A directory is refused with 400.",
		Aliases:        []string{"cat build file", "read Dockerfile", "show build file"},
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileDownload, ActionWorkspaceUpdate},
		Params: map[string]toolutil.ParamNote{
			"relativePath": {Description: relativePathNote, Example: exampleDockerfile},
		},
		Example: map[string]any{"relativePath": exampleDockerfile},
		NextSteps: []string{
			"When content is missing because readOnlyReason is binary or symlink, fetch the bytes with `build.workspace_file_download`, which stops at ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default), so a too_large file needs that limit raised above its size first.",
			"To change an editable file, send its new content as an update_file change to `build.workspace_update`, with the content returned here as its baseline so that a concurrent edit is not overwritten.",
		},
	},
	// DownloadBuildWorkspaceFile (workspace/handler.go:65, service.go:68-78)
	// streams the file whole (OpenRead with no limit) as
	// application/octet-stream with its name (handlerutil DownloadResponse).
	// The executor sniffs text (toolutil readDownload): text as content,
	// binary as an embedded base64 resource, both cut at
	// ARCANE_MCP_MAX_DOWNLOAD_BYTES, and an empty file answers status ok.
	ActionWorkspaceFileDownload: {
		Usage:          "Downloads the raw bytes of one build workspace file (relativePath from build.workspace_get), text or binary, with its filename. A symlink gives its target's bytes when the target is inside the workspace and is refused with 403 when it points outside. Text arrives as content, binary data as an embedded base64 resource. The result is capped at ARCANE_MCP_MAX_DOWNLOAD_BYTES, 4 MiB by default: truncated is true for text over it, and a larger binary file is not returned. An empty file answers status ok without content. A directory is refused with 400. Prefer build.workspace_file_get to read a small text file.",
		Aliases:        []string{"download build file", "copy file out of build workspace"},
		RelatedActions: []string{ActionWorkspaceFileGet, ActionWorkspaceGet},
		Params: map[string]toolutil.ParamNote{
			"relativePath": {Description: relativePathNote, Example: exampleDockerfile},
		},
		Example:     map[string]any{"relativePath": exampleDockerfile},
		NoNextSteps: "The answer is the file itself, as text or an embedded blob, and nothing follows from it.",
	},
	// UpdateBuildWorkspace (workspace/handler.go:73-100, service.go:80-93):
	// the manifest is unmarshalled by hand (handlerutil.go:204-214, 400 on a
	// missing or invalid part), each change needs its permission (403), an
	// unknown operation is 400, every file part is capped at
	// projectWorkspaceMaxFileSizeMb (413, handlerutil.go:216-242), the
	// revision is required and 1 to 500 changes (workspace.go:29-37, 400),
	// a stale revision is 409 (tree.go:241-249). Apply undoes a call that
	// fails (rollbackNote). create_file and create_folder refuse an existing
	// path (409, tree.go:336-345 and :366-368), update_file needs an existing
	// file and overwrites it unless baselineIndex differs (409, :377-433)
	// or, since v3.5.0, its current content is over the size limit (400,
	// updateFile ValidateContentSize(current), needed for the undo),
	// rename and move refuse an existing target (400, :459-461 and :527-529),
	// a non-empty folder needs recursive (400, :581-590). The answer is the
	// new tree, as build.workspace_get returns it.
	ActionWorkspaceUpdate: {
		Usage:          `Applies 1 to 500 file changes to the build workspace and answers the new tree with its new fileTreeRevision, as build.workspace_get returns it. manifest is a JSON string {"fileTreeRevision": <required, the current value from build.workspace_get, a stale one fails with 409>, "fileChanges": [{"operation": "create_file", "relativePath", "uploadIndex"} | {"operation": "update_file", "relativePath", "uploadIndex", "baselineIndex"?} | {"operation": "create_folder", "relativePath"} | {"operation": "delete", "relativePath", "recursive"?} | {"operation": "rename", "relativePath", "newName"} | {"operation": "move", "relativePath", "newParentPath"}]}. uploadIndex points into files, and every file part must be used exactly once. create_file and create_folder fail with 409 on an existing path (create_file makes missing parent folders), update_file overwrites an existing file unless its baselineIndex (the content it was drafted against) differs from the file, which fails with 409, and since Arcane v3.5.0 refuses a file whose current content is over the projectWorkspaceMaxFileSizeMb setting (build.workspace_upload replaces such a file), rename and move refuse an existing target, and delete of a non-empty folder needs recursive=true. The revision covers paths and kinds only, so it does not catch a content edit: use baselineIndex for that. ` + rollbackNote + ` Each kind of change needs its own permission. Every call needs confirm=true, even one that only creates, because delete and update_file remove or overwrite files with no way back.`,
		Aliases:        []string{"build mkdir", "delete build file", "new build context", "edit Dockerfile", "write build file"},
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileGet, ActionWorkspaceUpload, actionImageBuild},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "delete removes files and folders (recursive=true a whole folder) and update_file overwrites a file, with no way back once the call succeeds. On an Arcane older than v3.5.0 a change that fails leaves the earlier ones applied."},
		Params: map[string]toolutil.ParamNote{
			"manifest":         {Description: "The changes as one JSON string, not an object: fileTreeRevision, copied from the answer of `build.workspace_get` (required, a stale one is refused with 409), and fileChanges, 1 to 500 changes applied in order. Each has an operation and a relativePath (relative to the workspace root, an absolute or .. path is refused), uploadIndex for create_file and update_file, newName for rename (a plain file name), newParentPath for move (empty moves to the root) and recursive=true to delete a non-empty folder. An update_file may add baselineIndex, the file part holding the content it was drafted against.", Example: exampleUpdateManifest},
			"files":            {Description: "File parts the manifest refers to by uploadIndex and baselineIndex, counted from 0 in the order given. Every part must be used exactly once, else 400, and each may hold at most the projectWorkspaceMaxFileSizeMb setting (default 10 MiB), else 413. Leave it out when no change writes content."},
			"files[].filename": {Description: "Name sent with the part, which Arcane ignores: it matches parts to changes by position, and relativePath in the manifest names the file."},
		},
		Example: map[string]any{"manifest": exampleUpdateManifest, "files": []any{map[string]any{"filename": "Dockerfile", "content": exampleDockerfileText}}},
		NextSteps: []string{
			"Keep the fileTreeRevision of the answer for the next `build.workspace_update`.",
			"Build a changed context with `image.build`, passing the folder entry's path from the answer as contextDir.",
		},
	},
	// UploadBuildWorkspaceFile (workspace/handler.go:102-117) consumes the
	// session first (upload/service.go:496-506: 404 unknown or used, 409
	// incomplete, 400 another kind, handler.go:69-81), then Upload
	// (service.go:95-113): a bad parentPath is 403, a bad session filename
	// 400, missing folders are made, and acfs WriteFrom without Exclusive
	// (pkg/workspace/file.go:69-80) replaces a file of that name, as checked
	// live (acfs v0.10.4 itself is not in the module cache to cite). No
	// revision is checked and no size limit beyond the session's own
	// applies. upload.session_create refuses size 0 (upload/service.go:112-114,
	// 422), so an empty file goes through a create_file change.
	ActionWorkspaceUpload: {
		Usage:          "Writes one file of any size above zero (a Dockerfile, an archive or another context file) into the build workspace folder parentPath, the root when left out, making missing folders: first upload.session_create with kind build-workspace and the file name, send every chunk with upload.chunk_put, then pass the session id as uploadId. The file takes the session's filename and replaces a file of that name in the folder without asking, and the session is used up even when the write then fails. No fileTreeRevision is needed. The answer is the new tree, as build.workspace_get returns it. Repeat per file. For small text files build.workspace_update writes several in one call, and an empty file can only be made there, with a create_file change, because an upload session refuses size 0.",
		Aliases:        []string{"upload build file", "upload to build workspace"},
		RelatedActions: []string{"upload.session_create", "upload.chunk_put", ActionWorkspaceGet, actionImageBuild},
		Params: map[string]toolutil.ParamNote{
			"parentPath": {Description: "Folder, relative to the build workspace root, that receives the file, made when missing. Left out or empty, the root. An absolute or .. path is refused with 403. The file name comes from the upload session.", Example: exampleContextDir},
			"uploadId":   {Description: "ID of a complete upload session of kind build-workspace: the id that `upload.session_create` returned, after every chunk was sent with `upload.chunk_put`. An incomplete session gives 409, one of another kind 400, an unknown or used one 404. The session is consumed.", Example: exampleUploadID},
		},
		Example:   map[string]any{"uploadId": exampleUploadID, "parentPath": exampleContextDir},
		NextSteps: []string{"Once every file of the context is uploaded, build it with `image.build`, passing the folder entry's path from the answer as contextDir."},
	},
}

// Specs returns the build domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
