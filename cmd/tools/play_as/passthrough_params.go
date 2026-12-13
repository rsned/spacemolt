package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// passthroughPositional names the positional parameters of commands that
// reach the generic passthrough but reject the arg1/arg2 fallback. The server
// validates parameter names strictly: `faction_scan_poi the_weld` sent arg1
// and got "Unknown parameter(s): arg1. Valid parameters: poi_id." (2026-11-12).
// Add a command here when the server names its parameters; names come from
// server_docs/api.md signatures.
var passthroughPositional = map[string][]string{
	"faction_scan_poi": {"poi_id"},
	// treaty is action-dispatched: `treaty declare ...`, `treaty view <id>`.
	"treaty": {"action", "treaty_id"},
}

// passthroughParamName is the payload key for the n-th (1-based) bare
// positional argument of cmd: the documented name when known, else "argN".
func passthroughParamName(cmd string, n int) string {
	if names := passthroughPositional[cmd]; n >= 1 && n <= len(names) {
		return names[n-1]
	}
	return fmt.Sprintf("arg%d", n)
}

// passthroughValue is the payload value for a --flag of a passthrough command.
// A value that is a complete JSON array or object is sent decoded, so array
// parameters such as treaty clauses reach the server as arrays (v0.781.0:
// "Parameter 'clauses' must be an array, but received a string"). Anything
// else, including malformed JSON, stays the raw string.
func passthroughValue(v string) any {
	if strings.HasPrefix(v, "[") || strings.HasPrefix(v, "{") {
		var decoded any
		if err := json.Unmarshal([]byte(v), &decoded); err == nil {
			return decoded
		}
	}
	return v
}
