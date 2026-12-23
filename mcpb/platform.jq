# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Derives the manifest of the bundle for one operating system from the
# universal manifest beside this file:
#
#   jq --arg platform linux -f mcpb/platform.jq mcpb/manifest.json
#
# $platform is what Claude Desktop reports as process.platform: darwin, win32
# or linux. scripts/build-mcpb.sh packs the result into
# arcane-mcp-<os>.mcpb (the three bundles server.json declares), and
# test/release (make check-mcpb) validates every result against the manifest
# schema.
#
# The universal manifest starts the macOS binary as its base command and
# overrides it for win32 and linux. A bundle for one system carries only that
# system's server, so its manifest:
#   - lists only that platform in compatibility.platforms, so Claude Desktop
#     refuses it on another system with a clear message instead of starting a
#     binary that is not there;
#   - promotes that platform's override to the base command and drops every
#     override;
#   - names as server.entry_point the first path inside the bundle that the
#     command line names (the binary, or the Linux launcher /bin/sh runs).
# The name stays the same: the bundles are one extension.

if ($platform | IN("darwin", "win32", "linux") | not) then
  error("platform must be darwin, win32 or linux, got \($platform)")
else . end
| .server.mcp_config as $config
| (($config.platform_overrides // {})[$platform] // {}) as $override
| ($config
   | del(.platform_overrides)
   | if $override | has("command") then .command = $override.command else . end
   | if $override | has("args") then .args = $override.args else . end) as $promoted
| ([$promoted.command, ($promoted.args // [])[]]
   | map(select(type == "string" and startswith("${__dirname}/")) | ltrimstr("${__dirname}/"))
   | first) as $entry
| if $entry == null then
    error("the \($platform) command line names no path inside the bundle")
  else . end
| .server.mcp_config = $promoted
| .server.entry_point = $entry
| .compatibility.platforms = [$platform]
