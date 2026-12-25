// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package inventory

import (
	"fmt"
	"regexp"
	"strings"
)

// Parameter locations of an extra route: where Arcane reads a value.
const (
	// ParamPath is a path template variable ({id}, {containerId}).
	ParamPath = "path"
	// ParamQuery is a query parameter.
	ParamQuery = "query"
	// ParamForm is a field of an application/x-www-form-urlencoded body.
	ParamForm = "form"
	// ParamBody is the whole request body, read as one value.
	ParamBody = "body"
	// ParamMessage is a field of a message the client sends on the
	// WebSocket after the upgrade (a command, a subscription, stdin).
	ParamMessage = "message"
)

var paramLocations = map[string]bool{
	ParamPath: true, ParamQuery: true, ParamForm: true, ParamBody: true, ParamMessage: true,
}

// RouteParam is one value Arcane reads on an extra route, and what the
// action does with it: exactly one of Input (the property of the action's
// input schema that carries it), Fixed (the value the handler always sends,
// or its form in angle brackets when it is made per call) and Omitted (why
// the action never sends it).
type RouteParam struct {
	Name    string `yaml:"name"`
	In      string `yaml:"in"`
	Input   string `yaml:"input"`
	Fixed   string `yaml:"fixed"`
	Omitted string `yaml:"omitted"`
}

// pathVariable matches a path template variable.
var pathVariable = regexp.MustCompile(`\{([^{}]+)\}`)

// checkParams checks the parameter declaration of one extra route: an
// implemented route declares every value Arcane reads on it (an empty list
// when it reads none), an allowlisted route declares none, each parameter
// says one thing about one location, and the path parameters are exactly
// the route's template variables.
func checkParams(r ExtraRoute, implemented bool) []error {
	where := fmt.Sprintf("extra route %q", r.ID)
	if !implemented {
		if r.Params != nil {
			return []error{fmt.Errorf("%s is not implemented, so it declares no params", where)}
		}
		return nil
	}
	if r.Params == nil {
		return []error{fmt.Errorf("%s declares no params: list every parameter Arcane reads on it (params: [] when it reads none)", where)}
	}
	var errs []error
	seen := map[string]bool{}
	pathParams := map[string]bool{}
	for _, p := range *r.Params {
		key := p.In + " " + p.Name
		switch {
		case strings.TrimSpace(p.Name) == "":
			errs = append(errs, fmt.Errorf("%s: a param has no name", where))
			continue
		case !paramLocations[p.In]:
			errs = append(errs, fmt.Errorf("%s: param %q is in %q, not path, query, form, body or message", where, p.Name, p.In))
			continue
		case seen[key]:
			errs = append(errs, fmt.Errorf("%s: param %q in %s is declared twice", where, p.Name, p.In))
		}
		seen[key] = true
		if p.In == ParamPath {
			pathParams[p.Name] = true
		}
		if n := p.uses(); n != 1 {
			errs = append(errs, fmt.Errorf("%s: param %q in %s needs exactly one of input, fixed and omitted (a reason), has %d", where, p.Name, p.In, n))
		}
	}
	return append(errs, checkPathParams(where, r.Path, pathParams)...)
}

// uses counts what the parameter says of its use: how many of Input, Fixed
// and Omitted it has.
func (p RouteParam) uses() int {
	n := 0
	for _, v := range []string{p.Input, p.Fixed, p.Omitted} {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

// checkPathParams checks that the declared path parameters are exactly the
// template variables of path.
func checkPathParams(where, path string, declared map[string]bool) []error {
	var errs []error
	template := map[string]bool{}
	for _, m := range pathVariable.FindAllStringSubmatch(path, -1) {
		template[m[1]] = true
		if !declared[m[1]] {
			errs = append(errs, fmt.Errorf("%s: path variable {%s} is not declared as a path param", where, m[1]))
		}
	}
	for name := range declared {
		if !template[name] {
			errs = append(errs, fmt.Errorf("%s: path param %q is no variable of %s", where, name, path))
		}
	}
	return errs
}
