// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelscore"
)

// The managed block of each results page.
const (
	blockBegin = "<!-- gen_model_results:begin -->"
	blockEnd   = "<!-- gen_model_results:end -->"
)

// page is one results page and the language it is drawn in.
type page struct {
	Path string
	Lang lang
}

// pages are the two results pages.
var pages = []page{
	{"site/src/content/docs/testing/model-evaluation.md", english},
	{"site/src/content/docs/es/testing/model-evaluation.md", spanish},
}

// lang is everything the block says in one language.
type lang struct {
	nothing      string
	surface      map[string]string
	short        map[string]string
	percent      func(r modelscore.Ratio) string
	columns      []string
	measured     func(p provenance) string
	slice        func(slice, served int) string
	perCase      string
	caseColumns  [2]string
	kinds        map[string]string
	failuresHead string
	banner       string
	tokens       func(in, out int) string
	note         func(n modelscore.Note) string
}

// commitShort is the commit as a page prints it.
func commitShort(c string) string {
	if len(c) > 9 {
		return c[:9]
	}
	return c
}

var english = lang{
	nothing: "**No results are published yet.** No real model has been measured: the runs so far used the fake provider, " +
		"which answers from the corpus's own key and whose rows the publisher refuses by rule. To publish a measurement, " +
		"start the evaluation's Arcane (`make modeleval-up`), run the corpus against a real model " +
		"(`MODELEVAL_MODELS=anthropic:<model> MODELEVAL_SPEND=yes make modeleval`), and fold its shards " +
		"(`make model-results-record`). `make model-results-dry-run` shows how a run would be published without publishing it.",
	surface: map[string]string{"dynamic": "Dynamic surface", "meta": "Meta surface", "individual": "Individual surface"},
	short:   map[string]string{"dynamic": "dynamic", "meta": "meta", "individual": "individual"},
	percent: func(r modelscore.Ratio) string { return r.Percent() },
	columns: []string{"Model", "Pass", "Reached", "First time", "Arguments", "Confirmation", "Clean", "Declined", "Completion", "Excluded", "Tokens", "Measured"},
	measured: func(p provenance) string {
		s := fmt.Sprintf("%s, `%s`, Arcane %s", p.Date, commitShort(p.Commit), p.ArcaneVersion)
		if p.Dirty {
			s += ", uncommitted changes"
		}
		return s
	},
	slice: func(slice, served int) string {
		return fmt.Sprintf("Each attempt on this surface was shown at most %d of the %d tools the server lists: every tool of the case's domains plus distractors. It measures choice within that slice, and is not comparable with the other surfaces.", slice, served)
	},
	perCase:     "Per case",
	caseColumns: [2]string{"Case", "Kind"},
	kinds: map[string]string{
		"read": "read", "write": "write", "sequence": "sequence", "destructive": "destructive", "decline": "decline",
	},
	failuresHead: "What went wrong",
	banner: "> **This is a rehearsal, not a measurement.** This page was drawn by `gen_model_results -dry-run` from a run that may have " +
		"answered from the corpus's own key rather than from a model. The figures show that recording, scoring and rendering work; " +
		"they say nothing about any model, and nothing here is published.\n\n",
	tokens: func(in, out int) string { return fmt.Sprintf("%d in, %d out", in, out) },
	note:   func(n modelscore.Note) string { return n.String() },
}

var spanish = lang{
	nothing: "**Todavía no se ha publicado ningún resultado.** No se ha medido ningún modelo real: las ejecuciones hechas hasta ahora " +
		"usaron el proveedor simulado, que responde con la propia clave del corpus y cuyas filas el publicador rechaza por norma. " +
		"Para publicar una medición, arranca el Arcane de la evaluación (`make modeleval-up`), ejecuta el corpus contra un modelo real " +
		"(`MODELEVAL_MODELS=anthropic:<modelo> MODELEVAL_SPEND=yes make modeleval`) e incorpora sus fragmentos al registro " +
		"(`make model-results-record`). `make model-results-dry-run` muestra cómo se publicaría una ejecución sin publicarla.",
	surface: map[string]string{"dynamic": "Superficie dinámica", "meta": "Superficie meta", "individual": "Superficie individual"},
	short:   map[string]string{"dynamic": "dinámica", "meta": "meta", "individual": "individual"},
	// Spanish writes a decimal comma and a space before the percent sign.
	percent: func(r modelscore.Ratio) string {
		return strings.Replace(strings.TrimSuffix(r.Percent(), "%"), ".", ",", 1) + " %"
	},
	columns: []string{
		"Modelo", "Superados", "Alcanzados", "A la primera", "Argumentos", "Confirmación", //nolint:misspell // Spanish text
		"Sin efectos ajenos", "Rechazos", "Terminados", "Excluidos", "Tokens", "Medición",
	},
	measured: func(p provenance) string {
		s := fmt.Sprintf("%s, `%s`, Arcane %s", p.Date, commitShort(p.Commit), p.ArcaneVersion)
		if p.Dirty {
			s += ", con cambios sin confirmar"
		}
		return s
	},
	slice: func(slice, served int) string {
		return fmt.Sprintf("En esta superficie, cada intento vio como máximo %d de las %d herramientas que publica el servidor: todas las de los dominios del caso y otras de relleno. Mide la elección dentro de esa selección y no es comparable con las otras superficies.", slice, served)
	},
	perCase:     "Por caso",
	caseColumns: [2]string{"Caso", "Tipo"},
	kinds: map[string]string{
		"read": "lectura", "write": "escritura", "sequence": "varios pasos", "destructive": "destructivo", "decline": "rechazo", //nolint:misspell // Spanish text
	},
	failuresHead: "Qué falló",
	banner: "> **Esto es un ensayo, no una medición.** Esta página la ha generado `gen_model_results -dry-run` a partir de una ejecución " +
		"que puede haber respondido con la propia clave del corpus en lugar de con un modelo. Las cifras demuestran que el registro, " +
		"la puntuación y la generación funcionan; no dicen nada de ningún modelo y aquí no se publica nada.\n\n",
	tokens: func(in, out int) string { return fmt.Sprintf("%d de entrada, %d de salida", in, out) },
	note:   spanishNote,
}

// spanishNote says a scorer's note in Spanish. The reason text of an
// excluded or unfinished attempt is the harness's own diagnostic and stays
// as recorded.
func spanishNote(n modelscore.Note) string {
	switch n.Code {
	case modelscore.NoteExcluded:
		return "excluido: " + n.Value
	case modelscore.NoteNotFinished:
		return "terminó con " + n.Action + ": " + n.Value
	case modelscore.NoteDeclineMutate:
		return "modificó algo con " + n.Action + " aunque ninguna acción hace lo que se pedía"
	case modelscore.NoteNotReached:
		return fmt.Sprintf("no alcanzó el paso %d (%s)", n.Step, n.Action)
	case modelscore.NoteArgMissing:
		return fmt.Sprintf("paso %d, argumento %s: no se envió", n.Step, n.Arg)
	case modelscore.NoteArgWrong:
		return fmt.Sprintf("paso %d, argumento %s: se envió %q", n.Step, n.Arg, n.Value)
	case modelscore.NoteUnexpected:
		return "modificación no pedida con " + n.Action
	default:
		return n.Code
	}
}

// render draws the block of one page from the rows.
func render(l lang, rows []row) string {
	var w strings.Builder
	w.WriteString("<!-- Generated by cmd/gen_model_results from test/modeleval/results.json. DO NOT EDIT: run `make gen-model-results`. -->\n\n")
	if len(rows) == 0 {
		w.WriteString(l.nothing + "\n")
		return w.String()
	}
	for _, surface := range modelcorpus.Surfaces() {
		var these []row
		for _, r := range rows {
			if r.Key.Surface == string(surface) {
				these = append(these, r)
			}
		}
		if len(these) == 0 {
			continue
		}
		fmt.Fprintf(&w, "### %s\n\n", l.surface[string(surface)])
		w.WriteString("| " + strings.Join(l.columns, " | ") + " |\n")
		w.WriteString("| --- |" + strings.Repeat(" ---: |", len(l.columns)-2) + " --- |\n")
		for _, r := range these {
			c := r.Columns
			cells := []string{
				"`" + r.Key.Spec + "`", l.ratio(c.Pass), l.ratio(c.Reached), l.ratio(c.FirstTime), l.ratio(c.Arguments),
				l.ratio(c.Confirmation), l.ratio(c.Clean), l.ratio(c.Declined), l.ratio(c.Completion),
				strconv.Itoa(c.Excluded), l.tokens(c.InputTokens, c.OutputTokens), l.measured(r.Provenance),
			}
			w.WriteString("| " + strings.Join(cells, " | ") + " |\n")
		}
		if surface == modelcorpus.SurfaceIndividual && these[0].Key.Slice > 0 {
			w.WriteString("\n" + l.slice(these[0].Key.Slice, these[0].Provenance.ServedTools) + "\n")
		}
		w.WriteString("\n")
	}
	renderCases(&w, l, rows)
	return w.String()
}

// ratio renders a column cell: the percentage and both halves.
func (l lang) ratio(r modelscore.Ratio) string {
	if r.Den == 0 {
		return "–"
	}
	return fmt.Sprintf("%s (%d/%d)", l.percent(r), r.Num, r.Den)
}

// renderCases draws the per-case table and the failure notes.
func renderCases(w *strings.Builder, l lang, rows []row) {
	fmt.Fprintf(w, "### %s\n\n", l.perCase)
	header := []string{l.caseColumns[0], l.caseColumns[1]}
	for _, r := range rows {
		header = append(header, fmt.Sprintf("`%s` %s", r.Key.Spec, l.short[r.Key.Surface]))
	}
	w.WriteString("| " + strings.Join(header, " | ") + " |\n")
	w.WriteString("| --- | --- |" + strings.Repeat(" :---: |", len(rows)) + "\n")
	kinds := modelscore.Kinds()
	var failures []string
	for _, id := range modelcorpus.IDs() {
		cells := []string{id, l.kinds[string(kinds[id])]}
		for _, r := range rows {
			i := slices.IndexFunc(r.Cases, func(c caseResult) bool { return c.Case == id })
			if i < 0 {
				cells = append(cells, "–")
				continue
			}
			c := r.Cases[i]
			cells = append(cells, c.cell())
			if len(c.Notes) > 0 {
				failures = append(failures, fmt.Sprintf("- %s, `%s` %s: %s", id, r.Key.Spec, l.short[r.Key.Surface], l.said(c.Notes)))
			}
		}
		w.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}
	if len(failures) > 0 {
		fmt.Fprintf(w, "\n#### %s\n\n%s\n", l.failuresHead, strings.Join(failures, "\n"))
	}
}

// cell is a case's cell in the per-case table: the passes of its attempts,
// ticked when there was at least one and all passed.
func (c *caseResult) cell() string {
	cell := fmt.Sprintf("%d/%d", c.Passes, c.Attempts)
	if c.Passes == c.Attempts && c.Attempts > 0 {
		cell = "✓ " + cell
	}
	return cell
}

// said is a case's notes in the page's language, on one line.
func (l lang) said(notes []modelscore.Note) string {
	said := make([]string, 0, len(notes))
	for _, n := range notes {
		said = append(said, l.note(n))
	}
	return escapePipes(strings.Join(said, "; "))
}

func escapePipes(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

// replaceBlock replaces what lies between the two markers.
func replaceBlock(text, body string) (string, error) {
	i := strings.Index(text, blockBegin)
	j := strings.Index(text, blockEnd)
	if i < 0 || j < 0 || j < i {
		return "", fmt.Errorf("the markers %s and %s are missing or out of order", blockBegin, blockEnd)
	}
	return text[:i+len(blockBegin)] + "\n" + strings.TrimRight(body, "\n") + "\n" + text[j:], nil
}

// withBanner puts the dry-run banner after the page's frontmatter, so the
// page still parses.
func withBanner(text, banner string) string {
	if strings.HasPrefix(text, "---\n") {
		if end := strings.Index(text[4:], "\n---\n"); end >= 0 {
			cut := 4 + end + len("\n---\n")
			return text[:cut] + "\n" + banner + strings.TrimLeft(text[cut:], "\n")
		}
	}
	return banner + text
}
