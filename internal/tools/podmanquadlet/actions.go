// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podmanquadlet

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Example values the examples share. Their shapes follow Arcane v3.4.1
// (types/podman.go, backend/internal/podman/children/quadlets) and
// Podman's quadlet documentation (podman-systemd.unit(5)): a quadlet is
// named by its file name with the type extension (web.container runs the
// unit web.service), its content is systemd unit text with a [Container]
// section, and an extra file is a plain file name installed beside it, here
// an environment file the quadlet reads through EnvironmentFile= (a path
// relative to the quadlet file). The image is a public one and the host
// name is under example.com.
const (
	exampleQuadletName = "web.container"
	exampleContent     = "[Unit]\nDescription=Nginx serving www.example.com\n\n[Container]\nImage=docker.io/library/nginx:1.27-alpine\nPublishPort=8080:80\nEnvironmentFile=web.env\n\n[Install]\nWantedBy=default.target\n"
	exampleExtraName   = "web.env"
	exampleExtraBody   = "NGINX_HOST=www.example.com\nNGINX_PORT=80\n"
	exampleApp         = "webstack"
)

// exampleExtraFiles is the extraFiles array of the create and update
// examples: one environment file beside web.container.
var exampleExtraFiles = []any{map[string]any{"name": exampleExtraName, "content": exampleExtraBody}}

// Paths of the two fields of an extraFiles item, which the notes of preview,
// create and update describe.
const (
	extraFileName    = "extraFiles[].name"
	extraFileContent = "extraFiles[].content"
)

// Notes shared by several actions.
const (
	// installedNameNote is for the actions that look the quadlet up with
	// find (Arcane v3.4.1 quadlets/service.go:311): Podman's list filtered
	// by the name, which Podman reads as a regular expression, then an exact
	// comparison of the names.
	installedNameNote = "File name of an installed quadlet with its type extension, as name in the answer of `podman_quadlet.list` (web.container, db.volume). Arcane looks it up in Podman's list filtered by this name and compares the names exactly, so the unit name (web.service) or the name without its extension answers 404. So does a name holding a regular expression character such as + or [, because Podman reads the filter as a pattern."
	extraNameNote     = "File name of the extra file, installed beside the quadlet file in the same directory: usually one the quadlet refers to by a path relative to itself, such as an EnvironmentFile= or the Yaml= of a .kube quadlet. `podman_quadlet.delete` removes it with the quadlet. A single name: Arcane trims it and answers 400 for a name holding / or a backslash, for . or .., and for a name used twice in the call, the quadlet's own name included. On Podman 5.8 the name must also sort after the quadlet's own file name, byte by byte (web.env or web.yaml beside web.container, web.yaml beside web.kube). Podman handles the files in name order, so one that sorts before the quadlet's name (app.env, web-extra.env or web.conf beside web.container, deployment.yaml beside web.kube) is refused with 400 not a supported Quadlet file type while the quadlet file is installed anyway, and `podman_quadlet.delete` later leaves behind the extra files that call wrote."
	extraContentNote  = "Text of the extra file, passed to Podman as given. Unlike the quadlet's own content it may be empty."
	// updateExtraContentNote: Podman 5.8 writes a replaced file over the old
	// one without truncating it (seen live on the e2e estate), and an extra
	// file cannot be read back through Arcane to pad it.
	updateExtraContentNote = "Text of the extra file, replacing the file of that name. Podman 5.8 writes it over the old file without truncating it, so a text shorter than the old file keeps the old file's tail after it: make it at least as long, with trailing newlines or a comment line. May be empty only where the file was empty."
	contentNote            = "The whole text of the quadlet file, systemd unit syntax with the section of its type ([Container], [Pod], [Kube], [Network], [Volume], [Image], [Build] or [Artifact]) and optionally [Unit], [Service] and [Install] (WantedBy=default.target to start it at boot). Arcane passes it to Podman without parsing it. A faulty file is installed anyway. In `podman_quadlet.list` one Podman's generator refuses, such as without Image=, then shows status Not loaded, and one with a syntax error shows Podman's parse error as its status (parsing Quadlet file). `podman_quadlet.preview` finds both out beforehand, where Arcane has the generator."
	// installDirNote is where Podman writes a quadlet, the only place
	// Arcane lets an update go to since #5411 (v3.4.0, quadlets/service.go
	// Update): anywhere else Podman would write a second copy.
	installDirNote = "Only a quadlet in Podman's install directory can be updated: /etc/containers/systemd itself, or containers/systemd under the user's configuration directory for rootless Podman (on Podman 6.1 or later also its application's folder there). One stored elsewhere, such as in a subfolder or in /usr/share/containers/systemd (path in podman_quadlet.list), answers 409 (outside the Podman quadlet install directory) and stays as it is: edit that file on the host and reload systemd there. Do not send it to podman_quadlet.create instead, which would write a second copy, from which systemd then normally runs the unit, while podman_quadlet.update keeps answering 409 for the other one. Before v3.4.0 Arcane's update wrote that copy itself."
	// stopNote is what a stop does to a quadlet's workload: the generated
	// unit of a .container quadlet runs podman run --rm and stops with
	// podman rm -v, a .pod unit removes its pod and a .kube unit runs
	// podman kube down.
	stopNote = "The unit of a .container quadlet removes its container with its anonymous volumes when it stops (named volumes stay), and a .pod or .kube quadlet's stop tears its pods down."
	// kubeNote is what the unit of a .kube quadlet does with its manifest:
	// ExecStart runs podman kube play --replace and ExecStopPost podman
	// kube down (Podman v5.8.0 pkg/systemd/quadlet/quadlet.go ConvertKube,
	// :1258-1262 and :1313-1325), which store and delete the Podman secrets
	// the manifest declares (abi/play.go playKubeSecret :1840-1890 and
	// PlayKubeDown :1773, :1813). Both look a name up as an exact name or
	// ID first, then as an ID prefix of up to 25 characters (go.podman.io
	// common v0.67.0 pkg/secrets/secretsdb.go getNameAndID :71-101).
	kubeNote = "A .kube quadlet's unit plays its manifest with podman kube play --replace whenever it starts, by a start or a restart: the pods and containers that hold the manifest's names are force-removed and created again, and a Podman secret named like a Secret the manifest declares, or whose ID starts with that name, is deleted and replaced by the manifest's, whoever created it. " + kubeDownNote
	// kubeDownNote is what podman kube down removes besides the pods:
	// every Secret the manifest declares (looked up as kube play does),
	// and with KubeDownForce=true (--force, quadlet.go:1319-1321) the
	// volumes named like its PersistentVolumeClaims and like the claims,
	// ConfigMaps and Secrets that its kind Pod documents mount
	// (PlayKubeDown :1711-1726, :1761-1767, :1818-1819). It reads only
	// the names of Deployments, DaemonSets and Jobs (:1727-1760), not
	// the volumes of their pod templates. VolumeRm looks each name up
	// with Runtime.LookupVolume (abi/volumes.go:71-72), which takes the
	// volume of that exact name or, when there is none, the only volume
	// whose name starts with it (libpod/sqlite_state.go:2219-2243,
	// boltdb_state.go:2850-2861; two such volumes are an error).
	kubeDownNote = "A .kube quadlet's stop runs podman kube down, which removes the manifest's pods and deletes the Podman secrets named like the Secrets it declares, or whose ID starts with such a name, whoever created them, and with KubeDownForce=true in [Kube] also the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount (not those a Deployment, DaemonSet or Job template mounts), or the single volume whose name starts with such a name when no volume has that name, data included."
	// twoFilesNote is the state a create leaves when the name is installed
	// outside the install directory too. Podman v5.8.2 reads the install
	// directory first and keys its list by unit name
	// (pkg/domain/infra/abi/quadlet.go QuadletList, partialReports), so the
	// last file takes the row and the other row has no name, while
	// QuadletRemove takes the first file (getQuadletPathByName). Seen live
	// on the e2e estate with a subfolder. Only /run/containers/systemd comes
	// before the install directory (unitdirs.go getRootDirs), and swaps the
	// two files.
	twoFilesNote = "While a name has two files, one of them in a subfolder or in /usr/share/containers/systemd, podman_quadlet.list shows a second row with an empty name and type, podman_quadlet.get reports the file outside the install directory, podman_quadlet.update answers 409 and podman_quadlet.journal 503, although the unit runs from the other file. podman_quadlet.delete removes one file per call, the install directory's first."
	// dependencyNote is the start podman_quadlet.lifecycle cannot judge:
	// systemd starts the units the started one depends on, and Podman
	// rewrites a quadlet name in those keys to its service (quadlet.go
	// unitDependencyKeys :225-241, translateUnitDependencies :2294).
	dependencyNote = "systemd also starts the units the started one depends on (Requires=, Wants=, BindsTo= or Upholds=, where Podman turns a quadlet name such as db.kube into its service), and a .kube quadlet among them plays its manifest as above without confirmation: the check reads only the name of the quadlet started, not its dependencies."
	// reloadNote is the retry of #5432 (v3.4.0, quadlets/service.go
	// Lifecycle): an action whose unit systemd does not know reloads it and
	// runs again. A unit it knows is not compared with its file.
	reloadNote = "When systemd has no unit for the quadlet (status Not loaded), Arcane v3.4.0 and later reloads systemd and tries once more, so a quadlet file put on the host by hand starts without a reload of your own. If there is still no unit, Podman's generator makes none of the file (a syntax error, or something it refuses, such as no Image=), and the call answers 409 (has no systemd unit, even after a systemd daemon-reload). It does not reload for a unit systemd already has: a file edited on the host by hand runs with its old definition until systemd is reloaded, which podman_quadlet.create and podman_quadlet.update also do."
)

// kubeQuadletSays is how the texts name the podman_quadlet.lifecycle
// calls isKubeQuadlet makes destructive.
const kubeQuadletSays = "ends in .kube"

// isKubeQuadlet reports a quadlet name of a .kube quadlet, whose start
// plays its manifest. Podman reads the type from the extension as written
// and Arcane compares the name exactly, so the test is exact too. A value
// that is not a string cannot be read and counts.
func isKubeQuadlet(v any) bool {
	if v == nil {
		return false
	}
	s, ok := v.(string)
	return !ok || strings.HasSuffix(s, ".kube")
}

// overlay refines the generated declarations of the podman_quadlet domain:
// discovery hints, narrative, and the update handler that pads the content.
var overlay = toolutil.Overlay{
	ActionList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"name", "unitName", "type", "status", "app"}},
		Usage:          "A page of the quadlets installed on the Podman host: name (web.container), unitName (web.service), path, status (the unit state as Podman reports it, such as active/running or inactive/dead, Not loaded for a file Podman's generator refuses or systemd has not read yet, as one put on the host by hand, and for a file with a syntax error Podman's parse error, which starts with parsing Quadlet file), type, app and template. journalAvailable is always false here: only podman_quadlet.get works it out. name keeps the quadlets whose file name matches any of the given patterns, status those whose status equals one of the values, search matches name, unitName, type, status or app, sort takes name, type, status, unitName or app, and start and limit (default 20) page. Quadlets need Podman 5.8 or later (else 400) and systemd on the Podman host, and an environment that is not Podman answers 400 (see podman.status). On Podman 5.8 one installed template quadlet (name@.container) makes this list fail with 500 (missing the instance name) whatever the filters.",
		Aliases:        []string{"podman quadlet list", "systemd containers"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionFileGet, "podman.status"},
		Params: map[string]toolutil.ParamNote{
			"name":   {Description: "Patterns of quadlet file names to keep, passed to Podman as name filters. Podman reads each as an unanchored regular expression, so web keeps web.container and webapp.kube while ^web[.] keeps only the names that start with web and a dot, and a quadlet that matches any of the values is kept. One value holding a comma is one pattern, not a list.", Example: []any{"^web"}},
			"status": {Description: "Unit states to keep. Arcane compares each with the whole status of an entry, ignoring case, so give it as status shows it in this list (active/running, inactive/dead, Not loaded): a part such as active matches nothing. A quadlet whose status equals any of the values is kept.", Example: []any{"active/running", "inactive/dead"}},
		},
		Example:   map[string]any{"name": []any{"^web"}, "status": []any{"active/running"}},
		NextSteps: []string{"Pass an entry's name to `podman_quadlet.get` for its unit state and the containers it runs, or to `podman_quadlet.file_get` to read its text."},
	},
	ActionGet: {
		Usage:          "One installed quadlet by its file name (name from podman_quadlet.list, such as web.container) with its systemd unitStatus (name, description, loadState, activeState, subState) and the containers its unit runs: those labeled PODMAN_SYSTEMD_UNIT with the unit's name, or every container of the pod for a .pod quadlet. journalAvailable says whether podman_quadlet.journal can read the unit's current run. unitStatus is left out when Arcane cannot read the unit, because systemd is unreachable (see podman.status systemdReason) or because it has no unit for the file. status is then Not loaded for a file Podman's generator refuses or one put on the host since systemd last reloaded, and Podman's parse error (parsing Quadlet file, with the line at fault) for one with a syntax error. A name that is not installed answers 404.",
		Aliases:        []string{"quadlet status"},
		RelatedActions: []string{ActionFileGet, ActionLifecycle, ActionJournal, ActionList},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: installedNameNote, Example: exampleQuadletName},
		},
		Example: map[string]any{"name": exampleQuadletName},
		NextSteps: []string{
			"When unitStatus.activeState is inactive or failed, unless template is true (a template has no lifecycle and answers 409), run the unit with `podman_quadlet.lifecycle` (action start). When it is failed and journalAvailable is true, read why first with `podman_quadlet.journal`.",
			"When unitStatus is missing and status is Not loaded, a start with `podman_quadlet.lifecycle` reloads systemd, which is enough for a file put on the host by hand. If that answers 409 (has no systemd unit), read the file with `podman_quadlet.file_get`, find the fault with `podman_quadlet.preview` where Arcane has Podman's generator, and fix it with `podman_quadlet.update`. A status that starts with parsing Quadlet file names the fault itself, so fix the text with `podman_quadlet.update`. With another status, `podman.status` gives systemdReason.",
			"Pass the id of an entry of containers to `container.logs` to read what the unit's container prints.",
		},
	},
	ActionFileGet: {
		Usage:          "The text of an installed quadlet file (name from podman_quadlet.list) as name and content, read from Podman by its file name, to read or edit before podman_quadlet.update. Only quadlet files: an extra file installed beside one (web.env) answers 404, as does a name that is not installed. It reads a quadlet wherever it is stored, also where podman_quadlet.update cannot write it.",
		Aliases:        []string{"cat quadlet", "podman quadlet print"},
		RelatedActions: []string{ActionUpdate, ActionPreview, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "File name of an installed quadlet with its type extension, as name in the answer of `podman_quadlet.list` (web.container). Arcane passes it to Podman as given, so unlike `podman_quadlet.get` it also reads a name holding a regular expression character.", Example: exampleQuadletName},
		},
		Example:   map[string]any{"name": exampleQuadletName},
		NextSteps: []string{"To change the quadlet, check the edited text with `podman_quadlet.preview` (intent update) where Arcane has Podman's generator, then send it whole as content to `podman_quadlet.update`."},
	},
	ActionPreview: {
		// quadlets/tools.go Preview (Arcane v3.4.1): the files of the call in
		// a temporary directory that is the generator's only unit directory,
		// and its -dryrun, at most 10 seconds. valid is exit status 0 with
		// some output. What it accepts and refuses was seen live on the e2e
		// estate (Podman 5.8.2).
		Usage:          "Checks a quadlet draft and shows the systemd units it would become, installing nothing: the Podman host's own generator reads name, content and extraFiles in a temporary directory. Returns valid, generated (every unit the files make, each under a line such as ---web.service---, with the podman command it would run) and diagnostics (the generator's messages, present for a valid draft too, where a Warning such as an image name that is not fully qualified is worth reading). When valid is false, generated is usually empty and diagnostics say why, such as no Image or Rootfs key specified, or unsupported key. The generator sees only the files of the call: a draft that names another quadlet (Network=front.network, Volume=db.volume, Pod=web.pod) is not valid (front.network was not found) even when that one is installed, until its text is sent as an extra file. A quadlet named in a [Unit] dependency (Requires=db.container) has to be there too. Most other values systemd reads in [Unit], [Service] and [Install] are not checked (Restart=sometimes is valid here), but in [Service] of a .container or .kube quadlet the generator takes only mixed or control-group for KillMode= and only notify or oneshot for Type=. Nor does it check a .kube quadlet's manifest, or whether the image or an EnvironmentFile= exists, nor what makes podman_quadlet.create refuse or regret a file: a name already installed, an extra file that sorts before the quadlet, a template (name@.container). It answers 503 (no matching Quadlet generator for Podman) when the environment's Arcane has no generator of the engine's exact Podman version beside it, as in Arcane's own container images, which hold none. That says nothing about the draft. Without the generator, install a new quadlet anyway with podman_quadlet.create, which starts nothing, and read its status in podman_quadlet.list: inactive/dead means the generator made a unit of it, Not loaded that it refused the file, and parsing Quadlet file names a syntax error. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"validate quadlet", "quadlet dry run", "check quadlet syntax", "generated systemd unit"},
		RelatedActions: []string{ActionCreate, ActionUpdate, ActionFileGet},
		Params: map[string]toolutil.ParamNote{
			"name":           {Description: "File name of the draft with its type extension, as `podman_quadlet.create` takes it (web.container), which need not be installed. Arcane answers 400 (unsupported quadlet file) for another extension or a name holding / or a backslash.", Example: exampleQuadletName},
			"content":        {Description: "The whole text of the draft, as `podman_quadlet.create` or `podman_quadlet.update` would install it. To try a change to an installed quadlet, start from the text `podman_quadlet.file_get` returns.", Example: exampleContent},
			"intent":         {Description: "create for a new quadlet, update for a change to an installed one. It only chooses the permission the caller needs (podman-quadlets:create or podman-quadlets:update): the check and its answer are the same, and nothing is written either way.", Example: "create"},
			"app":            {Description: "Not used by the check: Arcane ignores it here, so a valid draft says nothing about the application `podman_quadlet.create` would group it into."},
			extraFileName:    {Description: "File name of a file to put beside the draft for the check: one it refers to by a relative path, or the text of another quadlet it names (front.network for Network=front.network), which is then checked too. A single name, with neither / nor a backslash and not used twice, else 400. Unlike in `podman_quadlet.create`, its order against the draft's name does not matter here.", Example: exampleExtraName},
			extraFileContent: {Description: "Text of the file, used for the check only. A quadlet among the extra files that is wrong makes the whole draft not valid, while an environment file or a manifest is not read.", Example: exampleExtraBody},
		},
		Example: map[string]any{"intent": "create", "name": exampleQuadletName, "content": exampleContent, "extraFiles": exampleExtraFiles},
		NextSteps: []string{
			"When valid is false, fix what diagnostics names and preview again. A quadlet reported as not found has to be in extraFiles for the check: read an installed one with `podman_quadlet.file_get`.",
			"When valid is true, install a new quadlet with `podman_quadlet.create`, or send the text to `podman_quadlet.update` for an installed one. Leave out of that call an installed quadlet you sent as an extra file only for the check.",
		},
	},
	ActionJournal: {
		// quadlets/tools.go journalArgs and Journal (Arcane v3.4.1): the
		// last 100 lines of the unit's current invocation, asked of
		// journalctl by _SYSTEMD_INVOCATION_ID, which systemd's own messages
		// about the unit do not carry. systemd.go QuadletInvocation wants a
		// loaded, generated unit whose SourcePath is the quadlet's file and
		// whose invocation is not zero: systemd unloads a unit that ended
		// well and that nothing refers to, and forgets it (seen live, as was
		// a unit with WantedBy= keeping it). In a container Arcane reads
		// /run/arcane-journal only.
		Usage:          "Reads what the systemd journal holds of an installed quadlet's current run (name from podman_quadlet.list), as text: the last 100 lines its container printed and Podman logged since the unit last started, earlier runs left out. Use it to find out why a start failed (409, job failed): the container is gone by then, so container.logs has nothing to read. systemd's own lines, such as the exit status, are not in it, and neither are the container's own with a log driver that writes elsewhere (LogDriver=k8s-file, or such a default in the host's containers.conf): then only Podman's lines are, and container.logs reads the container's while it exists. journalAvailable in podman_quadlet.get says beforehand whether it can be read. When it is false this answers 503 (journal unavailable). Either there is no run to read: the unit never started since the host booted, or it ended without an error (a clean stop, a job that finished) and has no [Install] section that keeps it loaded, so read the journal before a stop, while a failed unit keeps its run. Or Arcane cannot read it: it does not reach systemd (systemdAvailable false in podman.status, with systemdReason), the quadlet is a template, systemd runs the unit from another file of the same name, Podman is reached over the network, the user Arcane runs as may not read the journal, or Arcane runs in a container, where it needs the host's journal (/var/log/journal) mounted read-only at /run/arcane-journal and an image with journalctl, which Arcane's own images lack (its docker/examples/Containerfile.journal builds one). Where Arcane cannot read it, run journalctl -u with the quadlet's unitName on the host (journalctl --user -u for rootless Podman), or use container.logs while the container exists. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"quadlet logs", "systemd journal", "journalctl", "why did the quadlet fail"},
		RelatedActions: []string{ActionGet, ActionLifecycle, "container.logs", "podman.status"},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: installedNameNote, Example: exampleQuadletName},
		},
		Example: map[string]any{"name": exampleQuadletName},
		NextSteps: []string{
			"When the lines show a fault in the quadlet, fix its text with `podman_quadlet.update` (try it first with `podman_quadlet.preview` where Arcane has Podman's generator), start the unit with `podman_quadlet.lifecycle` (action start, or restart with confirm when it runs) and read the journal again.",
			"While the unit runs, `container.logs` with the id from containers of `podman_quadlet.get` reads more of the container's own output.",
		},
	},
	ActionCreate: {
		Usage:          "Installs a quadlet file, as podman quadlet install: name with its type extension (.container, .pod, .kube, .network, .volume, .image, .build or .artifact, anything else answers 400), content the unit text, extraFiles installed beside it in the same directory (/etc/containers/systemd for rootful Podman), and app an application to group it into (Podman 6.1 or later, else 400). A name already installed answers 400 (already exists, refusing to overwrite): replace it with podman_quadlet.update. That covers the install directory only: a name installed elsewhere on the host (see path in podman_quadlet.list) is not refused, and a second file is written, from which systemd then normally runs the unit, so look for the name first. " + twoFilesNote + " podman_quadlet.preview checks the text beforehand. systemd is reloaded but the unit is not started: use podman_quadlet.lifecycle (action start). Returns installedQuadlets (the path each uploaded file was installed at, keyed by the temporary path Podman unpacked the upload to, not by the file name) and quadletErrors. On Podman 5.8 an extra file whose name sorts before the quadlet's file name is refused with 400 (not a supported Quadlet file type) and the quadlet file is installed anyway: check podman_quadlet.list before a retry, which would answer already exists, and delete the quadlet to start over with the extra file renamed (see extraFiles[].name). Do not install a template (name@.container) on Podman 5.8: Podman's quadlet list then fails, so list, get, update and lifecycle answer 500 for every quadlet of the host, and the template cannot be deleted through Arcane, so its file must be removed from the host by hand.",
		Aliases:        []string{"podman quadlet install", "install quadlet"},
		RelatedActions: []string{ActionPreview, ActionLifecycle, ActionGet, ActionList, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"name":           {Description: "File name of the new quadlet: a name followed by the type extension, which sets the type and the systemd unit (web.container and web.kube run web.service, web.pod runs web-pod.service, web.volume runs web-volume.service). Use only letters, digits, dots, dashes and underscores: get, update and lifecycle look the name up through a Podman filter that reads it as a regular expression, so a name holding + ( [ or a similar character is never found. A name ending in @ before the extension (sleep@.container) is a template, which on Podman 5.8 breaks list, get, update and lifecycle of every quadlet on the host and cannot be deleted through Arcane. Arcane trims it and answers 400 for an empty name, another extension, or a / or backslash in it.", Example: exampleQuadletName},
			"content":        {Description: contentNote, Example: exampleContent},
			"app":            {Description: "Name of the Podman application to install the quadlet into, grouping it with the other quadlets and files of that name. Needs Podman 6.1 or later (Arcane answers 400 on older Podman, see quadletAppsSupported in `podman.status`). Left out, the quadlet belongs to no application. Podman refuses an application name ending in a quadlet extension (web.container), and `podman_quadlet.delete` cannot remove a quadlet installed into an application (Podman refuses without its recursive option, which Arcane does not send).", Example: exampleApp},
			extraFileName:    {Description: extraNameNote, Example: exampleExtraName},
			extraFileContent: {Description: extraContentNote, Example: exampleExtraBody},
		},
		Example:   map[string]any{"name": exampleQuadletName, "content": exampleContent, "extraFiles": exampleExtraFiles},
		NextSteps: []string{"A 400 naming an extra file (not a supported Quadlet file type) may still have installed the quadlet: look for it with `podman_quadlet.list`, remove it with `podman_quadlet.delete` and create it again with the extra file renamed to sort after the quadlet's file name.", "A file listed in quadletErrors was refused even though the call succeeded. When the quadlet's own file is in installedQuadlets, send the fixed files with `podman_quadlet.update`, which replaces, and call `podman_quadlet.create` again only when the quadlet file itself is in quadletErrors. The unit is installed but stopped, so run it with `podman_quadlet.lifecycle` (action start)."},
	},
	ActionUpdate: {
		Usage:          "Replaces the file of an installed quadlet (name from podman_quadlet.list) with content, keeping its application, and writes each extraFiles entry over the file of that name. An extra file left out stays as it is. systemd is reloaded, but a running unit keeps its old definition until podman_quadlet.lifecycle restart. Read the current text with podman_quadlet.file_get first. Podman 5.8 writes the new file over the old one without truncating it, so this server reads the current file first and pads a shorter content with trailing newlines to the old length (file_get then shows those blank lines). Extra files cannot be read back, so a replacement extra file must be at least as long as the old one. " + installDirNote + " A name that is not installed answers 404.",
		Aliases:        []string{"edit quadlet"},
		RelatedActions: []string{ActionFileGet, ActionPreview, ActionLifecycle},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Each extra file sent is written over the file of that name without truncating it (Podman 5.8), so one shorter than the file it replaces keeps the old file's tail after its own text.",
			When: []toolutil.DestructiveCondition{{Param: "extraFiles", Present: true}},
		},
		Params: map[string]toolutil.ParamNote{
			"name":           {Description: installedNameNote, Example: exampleQuadletName},
			"content":        {Description: "The new text of the quadlet file, replacing the old one whole: read the current text with `podman_quadlet.file_get` and edit it. Systemd unit syntax with the section of the quadlet's type, passed to Podman without parsing, after the trailing newlines this server adds when it is shorter than the current file.", Example: exampleContent},
			extraFileName:    {Description: extraNameNote, Example: exampleExtraName},
			extraFileContent: {Description: updateExtraContentNote, Example: exampleExtraBody},
		},
		Example: map[string]any{"name": exampleQuadletName, "content": exampleContent, "extraFiles": exampleExtraFiles},
		NextSteps: []string{
			"Check quadletErrors, which lists the files Podman refused even though the call succeeded. A running unit keeps its old definition until it is restarted with `podman_quadlet.lifecycle` (action restart, with confirm).",
			"A 409 (outside the Podman quadlet install directory) names the file on the host. Edit it there, reload systemd there (systemctl daemon-reload), then restart the unit with `podman_quadlet.lifecycle`.",
		},
		Handler: update,
	},
	ActionDelete: {
		Usage:          "Removes an installed quadlet (name from podman_quadlet.list), as podman quadlet rm --force: its unit is stopped (a .container quadlet's container goes with its anonymous volumes, a .pod or .kube quadlet's pods go down), and the file and the extra files installed with it are deleted (except those of a create that answered 400 for an extra file sorting before the quadlet's name, which stay on the host). Returns removed and errors. A failure Podman reports for the quadlet answers 409 with the reason, and a name that is not installed answers 404. A quadlet whose file no longer parses answers 409 yet is removed, and the container its unit had started keeps running (remove it with container.delete). A quadlet that belongs to an application (app in the list, Podman 6.1 or later) is not removed: Arcane does not send Podman's recursive option, so Podman refuses with recursive option is not set and the call fails with 500. A quadlet stored outside the install directory, which podman_quadlet.update refuses, is removed too. Each call removes one file: when the name is installed both in the install directory and elsewhere, the first call normally removes the install directory's, answers removed and leaves the other, from which a later start runs the unit, so look for the name in podman_quadlet.list afterwards. Images stay, as does the network a .network quadlet created, and so do named volumes but those a .kube quadlet's stop removes. " + kubeDownNote,
		Aliases:        []string{"podman quadlet rm"},
		RelatedActions: []string{ActionList, ActionLifecycle},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The quadlet's unit is stopped first. " + stopNote + " " + kubeDownNote + " The extra files installed with the quadlet are deleted too, except those of a create that answered 400 for an extra file.",
		},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "File name of the quadlet to remove with its type extension, as name in the answer of `podman_quadlet.list` (web.container). Arcane passes it to Podman as given. A quadlet whose app is set in that list cannot be removed through this action: Podman refuses because Arcane does not send its recursive option.", Example: exampleQuadletName},
		},
		Example:   map[string]any{"name": exampleQuadletName},
		NextSteps: []string{"Images, networks and named volumes the quadlet used stay on the host (but the volumes a .kube quadlet with KubeDownForce=true removed): remove them with `image.delete`, `network.delete` and `volume.delete` when nothing else uses them."},
	},
	ActionLifecycle: {
		Usage: "Starts, stops or restarts the systemd unit of an installed quadlet (name from podman_quadlet.list, action start, stop or restart) and returns the unit's state after the job (name, description, loadState, activeState, subState). stop and restart need confirm=true, and so does start of a quadlet whose name ends in .kube. " + stopNote + " So stop and restart delete a .container quadlet's container and that data (restart then creates a new container), and stop and restart ask for every type. " + kubeNote + " start of another type runs the unit, whose podman run --replace removes any other container already using the quadlet's container name (systemd-<name> unless ContainerName= sets one), but that is rare and such a start stays unconfirmed. " + dependencyNote + " A job that does not end in done (a unit that fails to start) answers 409 (job failed), and podman_quadlet.journal then says why, where Arcane can read the journal. " + reloadNote + " A template (name@.container) answers 409 too. Arcane reaches systemd over D-Bus, so this works only when it reaches the Podman host's bus (podman.status systemdAvailable, else 503). Containers a quadlet runs are also started, stopped and restarted through their unit by container.lifecycle, while container.redeploy, container.edit and container.delete refuse them with 409. Arcane finds the unit by the container's PODMAN_SYSTEMD_UNIT label, checks that systemd has that unit loaded and that it owns the container's conmon process, so only a running container goes through it, and it does not check that the unit is a quadlet's: for a running container of a .kube quadlet, or of a unit of Podman's podman-kube@ template (which labels its containers the same way and stops with podman kube down without --force), container.lifecycle stop stops the whole unit (podman kube down, as above, secrets included) and restart replays the manifest, and container.lifecycle, which reads the container and its unit first, asks for both. Its start reaches the unit only for a container already running, which changes nothing.",
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "action", Values: []any{"stop", "restart"}},
			{Param: "name", Holds: isKubeQuadlet, Says: kubeQuadletSays},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: stopNote + " A restart then starts a new container. " + kubeNote,
		},
		Aliases:        []string{"systemctl start quadlet", "restart quadlet"},
		RelatedActions: []string{ActionGet, ActionJournal, ActionUpdate, "container.list"},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: installedNameNote + " The unit acted on is the quadlet's unitName.", Example: exampleQuadletName},
		},
		Example: map[string]any{"name": exampleQuadletName, "action": "start"},
		NextSteps: []string{
			"After a start or restart, `podman_quadlet.get` lists the containers the unit now runs, whose ids `container.logs` takes.",
			"When it answers 409 (job failed), read what the unit printed with `podman_quadlet.journal`, or with journalctl on the host where Arcane cannot read the journal (journalAvailable false in `podman_quadlet.get`). When it answers 409 (has no systemd unit), the status in `podman_quadlet.get` names a syntax error, and `podman_quadlet.preview` with the text of `podman_quadlet.file_get` says what else the generator refuses, where Arcane has the generator.",
		},
	},
}

// quadletFile is the part of Arcane's answer to get-podman-quadlet-file
// that update reads: the current text of the quadlet file.
type quadletFile struct {
	Data struct {
		Content string `json:"content"`
	} `json:"data"`
}

// update runs podman_quadlet.update with the content padded to the length
// of the current file. Podman 5.8 writes a replaced quadlet file over the
// old one without truncating it (seen live on the e2e estate: a shorter
// text kept the old file's tail, which once broke the unit), so the file
// is read first, from the update's own path plus /file, and a shorter
// content gets trailing newlines, which unit syntax ignores.
func update(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	req, err := toolutil.BuildRequest(deps, spec, args)
	if err != nil {
		return nil, err
	}
	var current quadletFile
	if err = deps.Client.JSON(ctx, arcane.Request{Method: http.MethodGet, Path: req.Path + "/file"}, &current); err != nil {
		return nil, fmt.Errorf("reading the current quadlet file to write the new content over it whole: %w", err)
	}
	return toolutil.ExecuteREST(ctx, deps, spec, padContent(args, len(current.Data.Content)))
}

// padContent returns args with content padded by newlines to size bytes,
// or args itself when content is at least that long (or not a string,
// which validation already refused).
func padContent(args map[string]any, size int) map[string]any {
	content, ok := args["content"].(string)
	if !ok || len(content) >= size {
		return args
	}
	padded := maps.Clone(args)
	padded["content"] = content + strings.Repeat("\n", size-len(content))
	return padded
}

// Specs returns the podman_quadlet domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
