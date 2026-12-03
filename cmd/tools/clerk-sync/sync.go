package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/rsned/spacemolt/pkg/game/clerk"
)

// Result reports what Sync did, keyed by agent directory name except Orphans,
// which holds player usernames.
type Result struct {
	Written   []string // credentials.json gained or changed player_id
	Unchanged []string // player_id already correct
	Unmatched []string // agent dirs whose username matches no player
	Orphans   []string // owned usernames with no agent dir
	Ambiguous []string // agent dirs whose username matches several players
	// NotOwned lists agent dirs that carry a player_id the account does not
	// own. Their login tries Clerk, gets a 403 and falls back to the password.
	NotOwned []string
	// Renamed lists owned agents whose server username differs from the one
	// in credentials.json, as `dir: "old" -> "new"`.
	Renamed []string
	// Skipped lists agent dirs whose credentials.json is empty or not JSON.
	Skipped []string
}

// Sync records each owned player's Clerk id in the matching agent's
// credentials.json.
//
// Files are decoded into a generic map rather than game.Credentials so fields
// this tool does not know about survive the rewrite; credentials.json is also
// edited by hand and by other tools. The rewrite goes through a temp file in
// the same directory and a rename, so a crash mid-write cannot leave a
// truncated credentials file behind for a running worker to load, and the
// original file mode is kept because these files hold passwords.
//
// A username shared by two players is refused rather than guessed at: binding
// an agent to the wrong player would log it in as someone else. With dryRun
// the result is computed exactly as for a real run but nothing is written.
func Sync(agentsRoot string, players []clerk.Player, dryRun bool) (Result, error) {
	byName := make(map[string][]clerk.Player)
	byID := make(map[string]clerk.Player)
	for _, p := range players {
		byName[p.Username] = append(byName[p.Username], p)
		byID[p.ID] = p
	}

	entries, err := os.ReadDir(agentsRoot)
	if err != nil {
		return Result{}, fmt.Errorf("read agents dir: %w", err)
	}

	var res Result
	seen := make(map[string]bool)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(agentsRoot, e.Name(), "credentials.json")
		raw, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return res, fmt.Errorf("read %s: %w", path, err)
		}
		var creds map[string]any
		if json.Unmarshal(raw, &creds) != nil || creds == nil {
			res.Skipped = append(res.Skipped, e.Name())
			continue
		}
		username, _ := creds["username"].(string)
		curID, _ := creds["player_id"].(string)
		// A stored player_id the account owns is authoritative: the server
		// can rename a player (v0.741 name sweep), the id never changes.
		if p, ok := byID[curID]; ok {
			seen[p.Username] = true
			if p.Username != username {
				res.Renamed = append(res.Renamed, fmt.Sprintf("%s: %q -> %q", e.Name(), username, p.Username))
			}
			res.Unchanged = append(res.Unchanged, e.Name())
			continue
		}
		matches := byName[username]
		switch {
		case username == "" || len(matches) == 0:
			if curID != "" {
				res.NotOwned = append(res.NotOwned, e.Name())
				continue
			}
			res.Unmatched = append(res.Unmatched, e.Name())
			continue
		case len(matches) > 1:
			seen[username] = true
			res.Ambiguous = append(res.Ambiguous, e.Name())
			continue
		}
		seen[username] = true

		creds["player_id"] = matches[0].ID
		if !dryRun {
			if err := writeJSONAtomic(path, creds); err != nil {
				return res, err
			}
		}
		res.Written = append(res.Written, e.Name())
	}

	for name, ps := range byName {
		if seen[name] {
			continue
		}
		label := name
		if slices.ContainsFunc(ps, func(p clerk.Player) bool { return p.Hidden }) {
			label += " (hidden)"
		}
		res.Orphans = append(res.Orphans, label)
	}
	slices.Sort(res.Orphans)
	return res, nil
}

// writeJSONAtomic replaces path with the indented JSON of v, keeping the
// existing file mode.
func writeJSONAtomic(path string, v map[string]any) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	out = append(out, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(path), ".credentials-*.tmp")
	if err != nil {
		return fmt.Errorf("temp file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		cleanup()
		return fmt.Errorf("chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("rename over %s: %w", path, err)
	}
	return nil
}
