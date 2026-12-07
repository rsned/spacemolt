package main

import (
	"database/sql"
	"flag"
	"fmt"
)

// treasureCacheStation is the one non-stronghold station that sells
// contraband.
const treasureCacheStation = "treasure_cache_trading_post"

// loadContrabandRule reads the contraband item ids (KB category
// "contraband") and the stations allowed to source them: every pirate
// stronghold, keyed by POI id because market data is, plus Treasure Cache.
func loadContrabandRule(kbPath string) (items, sources map[string]bool, err error) {
	db, err := sql.Open("sqlite", "file:"+kbPath+"?mode=ro")
	if err != nil {
		return nil, nil, fmt.Errorf("open kb %s: %w", kbPath, err)
	}
	defer func() { _ = db.Close() }()

	items, err = queryIDSet(db, `SELECT id FROM items WHERE category = 'contraband'`)
	if err != nil {
		return nil, nil, fmt.Errorf("contraband items: %w", err)
	}
	sources, err = queryIDSet(db, `SELECT poi_id FROM bases WHERE empire = 'pirates' AND poi_id <> ''`)
	if err != nil {
		return nil, nil, fmt.Errorf("stronghold stations: %w", err)
	}
	sources[treasureCacheStation] = true
	return items, sources, nil
}

// queryIDSet runs a one-column query and returns its values as a set.
func queryIDSet(db *sql.DB, query string) (map[string]bool, error) {
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// addRuleFlags registers the opportunity-rule flags shared by scan and watch.
func addRuleFlags(fs *flag.FlagSet, cfg *scanConfig) {
	fs.StringVar(&cfg.kbPath, "kb-path", cfg.kbPath, "knowledge base for the contraband source rule (empty disables it)")
	fs.StringVar(&cfg.excludeItems, "exclude-items", cfg.excludeItems, "comma-separated items never scanned")
}

// applyScanRules loads the contraband rule and the item exclusions into
// cfg.opts. A knowledge base that cannot be read is an error: scanning
// without the rule recreates the phantom contraband lanes it exists to stop.
func applyScanRules(cfg *scanConfig) error {
	if ex := splitItems(cfg.excludeItems); len(ex) > 0 {
		cfg.opts.ExcludeItems = make(map[string]bool, len(ex))
		for _, id := range ex {
			cfg.opts.ExcludeItems[id] = true
		}
	}
	if cfg.kbPath == "" {
		return nil
	}
	items, sources, err := loadContrabandRule(cfg.kbPath)
	if err != nil {
		return err
	}
	cfg.opts.ContrabandItems, cfg.opts.ContrabandSources = items, sources
	return nil
}
