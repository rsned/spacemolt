package service

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // knowledge DB driver

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/persona/budget"
	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/fleetid"
	"github.com/rsned/spacemolt/pkg/persona/guard"
	"github.com/rsned/spacemolt/pkg/persona/live"
	"github.com/rsned/spacemolt/pkg/persona/memory"
	"github.com/rsned/spacemolt/pkg/persona/model"
)

// Open builds the production Deps for cfg (paths resolved with
// cfg.ResolvePaths(root)) under the data directory root
// (agents in root/agents, persona state in root/personas, fleet status in
// root/overmind). Ticks is left nil for the caller to set. Count mode opens
// no ledger, salt or model. In shadow mode a tier whose API key env var or
// model id is missing is left unconfigured with a logged warning; its
// pilots get "no_model". The returned close function releases everything.
func Open(cfg Config, root string, logf func(string, ...any)) (Deps, func() error, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	cfg = cfg.ResolvePaths(root)
	agents := filepath.Join(root, "agents")
	personas := filepath.Join(root, "personas")
	var closers []func() error
	closeAll := func() error {
		var errs []error
		for i := len(closers) - 1; i >= 0; i-- {
			errs = append(errs, closers[i]())
		}
		return errors.Join(errs...)
	}
	fail := func(err error) (Deps, func() error, error) {
		_ = closeAll()
		return Deps{}, nil, err
	}

	id, err := fleetid.Load(agents)
	if err != nil {
		return fail(err)
	}
	d := Deps{
		Root:     root,
		Resolver: live.Resolver{AgentsDir: agents, OvermindDir: filepath.Join(root, "overmind")},
		Identity: id,
		Clock:    time.Now,
		OpenMbox: func(agentID string) (MboxReader, error) {
			return mbox.OpenReadOnly(filepath.Join(agents, agentID, "mbox.db"))
		},
		Logf: logf,
	}

	if db, kerr := openKnowledgeRO(cfg.KnowledgeDB); kerr != nil {
		logf("persona: kill triggers disabled: %v", kerr)
	} else {
		d.KillDB = db
		closers = append(closers, db.Close)
	}

	if cfg.TradeLeads.Enabled {
		if db, merr := openKnowledgeRO(filepath.Join(root, "market.db")); merr != nil {
			logf("persona: trade leads disabled: %v", merr)
		} else {
			d.MarketDB = db
			closers = append(closers, db.Close)
		}
	}

	if cfg.Mode != ModeShadow {
		return d, closeAll, nil
	}

	if d.Hasher, err = declog.NewHasher(filepath.Join(personas, "log-salt")); err != nil {
		return fail(fmt.Errorf("persona: log salt: %w", err))
	}
	// Memory is read and staged only in shadow mode; no other mode opens
	// (or creates) memory.db. The hasher above has made personas/.
	if cfg.Memory.Enabled {
		if st, merr := memory.Open(filepath.Join(personas, "memory.db")); merr != nil {
			logf("persona: memory disabled: %v", merr)
		} else {
			d.Memory = st
			closers = append(closers, st.Close)
		}
	}
	engage, err := guard.OpenLedger(filepath.Join(personas, "engage-shadow.db"))
	if err != nil {
		return fail(err)
	}
	engage.Caps = cfg.Caps
	closers = append(closers, engage.Close)
	d.Ledger = engage

	spend, err := budget.OpenLedger(filepath.Join(personas, "spend.db"), cfg.Ledger)
	if err != nil {
		return fail(err)
	}
	closers = append(closers, spend.Close)

	acting, local := BuildModels(cfg, logf)
	d.Router = budget.Router{
		Acting:     acting,
		ActingTier: cfg.ActingTier,
		Local:      local,
		Ledger:     spend,
		Price:      cfg.Prices,
		Shadow:     true,
	}
	return d, closeAll, nil
}

// BuildModels constructs the configured model clients. A tier with no model
// id or no API key is skipped with one warning; keys are never printed.
func BuildModels(cfg Config, logf func(string, ...any)) (map[string]model.Model, model.Model) {
	acting := map[string]model.Model{}
	if cfg.Claude.Model == "" {
		logf("persona: warning: claude tier disabled: no model id configured")
	} else if c, err := model.NewClaude(cfg.Claude); err != nil {
		logf("persona: warning: claude tier disabled: %v", err)
	} else {
		acting[model.TierClaude] = c
	}
	if cfg.Gemini.Model == "" {
		logf("persona: warning: gemini tier disabled: no model id configured")
	} else if g, err := model.NewGemini(cfg.Gemini); err != nil {
		logf("persona: warning: gemini tier disabled: %v", err)
	} else {
		acting[model.TierGemini] = g
	}
	var local model.Model
	if cfg.Ollama.Model == "" {
		logf("persona: warning: local tier disabled: no ollama model configured")
	} else {
		local = model.NewOllama(cfg.Ollama)
	}
	return acting, local
}

// openKnowledgeRO opens the knowledge DB read-only. A missing file is an
// error (never created).
func openKnowledgeRO(path string) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("no knowledge_db configured")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
