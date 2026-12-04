package declog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Purge empties outside_text in every decision record of the dated files
// whose date is before the UTC date of olderThan, and returns how many
// records it changed. Every other field, every non-decision record and any
// line that cannot be parsed is kept as is. Each file is rewritten through a
// temp file in the same directory and renamed, so an interruption leaves
// either the old or the new file.
func Purge(agentDir string, olderThan time.Time) (int, error) {
	dir := filepath.Join(agentDir, DecisionsDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := olderThan.UTC().Format(dateLayout)
	total := 0
	for _, e := range entries {
		name := e.Name()
		date, ok := strings.CutSuffix(name, ".jsonl")
		if !ok || e.IsDir() {
			continue
		}
		if _, perr := time.Parse(dateLayout, date); perr != nil || date >= cutoff {
			continue
		}
		n, err := purgeFile(filepath.Join(dir, name))
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func purgeFile(path string) (n int, err error) {
	in, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	fi, err := in.Stat()
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".purge-*.tmp")
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil || n == 0 {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	w := bufio.NewWriter(tmp)
	r := bufio.NewReader(in)
	for {
		line, rerr := r.ReadBytes('\n')
		if len(line) > 0 {
			out, changed := purgeLine(line)
			if changed {
				n++
			}
			if _, err = w.Write(out); err != nil {
				return 0, err
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return 0, rerr
		}
	}
	if n == 0 {
		return 0, nil
	}
	if err = w.Flush(); err != nil {
		return 0, err
	}
	if err = tmp.Chmod(fi.Mode().Perm()); err != nil {
		return 0, err
	}
	if err = tmp.Sync(); err != nil {
		return 0, err
	}
	if err = tmp.Close(); err != nil {
		return 0, err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return 0, err
	}
	return n, nil
}

// purgeLine returns the line with outside_text emptied, and whether it
// changed. Anything that is not a decision with non-empty outside_text comes
// back byte for byte.
func purgeLine(line []byte) ([]byte, bool) {
	body := bytes.TrimRight(line, "\r\n")
	var rec map[string]json.RawMessage
	if json.Unmarshal(body, &rec) != nil {
		return line, false
	}
	var typ string
	if json.Unmarshal(rec["type"], &typ) != nil || typ != "decision" {
		return line, false
	}
	var trig map[string]json.RawMessage
	if json.Unmarshal(rec["trigger"], &trig) != nil {
		return line, false
	}
	var texts []json.RawMessage
	if json.Unmarshal(trig["outside_text"], &texts) != nil || len(texts) == 0 {
		return line, false
	}
	trig["outside_text"] = json.RawMessage("[]")
	tb, err := json.Marshal(trig)
	if err != nil {
		return line, false
	}
	rec["trigger"] = tb
	out, err := json.Marshal(rec)
	if err != nil {
		return line, false
	}
	return append(out, line[len(body):]...), true
}
