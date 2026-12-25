// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_tool_reference writes the tool reference of the documentation
// site from the real catalog: one page per domain listing every action (ID,
// title, description, a behavior line, the meta and individual tool that
// reach it, the Arcane routes it covers, its access, usage, example, next
// steps and a parameter table), plus an index page, in English under
// site/src/content/docs/reference/tools and in Spanish under
// site/src/content/docs/es/reference/tools.
//
// Titles, descriptions and usage notes come from the catalog (Arcane's own
// wording, in English); everything the generator itself writes is localized.
// A domain's overview and sample questions are hand-written in both
// languages, one file per domain in internal/domaindocs.
//
//	go run ./cmd/gen_tool_reference          # write
//	go run ./cmd/gen_tool_reference -check   # fail if anything is stale
//	go run ./cmd/gen_tool_reference -open    # list the domains without an overview
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// basePath is the site's base. Internal links carry the page's locale
// themselves: English pages link to basePath/..., Spanish ones to
// basePath/es/... (see locale.base).
const basePath = "/arcane-mcp"

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gen_tool_reference", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "report stale generated pages instead of writing them")
	open := flags.Bool("open", false, "list the domains whose overview is still an open item, and write nothing")
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *open {
		return listOpen(stdout, stderr)
	}
	if err := run(*root, *check); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_tool_reference:", err)
		return 1
	}
	return 0
}

// locale holds every string the generator writes in one language.
type locale struct {
	dir  string // content directory, relative to site/src/content/docs
	base string // prefix of every internal link: basePath plus the locale segment

	indexTitle, indexDescription, indexLabel string
	indexIntro                               func(actions, domains int, version string) string
	indexColumns                             [6]string // domain, actions, read, write, destructive, meta tool

	domainDescription func(domain string, n int) string
	domainIntro       func(domain, meta string, n int) string
	// confirmation says, on a page with a destructive action, how one is
	// confirmed; base is the locale's link prefix.
	confirmation   func(base string) string
	summaryHeading string
	summaryColumns [3]string // action, title, kind
	detailsHeading string

	kindRead, kindWrite, kindDestructive string
	labelMeta, labelIndividual           string
	labelRoute, labelOperation           string
	labelUsage, labelRelated             string
	labelSince                           string
	// access is how the Access line words what Arcane requires.
	access                    accessWords
	labelParams, labelExample string
	labelNextSteps            string
	metaCall                  func(tool, action string) string
	websocket                 string
	// behavior words the Behavior line (behaviorLine).
	behavior behaviorWords
	// params heads the parameter table (paramTable).
	params paramWords
	// lang selects the language of a domain's overview and questions.
	lang                 string
	labelSampleQuestions string
}

// behaviorWords is how one language words an action's behavior line.
type behaviorWords struct {
	label, readOnly, writes, idempotent, notIdempotent string
	destructive                                        string
	// destructiveWhen is the clause of a conditionally destructive action;
	// %s is the condition.
	destructiveWhen string
	access          string
}

// paramWords is how one language heads the parameter table.
type paramWords struct {
	name, typ, required, values, description string
	yes, no, defaultValue                    string
}

// accessWords is how one language words an action's access (D59).
type accessWords struct {
	label, labelCredentials, labelNote string
	// permission and permissions open the list of one or several.
	permission, permissions string
	// inEnvironment and global say where a grant satisfies a permission.
	inEnvironment, global string
	and                   string
	// roles and rolesAll introduce the built-in roles that hold the one
	// permission, or every one of several.
	roles, rolesAll      string
	admin, authenticated string
	public               string
	credentials          map[string]string
	// byArgument opens the list of the permission each value of an
	// argument needs, the argument's name its verb.
	byArgument string
}

// locales holds the English and the Spanish reference.
var locales = []locale{
	{
		dir:              "reference/tools",
		base:             basePath,
		indexTitle:       "Tool reference",
		indexLabel:       "All domains",
		indexDescription: "Every arcane-mcp action, by domain, generated from the catalog.",
		indexIntro: func(actions, domains int, version string) string {
			return fmt.Sprintf("arcane-mcp exposes **%d actions in %d domains** for Arcane %s. Each domain page opens with what the domain is for and a few sample questions where they are written, then lists every action with a behavior line (whether it reads or writes, is idempotent or destructive, and the access it needs), a table of its parameters (type, whether required, default or allowed values, and what they mean), an example call and the next steps where they are written, the tool that reaches it on the meta and individual surfaces, the Arcane routes it covers, and what Arcane requires of the credential that calls it: the permissions and where they must be granted, the built-in roles that hold them, the credentials that can succeed, and what its handler checks beyond the route. On the default dynamic surface every action runs through `arcane_execute_action` with its canonical ID.\n\nThe titles and descriptions are Arcane's own, taken from its OpenAPI document or from this server's hand-written actions.", actions, domains, version)
		},
		indexColumns: [6]string{"Domain", "Actions", "Read", "Write", "Destructive", "Meta tool"},
		domainDescription: func(domain string, n int) string {
			return fmt.Sprintf("The %d arcane-mcp actions of the %s domain.", n, domain)
		},
		domainIntro: func(domain, meta string, n int) string {
			return fmt.Sprintf("The `%s` domain has %s. On the meta surface they are all reached through `%s`; on the individual surface each one is its own tool; on the dynamic surface run them with `arcane_execute_action` and the canonical ID.", domain, plural(n, "action", "actions"), meta)
		},
		confirmation: func(base string) string {
			return "A destructive action runs only once confirmed: with `confirm: true` in the call (top level on `arcane_execute_action` and the meta tool, a parameter of the individual tool), or, on a call without it, with the user's answer to the question the server asks through MCP elicitation when the client supports it (`ARCANE_MCP_ELICITATION`, on by default, never in safe mode). Read-only mode hides every action that writes, and safe mode answers it with a preview instead of sending it (a destructive call without `confirm: true` is refused first, as everywhere when the user cannot be asked). See [Confirmation of destructive actions](" + base + "/safety/#confirmation-of-destructive-actions)."
		},
		summaryHeading:  "Summary",
		summaryColumns:  [3]string{"Action", "Title", "Kind"},
		detailsHeading:  "Actions",
		kindRead:        "read",
		kindWrite:       "write",
		kindDestructive: "destructive",
		labelMeta:       "Meta tool",
		labelIndividual: "Individual tool",
		labelRoute:      "Arcane route",
		labelOperation:  "Operation ID",
		labelUsage:      "Usage",
		labelRelated:    "Related actions",
		labelSince:      "Since",
		access: accessWords{
			label: "Access", labelCredentials: "Credentials", labelNote: "Access note",
			permission: "permission", permissions: "permissions",
			inEnvironment: "in the environment it acts on (or globally)", global: "granted globally",
			and: "and", roles: "Built-in roles that hold it", rolesAll: "Built-in roles that hold them all",
			admin: "a global administrator", authenticated: "a signed-in caller (the route checks no permission)",
			public: "none (no authentication)",
			credentials: map[string]string{
				toolutil.CredentialAPIKey: "user API key", toolutil.CredentialEnvironmentToken: "environment access token",
				toolutil.CredentialSession: "logged-in session",
			},
			byArgument: "the permission its `%s` argument chooses:",
		},
		labelParams:    "Parameters",
		labelExample:   "Example",
		labelNextSteps: "Next steps",
		metaCall: func(tool, action string) string {
			return fmt.Sprintf("`%s` with `\"action\": %q`", tool, action)
		},
		websocket: "WebSocket",
		behavior: behaviorWords{
			label: "Behavior", readOnly: "read-only", writes: "writes", idempotent: "idempotent", notIdempotent: "not idempotent",
			destructive: "destructive (runs only once confirmed)", destructiveWhen: "destructive only when %s (those calls run only once confirmed)",
			access: "access",
		},
		params: paramWords{
			name: "Parameter", typ: "Type", required: "Required", values: "Default or values", description: "Description",
			yes: "yes", no: "no", defaultValue: "default",
		},
		lang:                 "en",
		labelSampleQuestions: "Sample questions",
	},
	{
		dir:              "es/reference/tools",
		base:             basePath + "/es",
		indexTitle:       "Referencia de herramientas",
		indexLabel:       "Todos los dominios",
		indexDescription: "Todas las acciones de arcane-mcp, por dominio, generadas a partir del catálogo.",
		indexIntro: func(actions, domains int, version string) string {
			return fmt.Sprintf("arcane-mcp expone **%d acciones en %d dominios** para Arcane %s. La página de cada dominio empieza con para qué sirve el dominio y unas preguntas de ejemplo donde están escritas, y recoge todas sus acciones con una línea de comportamiento (si leen o escriben, si son idempotentes o destructivas y el acceso que necesitan), una tabla de sus parámetros (tipo, si es obligatorio, valor por defecto o valores admitidos, y lo que significan), una llamada de ejemplo y los siguientes pasos donde están escritos, la herramienta que las alcanza en las superficies meta e individual, las rutas de Arcane que cubren y lo que Arcane exige a la credencial que las llama: los permisos y dónde deben concederse, los roles predefinidos que los tienen, las credenciales que pueden funcionar y lo que su manejador comprueba además de la ruta. En la superficie dinámica, la predeterminada, todas se ejecutan con `arcane_execute_action` y su ID canónico.\n\nLos títulos y las descripciones son los del propio Arcane, tomados de su documento OpenAPI o de las acciones escritas a mano en este servidor, y se mantienen en inglés.", actions, domains, version)
		},
		// Short words: with longer ones the table is wider than its column on a
		// desktop, and it stacks (site/src/lib/wide-tables.test.mjs) or scrolls.
		// The last column is as wide as arcane_federated_credential.
		indexColumns: [6]string{"Dominio", "Total", "Leen", "Escriben", "Destruyen", "Meta-herramienta"},
		domainDescription: func(domain string, n int) string {
			return fmt.Sprintf("Las %d acciones de arcane-mcp del dominio %s.", n, domain)
		},
		domainIntro: func(domain, meta string, n int) string {
			return fmt.Sprintf("El dominio `%s` tiene %s. En la superficie meta se alcanzan todas a través de `%s`; en la individual, cada una es una herramienta propia; en la dinámica se ejecutan con `arcane_execute_action` y el ID canónico.", domain, plural(n, "acción", "acciones"), meta)
		},
		confirmation: func(base string) string {
			return "Una acción destructiva solo se ejecuta una vez confirmada: con `confirm: true` en la llamada (en el nivel superior de `arcane_execute_action` y de la meta-herramienta, un parámetro de la herramienta individual) o, en una llamada sin él, con la respuesta del usuario a la pregunta que el servidor hace por elicitación MCP cuando el cliente la admite (`ARCANE_MCP_ELICITATION`, activada por defecto, nunca en modo seguro). El modo de solo lectura oculta todas las acciones que escriben, y el modo seguro les responde con una vista previa en lugar de enviarlas (una llamada destructiva sin `confirm: true` se rechaza antes, como siempre que no se puede preguntar al usuario). Consulta [Confirmación de las acciones destructivas](" + base + "/safety/#confirmación-de-las-acciones-destructivas)."
		},
		summaryHeading:  "Resumen",
		summaryColumns:  [3]string{"Acción", "Título", "Tipo"},
		detailsHeading:  "Acciones",
		kindRead:        "lectura",
		kindWrite:       "escritura",
		kindDestructive: "destructiva",
		labelMeta:       "Meta-herramienta",
		labelIndividual: "Herramienta individual",
		labelRoute:      "Ruta de Arcane",
		labelOperation:  "ID de operación",
		labelUsage:      "Uso",
		labelRelated:    "Acciones relacionadas",
		labelSince:      "Desde",
		access: accessWords{ //nolint:gosec // G101: words that name credentials, not credentials
			label: "Acceso", labelCredentials: "Credenciales", labelNote: "Nota de acceso",
			permission: "permiso", permissions: "permisos",
			inEnvironment: "en el entorno sobre el que actúa (o globalmente)", global: "concedido globalmente",
			and: "y", roles: "Roles predefinidos que lo tienen", rolesAll: "Roles predefinidos que los tienen todos",
			admin: "un administrador global", authenticated: "un usuario autenticado (la ruta no comprueba ningún permiso)",
			public: "ninguno (sin autenticación)",
			credentials: map[string]string{
				toolutil.CredentialAPIKey: "clave de API de usuario", toolutil.CredentialEnvironmentToken: "token de acceso de entorno",
				toolutil.CredentialSession: "sesión iniciada",
			},
			byArgument: "el permiso que elige su argumento `%s`:",
		},
		labelParams:    "Parámetros",
		labelExample:   "Ejemplo",
		labelNextSteps: "Siguientes pasos",
		metaCall: func(tool, action string) string {
			return fmt.Sprintf("`%s` con `\"action\": %q`", tool, action)
		},
		websocket: "WebSocket",
		behavior: behaviorWords{
			label: "Comportamiento", readOnly: "solo lectura", writes: "escribe", idempotent: "idempotente", notIdempotent: "no idempotente",
			destructive: "destructiva (solo se ejecuta una vez confirmada)", destructiveWhen: "destructiva solo cuando %s (esas llamadas solo se ejecutan una vez confirmadas)",
			access: "acceso",
		},
		params: paramWords{
			name: "Parámetro", typ: "Tipo", required: "Obligatorio", values: "Por defecto o valores", description: "Descripción",
			yes: "sí", no: "no", defaultValue: "por defecto",
		},
		lang:                 "es",
		labelSampleQuestions: "Preguntas de ejemplo",
	},
}

const docsDir = "site/src/content/docs"

// overviewFiles holds the domains' overviews: domaindocs.Files, or a
// test's.
var overviewFiles fs.FS = domaindocs.Files

const banner = "<!-- Generated by cmd/gen_tool_reference from the catalog. DO NOT EDIT: run `make gen-tool-reference`. -->\n"

// listOpen prints the domains whose overview is an open item, one per
// line, and how many of how many are written.
func listOpen(stdout, stderr io.Writer) int {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err == nil {
		var overviews map[string]domaindocs.Overview
		overviews, err = domaindocs.Load(overviewFiles, cat)
		if err == nil {
			open := domaindocs.Open(overviews)
			for _, d := range open {
				_, _ = fmt.Fprintln(stdout, d)
			}
			_, _ = fmt.Fprintf(stdout, "%d of %d domain overviews written, %d open\n", len(cat.Domains())-len(open), len(cat.Domains()), len(open))
			return 0
		}
	}
	_, _ = fmt.Fprintln(stderr, "gen_tool_reference:", err)
	return 1
}

func run(root string, check bool) error {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return err
	}
	overviews, err := domaindocs.Load(overviewFiles, cat)
	if err != nil {
		return err
	}
	routes, err := routesByAction()
	if err != nil {
		return err
	}
	version := strings.TrimSpace(api.ArcaneVersion)

	var stale []string
	for _, loc := range locales {
		want := map[string][]byte{}
		want["index.md"] = renderIndex(loc, cat, version)
		for i, domain := range cat.Domains() {
			want[domain+".md"] = renderDomain(loc, domain, i+1, overviews[domain], cat.ByDomain(domain), routes)
		}
		dir := filepath.Join(root, docsDir, filepath.FromSlash(loc.dir))
		s, syncErr := syncDir(dir, want, check)
		if syncErr != nil {
			return syncErr
		}
		stale = append(stale, s...)
	}
	if len(stale) > 0 {
		return fmt.Errorf("stale tool reference pages (run go run ./cmd/gen_tool_reference):\n  %s", strings.Join(stale, "\n  "))
	}
	return nil
}

// fileHolds reports whether the file at path exists and holds content.
func fileHolds(path string, content []byte) bool {
	old, err := os.ReadFile(filepath.Clean(path))
	return err == nil && bytes.Equal(old, content)
}

// syncDir writes want into dir and removes pages the catalog no longer has, or
// in check mode reports the differences.
func syncDir(dir string, want map[string][]byte, check bool) ([]string, error) {
	existing, err := pagesIn(dir)
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, name := range slices.Sorted(maps.Keys(want)) {
		path := filepath.Join(dir, name)
		if check {
			if !fileHolds(path, want[name]) {
				stale = append(stale, path)
			}
			continue
		}
		if err = os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // documentation sources are world-readable
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
		if err = os.WriteFile(path, want[name], 0o644); err != nil { //nolint:gosec // documentation sources are world-readable
			return nil, fmt.Errorf("write %s: %w", path, err)
		}
	}
	for _, name := range existing {
		if _, ok := want[name]; ok {
			continue
		}
		path := filepath.Join(dir, name)
		if check {
			stale = append(stale, path+" (no longer in the catalog)")
			continue
		}
		if err = os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove %s: %w", path, err)
		}
	}
	sort.Strings(stale)
	return stale, nil
}

// pagesIn is the names of the Markdown files in dir, none when dir does not
// exist.
func pagesIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// route is one Arcane route an action covers.
type route struct {
	method, path string
	websocket    bool
}

// routesByAction maps every action ID to the Arcane routes it covers, from
// the same inventory cmd/audit_1to1 checks.
func routesByAction() (map[string][]route, error) {
	inv, err := inventory.Load()
	if err != nil {
		return nil, err
	}
	out := map[string][]route{}
	for _, op := range inv.Operations() {
		id := inv.Mappings[op.ID].ID()
		out[id] = append(out[id], route{method: op.Method, path: "/api" + op.Path})
	}
	for _, er := range inv.Extra {
		if _, ok := inv.Allow[er.ID]; ok {
			continue
		}
		if id := er.ActionID(); id != "" {
			out[id] = append(out[id], route{method: er.Method, path: "/api" + er.Path, websocket: er.Kind == "websocket"})
		}
	}
	for id := range out {
		sortRoutes(out[id])
	}
	return out, nil
}

// sortRoutes orders one action's routes by path, then by method.
func sortRoutes(rs []route) {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].path != rs[j].path {
			return rs[i].path < rs[j].path
		}
		return rs[i].method < rs[j].method
	})
}

func kind(loc locale, s *toolutil.ActionSpec) string {
	switch {
	case s.Destructive:
		return loc.kindDestructive
	case s.Mutating:
		return loc.kindWrite
	default:
		return loc.kindRead
	}
}

func renderIndex(loc locale, cat *actioncatalog.Catalog, version string) []byte {
	var b strings.Builder
	frontmatter(&b, loc.indexTitle, loc.indexDescription, loc.indexLabel, 0)
	b.WriteString(loc.indexIntro(cat.Len(), len(cat.Domains()), version))
	b.WriteString("\n\n")
	c := loc.indexColumns
	fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", c[0], c[1], c[2], c[3], c[4], c[5])
	b.WriteString("| --- | ---: | ---: | ---: | ---: | --- |\n")
	var total, reads, writes, destr int
	for _, domain := range cat.Domains() {
		var r, w, d int
		actions := cat.ByDomain(domain)
		for _, s := range actions {
			switch {
			case s.Destructive:
				d++
			case s.Mutating:
				w++
			default:
				r++
			}
		}
		total, reads, writes, destr = total+len(actions), reads+r, writes+w, destr+d
		fmt.Fprintf(&b, "| [`%s`](%s/reference/tools/%s/) | %d | %d | %d | %d | `%s` |\n",
			domain, loc.base, domain, len(actions), r, w, d, actioncatalog.MetaToolName(domain))
	}
	fmt.Fprintf(&b, "| **%d** | **%d** | **%d** | **%d** | **%d** | |\n", len(cat.Domains()), total, reads, writes, destr)
	return []byte(b.String())
}

func renderDomain(loc locale, domain string, order int, o domaindocs.Overview, actions []*toolutil.ActionSpec, routes map[string][]route) []byte {
	var b strings.Builder
	meta := actioncatalog.MetaToolName(domain)
	frontmatter(&b, domain, loc.domainDescription(domain, len(actions)), domain, order)
	writeOverview(&b, loc, o)
	b.WriteString(loc.domainIntro(domain, meta, len(actions)))
	b.WriteString("\n\n")
	if slices.ContainsFunc(actions, func(s *toolutil.ActionSpec) bool { return s.Destructive }) {
		b.WriteString(loc.confirmation(loc.base))
		b.WriteString("\n\n")
	}
	writeQuestions(&b, loc, o)

	fmt.Fprintf(&b, "## %s\n\n", loc.summaryHeading)
	c := loc.summaryColumns
	fmt.Fprintf(&b, "| %s | %s | %s |\n| --- | --- | --- |\n", c[0], c[1], c[2])
	for _, s := range actions {
		fmt.Fprintf(&b, "| [`%s`](#%s) | %s | %s |\n", s.ID, anchor(s.ID), cell(s.Title), kind(loc, s))
	}
	fmt.Fprintf(&b, "\n## %s\n", loc.detailsHeading)
	for _, s := range actions {
		writeAction(&b, loc, meta, s, routes[s.ID])
	}
	return []byte(b.String())
}

// writeAction writes one action's details: kind, parameters, tools,
// routes, usage, related actions, example and next steps.
func writeAction(b *strings.Builder, loc locale, meta string, s *toolutil.ActionSpec, rs []route) {
	fmt.Fprintf(b, "\n### `%s`\n\n", s.ID)
	fmt.Fprintf(b, "**%s**\n\n", inline(strings.TrimSuffix(strings.TrimSpace(s.Title), ".")))
	if d := paragraph(s.Description); d != "" && d != inline(s.Title) {
		b.WriteString(d)
		b.WriteString("\n\n")
	}
	fmt.Fprintf(b, "- **%s:** %s\n", loc.behavior.label, behaviorLine(loc.behavior, s))
	fmt.Fprintf(b, "- **%s:** %s\n", loc.labelMeta, loc.metaCall(meta, s.Action))
	fmt.Fprintf(b, "- **%s:** `%s`\n", loc.labelIndividual, actioncatalog.IndividualToolName(s.ID))
	if len(rs) == 0 && s.Method != "" {
		rs = []route{{method: s.Method, path: "/api" + s.Path}}
	}
	for _, r := range rs {
		fmt.Fprintf(b, "- **%s:** `%s %s`", loc.labelRoute, r.method, r.path)
		if r.websocket {
			fmt.Fprintf(b, " (%s)", loc.websocket)
		}
		b.WriteString("\n")
	}
	if s.OperationID != "" {
		fmt.Fprintf(b, "- **%s:** `%s`\n", loc.labelOperation, s.OperationID)
	}
	if s.Since != "" {
		fmt.Fprintf(b, "- **%s:** Arcane %s\n", loc.labelSince, s.Since)
	}
	writeAccess(b, loc.access, s.Access)
	if u := strings.TrimSpace(s.Usage); u != "" {
		fmt.Fprintf(b, "- **%s:** %s\n", loc.labelUsage, inline(u))
	}
	if len(s.RelatedActions) > 0 {
		fmt.Fprintf(b, "- **%s:** `%s`\n", loc.labelRelated, strings.Join(s.RelatedActions, "`, `"))
	}
	if s.Example != nil {
		fmt.Fprintf(b, "- **%s:** `%s`\n", loc.labelExample, toolutil.JSONText(s.Example, ""))
	}
	if len(s.NextSteps) > 0 {
		fmt.Fprintf(b, "- **%s:**\n", loc.labelNextSteps)
		for _, step := range s.NextSteps {
			fmt.Fprintf(b, "  - %s\n", inline(step))
		}
	}
	writeParams(b, loc, s)
}

// behaviorLine is what a call of the action does in a few words: whether
// it reads or writes, whether repeating it changes the outcome, whether it
// is destructive (always, or only for some arguments) and what Arcane
// requires of the credential (toolutil.Access.Tag, English as the access
// note).
func behaviorLine(w behaviorWords, s *toolutil.ActionSpec) string {
	parts := []string{w.readOnly}
	if s.Mutating {
		parts = []string{w.writes}
	}
	if s.Idempotent {
		parts = append(parts, w.idempotent)
	} else {
		parts = append(parts, w.notIdempotent)
	}
	switch {
	case s.ConditionallyDestructive():
		parts = append(parts, fmt.Sprintf(w.destructiveWhen, "`"+s.DestructiveWhenText()+"`"))
	case s.Destructive:
		parts = append(parts, w.destructive)
	}
	line := strings.Join(parts, ", ")
	if tag := s.Access.Tag(); tag != "" {
		line += "; " + w.access + ": " + inline(tag)
	}
	return line
}

// byArgumentText lists the permissions each value of a's argument needs,
// and where a grant satisfies each: "the permission its `action` argument
// chooses: `kill`: `containers:kill` in the environment it acts on (or
// globally), ...".
func byArgumentText(w accessWords, a toolutil.Access) string {
	parts := make([]string, 0, len(a.ByValue))
	for _, v := range a.ByValue {
		parts = append(parts, "`"+v.Value+"`: "+grantsText(w, a.ForValue(v.Value).Permissions))
	}
	return fmt.Sprintf(w.byArgument, a.Argument) + " " + strings.Join(parts, ", ")
}

// grantsText lists permissions, all of them needed, each with where a grant
// satisfies it.
func grantsText(w accessWords, permissions []toolutil.Permission) string {
	grants := make([]string, 0, len(permissions))
	for _, p := range permissions {
		where := w.inEnvironment
		if p.Resolved == toolutil.ResolvedGlobal {
			where = w.global
		}
		grants = append(grants, "`"+p.Name+"` "+where)
	}
	return strings.Join(grants, " "+w.and+" ")
}

// permissionText says which permissions the action needs and where a grant
// satisfies each, those its argument chooses by value, and the built-in
// roles that hold them.
func permissionText(w accessWords, a toolutil.Access) string {
	noun, rolesLabel := w.permission, w.roles
	if len(a.Permissions) > 1 {
		noun, rolesLabel = w.permissions, w.rolesAll
	}
	text := noun + " " + grantsText(w, a.Permissions)
	if a.Argument != "" {
		text = byArgumentText(w, a)
		rolesLabel = w.rolesAll
	}
	if roles := a.Roles(); len(roles) > 0 {
		text += ". " + rolesLabel + ": `" + strings.Join(roles, "`, `") + "`"
	}
	return text
}

// writeAccess writes what Arcane requires of the credential for the
// action (D59): the permissions and where a grant satisfies each, with the
// built-in roles that hold them, or a global administrator, a signed-in
// caller or nothing; the credentials that can succeed; and the note on what
// the handler checks beyond the route (English prose, as Arcane's
// descriptions). Nothing for a spec without a class.
func writeAccess(b *strings.Builder, w accessWords, a toolutil.Access) {
	var text string
	switch a.Class {
	case toolutil.AccessPermission:
		text = permissionText(w, a)
	case toolutil.AccessAdmin:
		text = w.admin
	case toolutil.AccessAuthenticated:
		text = w.authenticated
	case toolutil.AccessPublic:
		text = w.public
	default:
		return
	}
	fmt.Fprintf(b, "- **%s:** %s\n", w.label, text)
	if len(a.Credentials) > 0 {
		names := make([]string, 0, len(a.Credentials))
		for _, c := range a.Credentials {
			names = append(names, w.credentials[c])
		}
		fmt.Fprintf(b, "- **%s:** %s\n", w.labelCredentials, strings.Join(names, ", "))
	}
	if a.Note != "" {
		fmt.Fprintf(b, "- **%s:** %s\n", w.labelNote, inline(a.Note))
	}
}

// writeParams writes an action's parameter table: path, type, whether its
// parent requires it, its default or allowed values where the schema has
// them, and the description the model is served (English, as Arcane's).
// Every top-level parameter is listed, a nested one (toolutil.SchemaParams)
// only once it has a description, so a page shows what is written without
// spelling out every field of a large body.
func writeParams(b *strings.Builder, loc locale, s *toolutil.ActionSpec) {
	var rows []toolutil.SchemaParam
	for _, p := range toolutil.SchemaParams(s.InputSchema) {
		if !p.Nested() || p.Described() {
			rows = append(rows, p)
		}
	}
	if len(rows) == 0 {
		return
	}
	w := loc.params
	fmt.Fprintf(b, "\n**%s:**\n\n", loc.labelParams)
	fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n| --- | --- | --- | --- | --- |\n", w.name, w.typ, w.required, w.values, w.description)
	for _, p := range rows {
		typ := paramType(p.Prop)
		if t := paramType(p.Target); t != "any" {
			typ = t // the type of the schema a "$ref" names
		}
		required := w.no
		if p.Required {
			required = w.yes
		}
		fmt.Fprintf(b, "| `%s` | %s | %s | %s | %s |\n", p.Path, typ, required, paramValues(w, p), cell(description(p)))
	}
}

// paramValues is a parameter's allowed values and default, from its own
// schema or the one its "$ref" names: "`a`, `b` (default `a`)", "default
// `20`", or "" when the schema states neither.
func paramValues(w paramWords, p toolutil.SchemaParam) string {
	var enum []any
	var def any
	for _, n := range []map[string]any{p.Target, p.Prop} {
		if e, ok := n["enum"].([]any); ok {
			enum = e
		}
		if d, ok := n["default"]; ok {
			def = d
		}
	}
	values := make([]string, 0, len(enum))
	for _, v := range enum {
		values = append(values, code(v))
	}
	text := strings.Join(values, ", ")
	if def == nil {
		return text
	}
	if text != "" {
		return text + " (" + w.defaultValue + " " + code(def) + ")"
	}
	return w.defaultValue + " " + code(def)
}

// code is a value as inline code in a table cell: a string as it is, any
// other value (or a string holding a backtick) as JSON.
func code(v any) string {
	text, ok := v.(string)
	if !ok || strings.Contains(text, "`") {
		text = toolutil.JSONText(v, "")
	}
	return "`" + strings.ReplaceAll(text, "|", `\|`) + "`"
}

// description is a parameter's own description, or the one of the schema
// its "$ref" names.
func description(p toolutil.SchemaParam) string {
	for _, n := range []map[string]any{p.Prop, p.Target} {
		if d, _ := n["description"].(string); strings.TrimSpace(d) != "" {
			return d
		}
	}
	return ""
}

// paramType names a property's type for the reference: its JSON Schema
// type without null, object for a reference to a component, any when the
// schema says neither.
func paramType(prop map[string]any) string {
	var names []string
	switch t := prop["type"].(type) {
	case string:
		names = []string{t}
	case []any:
		for _, x := range t {
			if n, ok := x.(string); ok && n != "null" {
				names = append(names, n)
			}
		}
	}
	switch {
	case len(names) > 0:
		return strings.Join(names, " or ")
	case prop["$ref"] != nil:
		return "object"
	default:
		return "any"
	}
}

func frontmatter(b *strings.Builder, title, description, label string, order int) {
	b.WriteString("---\n")
	fmt.Fprintf(b, "title: %s\n", yamlString(title))
	fmt.Fprintf(b, "description: %s\n", yamlString(description))
	b.WriteString("editUrl: false\n")
	b.WriteString("sidebar:\n")
	fmt.Fprintf(b, "  label: %s\n", yamlString(label))
	fmt.Fprintf(b, "  order: %d\n", order)
	b.WriteString("---\n\n")
	b.WriteString(banner)
	b.WriteString("\n")
}

// yamlString quotes s as a YAML double-quoted scalar.
func yamlString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ")
	return `"` + r.Replace(s) + `"`
}

// anchor is the heading ID Starlight (github-slugger) gives "### `id`":
// lower case, with everything but letters, digits, '_', '-' and spaces
// removed; the dot of an action ID disappears.
func anchor(id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(id) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}

// inline makes catalog text safe as inline Markdown: one line, no raw HTML.
func inline(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(s)
}

// cell is inline text that can also sit in a table cell.
func cell(s string) string {
	return strings.ReplaceAll(inline(s), "|", `\|`)
}

// paragraph renders a possibly multi-line description as Markdown
// paragraphs without raw HTML and without lines that would start a heading.
func paragraph(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	var paras []string
	for p := range strings.SplitSeq(s, "\n\n") {
		if p = inline(p); p != "" {
			if strings.HasPrefix(p, "#") {
				p = `\` + p
			}
			paras = append(paras, p)
		}
	}
	return strings.Join(paras, "\n\n")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
