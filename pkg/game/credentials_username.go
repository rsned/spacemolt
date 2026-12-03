package game

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// UpdateCredentialsUsername sets username in agentDir/credentials.json.
// Gifts, handoffs and assist refuels address agents by this username, so it
// must follow a pilot rename. The file is decoded into a generic map so fields
// this tool does not know survive, it is replaced through a temp file and a
// rename so a running worker never reads a torn file, and its mode is kept
// because it holds a password. changed is false when the name already matches.
func UpdateCredentialsUsername(agentDir, username string) (changed bool, err error) {
	path := filepath.Join(agentDir, "credentials.json")
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var creds map[string]any
	if err = json.Unmarshal(raw, &creds); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	if cur, _ := creds["username"].(string); cur == username {
		return false, nil
	}
	creds["username"] = username
	out, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return false, err
	}
	out = append(out, '\n')

	tmp, err := os.CreateTemp(agentDir, ".credentials-*.tmp")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err = tmp.Write(out); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err = tmp.Close(); err != nil {
		return false, err
	}
	if err = os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		return false, err
	}
	if err = os.Rename(tmpName, path); err != nil {
		return false, err
	}
	return true, nil
}
