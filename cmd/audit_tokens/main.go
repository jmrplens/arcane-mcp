// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_tokens measures what each tool surface's tools/list costs and
// checks the figures the documentation quotes for it.
//
// For each surface (dynamic, meta, individual) it builds the server on the
// full catalog, lists its tools as a client does, and measures:
//
//   - wire bytes: the tools/list result as JSON, everything a client
//     receives (titles, annotations, icons, output schemas included);
//   - model bytes: the tool definitions a client passes to a model, which is
//     each tool's name, description, input schema and output schema
//     serialized as JSON (the shape of Anthropic's and OpenAI's tool
//     definitions, with the output schema MCP adds, which a client may pass
//     on and gitlab-mcp-server counts too, D35/D59); titles, annotations and
//     icons are display data and are not counted;
//   - tokens: an estimate of the model bytes in tokens
//     (served.EstimateTokens).
//
// With -check (the default) it then reads README.md, docs/*.md and the
// documentation site's pages, finds every token figure quoted on a line that
// names a surface ("dynamic ... ~750 tokens", "about 18 k tokens", "unos
// 94 k tokens"), and every KB or MB figure on such a line, and fails when one
// is more than -tolerance away from the measurement of the surface named last
// before it. A line that names its token figures ("%%tokens.meta%%", which the
// site's build writes from the file cmd/gen_site_stats keeps) has its sizes
// checked too. The output lists the measured figures, rounded the way the
// documentation writes them, so a stale page can be corrected.
//
// Usage:
//
//	go run ./cmd/audit_tokens             # measure and check the quoted figures
//	go run ./cmd/audit_tokens -check=false
//	go run ./cmd/audit_tokens -tolerance 0.1
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/served"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// surfaces in the order they are reported.
var surfaces = []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual}

// defaultTolerance is how far a quoted figure may be from the measurement:
// the pages round ("~18 k"), and the catalog's prose changes a little with
// every usage note.
const defaultTolerance = 0.15

// measurement is one surface's figures.
type measurement struct {
	Surface    string `json:"surface"`
	Tools      int    `json:"tools"`
	WireBytes  int    `json:"wireBytes"`
	ModelBytes int    `json:"modelBytes"`
	Tokens     int    `json:"tokens"`
}

// measure lists the tools of a server on surface over cat.
func measure(ctx context.Context, cat *actioncatalog.Catalog, surface string) (measurement, error) {
	server, err := wiring.NewServer(cat, nil, wiring.Options{Surface: surface})
	if err != nil {
		return measurement{}, fmt.Errorf("%s: %w", surface, err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return measurement{}, fmt.Errorf("%s: connect: %w", surface, err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "audit_tokens", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return measurement{}, fmt.Errorf("%s: client: %w", surface, err)
	}
	defer func() { _ = cs.Close() }()
	m := measurement{Surface: surface}
	var tools []*mcp.Tool
	cursor := ""
	for {
		res, listErr := cs.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if listErr != nil {
			return measurement{}, fmt.Errorf("%s: tools/list: %w", surface, listErr)
		}
		wire, encErr := json.Marshal(res)
		if encErr != nil {
			return measurement{}, fmt.Errorf("%s: encode: %w", surface, encErr)
		}
		m.WireBytes += len(wire)
		tools = append(tools, res.Tools...)
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	data, err := served.ModelDefinitions(tools)
	if err != nil {
		return measurement{}, fmt.Errorf("%s: encode: %w", surface, err)
	}
	m.Tools, m.ModelBytes, m.Tokens = len(tools), len(data), served.EstimateTokens(string(data))
	return m, nil
}

// claim is one figure a document quotes for a surface.
type claim struct {
	Source  string
	Line    int
	Surface string
	Unit    string // "tokens" or "bytes"
	Value   float64
	Text    string
}

var (
	surfaceWord = regexp.MustCompile(`\b(dynamic|meta|individual)\b`)
	// tokenFigure is "750 tokens", "18 k tokens", "~94k tokens", "18 000 tokens".
	tokenFigure = regexp.MustCompile(`(\d+(?:[ \x{00a0}.,]\d{3})*(?:[.,]\d+)?)\s*([kK])?\s*tokens\b`)
	// tokenName is a token figure a page names for the site's build to write,
	// "%%tokens.meta%% tokens": cmd/gen_site_stats keeps its value.
	tokenName = regexp.MustCompile(`%%tokens\.[a-z]+%%`)
	// sizeFigure is "3 KB", "73 KB", "1.2 MB".
	sizeFigure = regexp.MustCompile(`(\d+(?:[.,]\d+)?)\s*(KB|kB|MB)\b`)
)

// claimsIn finds the figures quoted in one document. Only lines that quote a
// token figure, typed or by its name, count: a size on any other line is of
// something else. A figure belongs to the surface named last before it.
func claimsIn(source, body string) []claim {
	var out []claim
	for i, line := range strings.Split(body, "\n") {
		if tokenFigure.MatchString(line) || tokenName.MatchString(line) {
			out = append(out, lineClaims(source, i+1, line)...)
		}
	}
	return out
}

// lineClaims are the token and size figures of one line, each given to the
// surface named last before it (figures before any surface are skipped).
func lineClaims(source string, n int, line string) []claim {
	var out []claim
	for _, m := range tokenFigure.FindAllStringSubmatchIndex(line, -1) {
		if s := surfaceBefore(line, m[0]); s != "" {
			v := parseNumber(line[m[2]:m[3]])
			if m[4] >= 0 {
				v *= 1000
			}
			out = append(out, claim{Source: source, Line: n, Surface: s, Unit: "tokens", Value: v, Text: line[m[0]:m[1]]})
		}
	}
	for _, m := range sizeFigure.FindAllStringSubmatchIndex(line, -1) {
		if s := surfaceBefore(line, m[0]); s != "" {
			v := parseNumber(line[m[2]:m[3]]) * 1000
			if line[m[4]:m[5]] == "MB" {
				v *= 1000
			}
			out = append(out, claim{Source: source, Line: n, Surface: s, Unit: "bytes", Value: v, Text: line[m[0]:m[1]]})
		}
	}
	return out
}

// surfaceBefore is the surface line names last before pos, or "".
func surfaceBefore(line string, pos int) string {
	s := ""
	for _, m := range surfaceWord.FindAllStringSubmatchIndex(line, -1) {
		if m[0] < pos {
			s = line[m[2]:m[3]]
		}
	}
	return s
}

// parseNumber reads "18 000", "18,000", "1.5" or "1,5": a separator followed
// by exactly three digits groups thousands, any other is the decimal point.
func parseNumber(s string) float64 {
	s = strings.NewReplacer("\u00a0", " ").Replace(s)
	var b strings.Builder
	parts := regexp.MustCompile(`[ .,]`).Split(s, -1)
	for i, p := range parts {
		if i > 0 && len(p) != 3 {
			b.WriteByte('.')
		}
		b.WriteString(p)
	}
	v, err := strconv.ParseFloat(b.String(), 64)
	if err != nil {
		return 0
	}
	return v
}

// documents are the files whose figures are checked, relative to root.
func documents(root string) ([]string, error) {
	var paths []string
	for _, pattern := range []string{"README.md", filepath.Join("docs", "*.md")} {
		m, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return nil, fmt.Errorf("glob %s: %w", pattern, err)
		}
		paths = append(paths, m...)
	}
	site := filepath.Join(root, "site", "src", "content", "docs")
	err := filepath.WalkDir(site, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "tools" && filepath.Base(filepath.Dir(path)) == "reference" {
			return filepath.SkipDir // the generated tool reference quotes no figures
		}
		if !d.IsDir() && (strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".mdx")) {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("walk %s: %w", site, err)
	}
	sort.Strings(paths)
	return paths, nil
}

// verdict compares a claim with the measurement of its surface.
func verdict(c claim, m measurement, tolerance float64) (measured float64, ok bool) {
	measured = float64(m.Tokens)
	if c.Unit == "bytes" {
		measured = float64(m.ModelBytes)
	}
	return measured, measured > 0 && math.Abs(c.Value-measured)/measured <= tolerance
}

// roundTokens writes a token count the way the pages do: "~400",
// "~1 500", "~15 k".
func roundTokens(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("~%d tokens", int(math.Round(float64(n)/50)*50))
	case n < 10000:
		return fmt.Sprintf("~%.1f k tokens", math.Round(float64(n)/100)/10)
	default:
		return fmt.Sprintf("~%d k tokens", int(math.Round(float64(n)/1000)))
	}
}

// roundBytes writes a size the way the pages do: "1.8 KB", "66 KB".
func roundBytes(n int) string {
	kb := float64(n) / 1000
	if kb < 10 {
		return fmt.Sprintf("%.1f KB", kb)
	}
	return fmt.Sprintf("%d KB", int(math.Round(kb)))
}

// run measures every surface, prints the figures and, with check, checks
// the documents under root; it returns how many claims drifted.
func run(ctx context.Context, root string, check bool, tolerance float64, out io.Writer) (int, error) {
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		return 0, fmt.Errorf("build catalog: %w", err)
	}
	measured := map[string]measurement{}
	_, _ = fmt.Fprintln(out, "| Surface | Tools | tools/list bytes | Model bytes | Tokens (estimate) | As the pages write it |")
	_, _ = fmt.Fprintln(out, "| --- | --- | --- | --- | --- | --- |")
	for _, s := range surfaces {
		m, mErr := measure(ctx, cat, s)
		if mErr != nil {
			return 0, mErr
		}
		measured[s] = m
		_, _ = fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %s (%s) |\n", s, m.Tools, m.WireBytes, m.ModelBytes, m.Tokens, roundBytes(m.ModelBytes), roundTokens(m.Tokens))
	}
	if !check {
		return 0, nil
	}
	paths, err := documents(root)
	if err != nil {
		return 0, err
	}
	drift, total := 0, 0
	for _, p := range paths {
		data, readErr := os.ReadFile(p) //nolint:gosec // repository files
		if readErr != nil {
			return 0, fmt.Errorf("read %s: %w", p, readErr)
		}
		rel, _ := filepath.Rel(root, p)
		for _, c := range claimsIn(filepath.ToSlash(rel), string(data)) {
			total++
			want, ok := verdict(c, measured[c.Surface], tolerance)
			if ok {
				continue
			}
			drift++
			_, _ = fmt.Fprintf(out, "%s:%d: %s quotes %q, measured %.0f %s (more than %.0f%% apart)\n",
				c.Source, c.Line, c.Surface, c.Text, want, c.Unit, tolerance*100)
		}
	}
	_, _ = fmt.Fprintf(out, "%d figure(s) checked, %d out of tolerance\n", total, drift)
	return drift, nil
}

func cli(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("audit_tokens", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "repository root")
	check := flags.Bool("check", true, "check the figures quoted in README.md, docs/ and the site")
	tolerance := flags.Float64("tolerance", defaultTolerance, "largest relative difference allowed between a quoted figure and the measurement")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	drift, err := run(context.Background(), *root, *check, *tolerance, stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit_tokens:", err)
		return 1
	}
	if drift > 0 {
		_, _ = fmt.Fprintln(stderr, "audit_tokens: quoted figures are stale; update them to the measured ones above")
		return 1
	}
	return 0
}

// exit is os.Exit behind a variable so a test can reach main.
var exit = os.Exit

func main() { exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }
