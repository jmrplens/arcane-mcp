#!/bin/sh
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Linux entry point of the Claude Desktop extension (arcane-mcp-linux.mcpb and
# the universal arcane-mcp.mcpb). A manifest chooses its command by operating
# system only, never by CPU architecture, so the bundle carries both Linux
# release binaries beside this script, and the manifest's Linux command is
#
#   /bin/sh ${__dirname}/server/linux/launch.sh
#
# (through /bin/sh, so this file needs no execute bit). Rules that follow from
# how Claude Desktop runs a server:
#   - nothing goes to stdout, which carries JSON-RPC; diagnostics go to stderr
#     (Desktop's MCP log);
#   - paths come from $0, never from the working directory, and are quoted
#     (the extension directory has a space in it);
#   - the binary replaces this shell (exec), so the signals Desktop sends to
#     the process it started reach the server.

machine=$(uname -m)
case "$machine" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *)
    printf 'arcane-mcp: no Linux binary for machine type "%s"; the extension carries amd64 (x86_64) and arm64 (aarch64)\n' "$machine" >&2
    exit 1
    ;;
esac

case "$0" in
  */*) dir=${0%/*} ;;
  *) dir=. ;;
esac
bin="$dir/arcane-mcp-linux-$arch"

if [ ! -f "$bin" ]; then
  printf 'arcane-mcp: %s is missing from the extension; reinstall it\n' "$bin" >&2
  exit 127
fi

# Desktop restores the execute bit the archive records; a host that did not
# gets it back here.
if [ ! -x "$bin" ] && ! chmod u+x "$bin"; then
  printf 'arcane-mcp: %s is not executable and chmod failed\n' "$bin" >&2
  exit 126
fi
if [ ! -x "$bin" ]; then
  printf 'arcane-mcp: %s is still not executable; is the filesystem mounted noexec?\n' "$bin" >&2
  exit 126
fi

exec "$bin" "$@"
