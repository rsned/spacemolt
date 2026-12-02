package supervisor

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// WorkerSpec is one roster entry the supervisor will spawn.
type WorkerSpec struct {
	AgentID string `yaml:"agent_id"`
	Role    string `yaml:"role"`
	Station string `yaml:"station"`
	// MissionCategories, when set, is forwarded to the worker as
	// --mission-categories (comma-joined) so a mission-runner fleet can run
	// beyond the delivery default — e.g. the learning pool's
	// [delivery, exploration]. Empty leaves the worker's delivery-only default.
	MissionCategories []string `yaml:"mission_categories,omitempty"`
	// EnableFreight forwards --enable-freight, opting this worker into the
	// /shipping carrier path (evaluated co-equally with the mission board).
	// Default false = freight fully dormant. Canary one worker before any
	// pool rollout — see the Rollout section of
	// docs/superpowers/plans/2026-07-20-shipping-carrier-subproject-b.md.
	EnableFreight bool `yaml:"enable_freight,omitempty"`
	// FreightMaxPackages forwards --freight-max-packages, capping concurrent
	// freight contracts (sub-project C multi-package trips). 0/1 = the v1
	// single-contract behavior; canary fighter-4 runs 3. Layers UNDER the
	// server/cargo headroom gates.
	FreightMaxPackages int `yaml:"freight_max_packages,omitempty"`
	// SweepRing, SweepStartDeg and SweepLaunchCost configure the
	// pathfinder_sweep role (--sweep-ring etc.): ring radius in LY, start
	// angle in degrees, and the hull's launch-cost estimate. Zero = unset.
	// Spec: docs/superpowers/specs/2026-11-12-pathfinder-frontier-sweep-design.md
	SweepRing     float64 `yaml:"sweep_ring,omitempty"`
	SweepStartDeg float64 `yaml:"sweep_start_deg,omitempty"`
	// SweepSpanDeg ends a lap after this many degrees (a partial pass); 0 is a full 360° lap.
	SweepSpanDeg    float64 `yaml:"sweep_span_deg,omitempty"`
	SweepLaunchCost float64 `yaml:"sweep_launch_cost,omitempty"`
	// SweepStage is the optional pre-lap route "refuel,launch,target".
	SweepStage string `yaml:"sweep_stage,omitempty"`
	// SweepMode "void" flies the interior void sweep instead of a ring lap;
	// SweepVoidRun is its shared ledger (default data/sweep/void-run.json).
	// Spec: docs/superpowers/specs/2026-11-14-interior-void-sweep-design.md
	SweepMode    string `yaml:"sweep_mode,omitempty"`
	SweepVoidRun string `yaml:"sweep_void_run,omitempty"`
	// FrontierWedge is the frontier_explore role's compass direction (E, NE,
	// N, NW, W, SW, S, SE); FrontierRun its shared ledger (default
	// data/sweep/frontier-run.json). sweep_launch_cost applies to it too.
	// Spec: docs/superpowers/specs/2026-11-18-frontier-full-explore-design.md
	FrontierWedge string `yaml:"frontier_wedge,omitempty"`
	FrontierRun   string `yaml:"frontier_run,omitempty"`
	// ExploreStaleDays is the explorer role's revisit age in days; 0 keeps
	// the 1-day default. 7 sweeps the galaxy about weekly.
	// Spec: docs/superpowers/specs/2026-11-26-explorer-weekly-sweep-design.md
	ExploreStaleDays int `yaml:"explore_stale_days,omitempty"`
	// TowMode ("scrap" default, or "sell") and TowHomeStation (base id; empty
	// keeps Cloverfield's) configure the tow role.
	TowMode        string `yaml:"tow_mode,omitempty"`
	TowHomeStation string `yaml:"tow_home_station,omitempty"`
	// Consign forwards --consign, a standing instruction to hand named items
	// from this station's personal storage to a named hauler as part of the
	// ordinary idle pass -- no manual control and no interrupted routine.
	//
	// Each entry is item:recipient:min[:keep]. It is an explicit ALLOW-LIST:
	// gifting is irreversible, and the drone project's reserved energy
	// crystals and a ship's fuel cells sit in the same storage, so there are
	// deliberately no patterns. keep holds back a reserve for an item the
	// collector also consumes.
	//
	// Works without a rendezvous: send_gift lands in the recipient's storage
	// at the SENDING station and waits for them, so a pinned collector can
	// consign to a hauler that is days away.
	Consign []string `yaml:"consign,omitempty"`
	// ConsignOffer forwards --consign-offer: items this collector advertises
	// to the whole hauler fleet as consigned (withdraw_then_sell) routes,
	// instead of naming a recipient. Whichever hauler claims the route gets
	// the gift, through the handoff queue. Each entry is item[:keep]; the same
	// allow-list discipline as Consign applies.
	ConsignOffer []string `yaml:"consign_offer,omitempty"`
	// Shopkeep forwards --shopkeep: items this resident lists on its own
	// station's exchange from personal storage, each item:start[:floor]. The
	// same allow-list discipline as Consign applies: a sale is irreversible.
	Shopkeep []string `yaml:"shopkeep,omitempty"`
	// FactionPull forwards --faction-pull: explicit items this crafter moves
	// from faction storage to personal storage on the idle pass. Each entry is
	// item[:keep]; keep units stay in faction storage.
	FactionPull []string `yaml:"faction_pull,omitempty"`
	// SpikeConsign forwards --spike-consign: also offer (and, with
	// FactionPull, pull) the items with an active market spike, read from the
	// market DB each idle pass. Needs a handoff queue, like ConsignOffer.
	SpikeConsign bool `yaml:"spike_consign,omitempty"`
	// SpikeKeep forwards --spike-keep: item:keep entries, the units of a
	// spike item that stay behind when a spike adds it. Unlisted keep 0.
	SpikeKeep []string `yaml:"spike_keep,omitempty"`
	// GiftTo forwards --gift-to: the collector hauler's agent id a hunter
	// gifts its banked creature parts to at its base station. Empty keeps
	// the hunter banking only.
	GiftTo string `yaml:"gift_to,omitempty"`
	// HuntAmmoCap forwards --hunt-ammo-cap: the most credits a hunter spends
	// on ammunition per sortie. Zero keeps the worker default (5000).
	HuntAmmoCap float64 `yaml:"hunt_ammo_cap,omitempty"`
	// HuntExplore forwards --hunt-explore: comma-separated kind=epsilon
	// exploration rates for the hunt decisions. Empty leaves exploration off.
	HuntExplore string `yaml:"hunt_explore,omitempty"`
	// Pipeline forwards --pipeline "item,system,poi,to,recipient": the pinned
	// mine-and-hand-off route of a pipeline_miner worker.
	Pipeline string `yaml:"pipeline,omitempty"`
	// DisableFreightBootstrap forwards --freight-bootstrap=false, turning off the
	// probationary loss-leader floor while leaving freight enabled. Zero value
	// (false) keeps the CLI default (bootstrap on).
	DisableFreightBootstrap bool `yaml:"disable_freight_bootstrap,omitempty"`
}

type fleetFile struct {
	Workers []WorkerSpec `yaml:"workers"`
}

// LoadFleet parses the fleet roster YAML at path.
func LoadFleet(path string) ([]WorkerSpec, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("supervisor: read fleet: %w", err)
	}
	var ff fleetFile
	if err := yaml.Unmarshal(raw, &ff); err != nil {
		return nil, fmt.Errorf("supervisor: parse fleet: %w", err)
	}
	for i, w := range ff.Workers {
		if w.AgentID == "" {
			return nil, fmt.Errorf("supervisor: fleet entry %d missing agent_id", i)
		}
	}
	return ff.Workers, nil
}
