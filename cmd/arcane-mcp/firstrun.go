// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// firstRunHint is the one stderr line for a person who started the server
// by hand (stdin is a terminal): an MCP client connects pipes, never a
// terminal, so it never sees it. stderr, because on stdio stdout carries
// JSON-RPC only.
const firstRunHint = "arcane-mcp is an MCP server: an MCP client (Claude Desktop, Claude Code, VS Code, Cursor...) starts it and speaks JSON-RPC over its stdin and stdout, so there is nothing to type here. Configure it in your client with ARCANE_URL and ARCANE_API_KEY, as " +
	wiring.WebsiteURL + "getting-started/ shows, and arcane-mcp --help lists every setting."

// stdinIsTerminal reports whether the process's stdin is a terminal; a
// variable so a test can stand in for one.
var stdinIsTerminal = func() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// wantsFirstRunHint reports whether to print firstRunHint: the server would
// read the process's stdin (no transport given, and stdio mode, or a
// configuration that failed before the mode was known) and stdin is a
// terminal.
func wantsFirstRunHint(cfg *config.Config, loadErr error, stdio mcp.Transport) bool {
	if stdio != nil {
		return false
	}
	if loadErr == nil && cfg != nil && cfg.HTTPAddr != "" {
		return false
	}
	return stdinIsTerminal()
}
