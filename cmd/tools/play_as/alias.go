package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// defaultAliasPath is the operator's alias file: a flat YAML map of
// "handle: agent-id". Handles are for typing; agent ids stay the keys for
// everything on disk.
const defaultAliasPath = "data/agent-aliases.yaml"

// globalAgentAlias is the handle this session was started with, "" when the
// agent id itself was typed. Shown beside the id so the operator always sees
// which real agent a handle resolved to.
var globalAgentAlias string

// loadAliases reads the alias file. A missing file is no aliases. Handles are
// lower-cased; a handle that repeats (yaml.v3 rejects duplicate keys, and two
// spellings differing only in case are rejected here) is an error.
func loadAliases(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("aliases: %w", err)
	}
	var raw map[string]string
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("aliases: %s: %w", path, err)
	}
	out := make(map[string]string, len(raw))
	for handle, id := range raw {
		h := strings.ToLower(strings.TrimSpace(handle))
		id = strings.TrimSpace(id)
		if h == "" || id == "" {
			return nil, fmt.Errorf("aliases: %s: empty handle or agent id (%q: %q)", path, handle, id)
		}
		if _, dup := out[h]; dup {
			return nil, fmt.Errorf("aliases: %s: handle %q is defined twice", path, h)
		}
		out[h] = id
	}
	return out, nil
}

// resolveAgentArg turns what the operator typed into an agent id. A real
// agent id always wins and is returned unchanged with alias "". Otherwise the
// handle is looked up; its target must be a real agent. A handle that shadows
// a real agent id is refused outright, whichever name was typed: silently
// playing a different agent than the one named is the failure to avoid.
func resolveAgentArg(arg string, aliases map[string]string, isAgent func(string) bool) (agentID, alias string, err error) {
	var shadows []string
	for h, id := range aliases {
		if h != id && isAgent(h) {
			shadows = append(shadows, fmt.Sprintf("%s (-> %s)", h, id))
		}
	}
	if len(shadows) > 0 {
		sort.Strings(shadows)
		return "", "", fmt.Errorf("aliases: handle is also an agent id: %s", strings.Join(shadows, ", "))
	}
	if isAgent(arg) {
		return arg, "", nil
	}
	id, ok := aliases[strings.ToLower(arg)]
	if !ok {
		// Not an alias: hand the argument on untouched so an agent that
		// exists only in the credential store still resolves as before.
		return arg, "", nil
	}
	if !isAgent(id) {
		return "", "", fmt.Errorf("aliases: %q points at %q, which is not an agent", arg, id)
	}
	return id, strings.ToLower(arg), nil
}

// agentDirExists reports whether data/agents/<id> exists.
func agentDirExists(id string) bool {
	if id == "" || strings.ContainsAny(id, `/\`) {
		return false
	}
	st, err := os.Stat(filepath.Join("data", "agents", id))
	return err == nil && st.IsDir()
}

// agentLabel is the name to show the operator: "handle (agent-id)" when the
// session was started by handle, the agent id otherwise.
func agentLabel(agentID string) string {
	if globalAgentAlias == "" {
		return agentID
	}
	return globalAgentAlias + " (" + agentID + ")"
}
