// Package tools shares the same MCP mapping and transports with the local CLI.
package tools

import _ "embed"

//go:embed mcp_bridge.py
var Bridge string
