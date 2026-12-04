package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/rsned/spacemolt/pkg/persona/spec"
)

// runLint implements: persona lint [--root data] [ids...]
func runLint(args []string) int {
	fs := flag.NewFlagSet("lint", flag.ContinueOnError)
	root := fs.String("root", "data", "data directory (agents under <root>/agents, personas under <root>/personas)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	agentsDir := filepath.Join(*root, "agents")
	personasDir := filepath.Join(*root, "personas")

	ids := fs.Args()
	if len(ids) == 0 {
		entries, err := os.ReadDir(agentsDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "persona lint:", err)
			return 2
		}
		for _, e := range entries {
			if _, err := os.Stat(filepath.Join(agentsDir, e.Name(), "persona.yaml")); err == nil {
				ids = append(ids, e.Name())
			}
		}
		sort.Strings(ids)
	}

	arch, err := spec.LoadArchetypes(personasDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "persona lint:", err)
		return 2
	}
	known := func(id string) bool {
		st, err := os.Stat(filepath.Join(agentsDir, id))
		return err == nil && st.IsDir()
	}

	bad := false
	report := func(p spec.Problem) {
		bad = true
		fmt.Printf("%s: %s: %s\n", p.Pilot, p.Field, p.Msg)
	}
	for _, id := range ids {
		p, err := spec.LoadPersona(agentsDir, id)
		if err != nil {
			report(spec.Problem{Pilot: id, Field: "file", Msg: err.Error()})
			continue
		}
		for _, pr := range spec.CheckID(p, id) {
			report(pr)
		}
		for _, pr := range spec.CheckDoctrine(p, personasDir) {
			report(pr)
		}
		var crew *spec.Crew
		if p.Crew != "" {
			c, err := spec.LoadCrew(personasDir, p.Crew)
			if err != nil {
				report(spec.Problem{Pilot: id, Field: "crew", Msg: err.Error()})
			} else {
				crew = &c
			}
		}
		for _, pr := range spec.Lint(p, crew, arch, known) {
			report(pr)
		}
	}
	if bad {
		return 1
	}
	fmt.Printf("ok: %d persona(s)\n", len(ids))
	return 0
}
