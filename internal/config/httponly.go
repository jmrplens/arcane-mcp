// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"flag"
	"slices"
	"strings"
)

// httpOnlyPrefix starts the name of every variable only an HTTP server
// reads. ARCANE_MCP_HTTP_ADDR shares it but is the switch itself: set, the
// server serves HTTP.
const httpOnlyPrefix = "ARCANE_MCP_HTTP_"

// IsHTTPOnly reports whether the variable name is a setting only an HTTP
// server reads, which a stdio server ignores: every ARCANE_MCP_HTTP_*
// variable except ARCANE_MCP_HTTP_ADDR.
func IsHTTPOnly(name string) bool {
	return strings.HasPrefix(name, httpOnlyPrefix) && name != "ARCANE_MCP_HTTP_ADDR"
}

// HTTPOnlyVariables lists the HTTP-only variables among Variables, in
// --help's order. It is derived, so a new ARCANE_MCP_HTTP_* setting is
// covered without being listed again.
func HTTPOnlyVariables() []string {
	var out []string
	for _, v := range Variables {
		if IsHTTPOnly(v.Name) {
			out = append(out, v.Name)
		}
	}
	return out
}

// flagVariable is the variable a flag stands for: the name its usage ends
// with in parentheses, "(ARCANE_MCP_HTTP_TOKEN)", as every flag's does.
func flagVariable(f *flag.Flag) string {
	u := strings.TrimSpace(f.Usage)
	open := strings.LastIndexByte(u, '(')
	if open < 0 || !strings.HasSuffix(u, ")") {
		return ""
	}
	return u[open+1 : len(u)-1]
}

// httpOnlyIgnored names the HTTP-only settings a stdio server was given,
// from the environment (a .env file included) or a flag of fs, by variable
// name and without values; nil when there are none.
func httpOnlyIgnored(fs *flag.FlagSet) []string {
	var names []string
	for _, name := range HTTPOnlyVariables() {
		if env(name, "") != "" {
			names = append(names, name)
		}
	}
	fs.Visit(func(f *flag.Flag) {
		if name := flagVariable(f); IsHTTPOnly(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	})
	slices.Sort(names)
	return names
}

// httpOnlyWarning is the startup warning of a stdio server given HTTP-only
// settings, or "" for none. It names them, never their values.
func httpOnlyWarning(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "stdio mode ignores HTTP-only settings, which apply only with ARCANE_MCP_HTTP_ADDR (--http): " + strings.Join(names, ", ")
}

// settingError is a value of the variable name that cannot be read.
type settingError struct {
	name string
	err  error
}

func (e *settingError) Error() string { return e.err.Error() }
func (e *settingError) Unwrap() error { return e.err }

// badSetting marks err as the error of the variable name, so that
// generalErrors can tell an HTTP-only setting's error from the others.
func badSetting(name string, err error) error { return &settingError{name: name, err: err} }

// envErrors are the values fromEnvironment could not read: all of them in
// reading order, and those of the settings both modes read. A value that
// cannot be read is a default in the configuration, so Load reads the flags
// first and then refuses what counts for the mode they leave.
type envErrors struct{ all, general error }

// of is what refuses a server that serves HTTP (every error) or stdio (the
// general ones; HTTP-only settings are ignored there).
func (e envErrors) of(overHTTP bool) error {
	if overHTTP {
		return e.all
	}
	return e.general
}

// generalErrors are the errors in err, as errors.Join builds it from the
// readers' errors, that are not about an HTTP-only setting.
func generalErrors(err error) []error {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range joined.Unwrap() {
			out = append(out, generalErrors(e)...)
		}
		return out
	}
	if se, ok := errors.AsType[*settingError](err); ok && IsHTTPOnly(se.name) {
		return nil
	}
	return []error{err}
}
