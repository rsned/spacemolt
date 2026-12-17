package stations

// consoleStation is one of our stations (or outposts) the console can show.
type consoleStation struct {
	ID      string `json:"id"`     // base id: the key for base_snapshots
	Name    string `json:"name"`   // display name
	System  string `json:"system"` // display system name
	Model   string `json:"model"`  // default hologram model id (a stationModels id)
	Default bool   `json:"default"`
}

// consoleStations are the stations the console offers, in rail order; the
// first is the default. Like stationModels, the id is the only thing a
// request may name: a ?station= value is looked up here and refused if absent.
var consoleStations = []consoleStation{
	{ID: "c976fa7df53c87f9616165d7d411b41a", Name: "Conjunction Junction", System: "Cloverfield", Model: "player__wheel__capital_s5521", Default: true},
	{ID: "b7ecd9b1ce7c2689d73d4f15f30dd134", Name: "Jim Bob's Backwater Shack", System: "Beid", Model: "player__drum__capital_s5531"},
	{ID: "3d68842d81c5f8007627aee8d0477b17", Name: "Stairway To Heaven", System: "Glenhaven", Model: "player__terraces__capital_s5551"},
	// Jump gate construction site (an outpost); no outpost model exists, so it borrows the pylon toroid.
	{ID: "27cfcb657130fed2a2e3daaf5f5c5b19", Name: "To Luminous Frame", System: "Glenhaven", Model: "voidborn__pylon_toroid__moderate_s5440"},
	// The same gate's far end (the near end's partner_base_id). Unstaffed, so it
	// shows data only once a docked agent runs the station captures there.
	{ID: "fdcdd42bbe90263730f959a0c965f93d", Name: "Luminous Frame gate (far end)", System: "Luminous Frame", Model: "voidborn__pylon_toroid__moderate_s5440"},
}

func findStation(id string) (consoleStation, bool) {
	for _, st := range consoleStations {
		if st.ID == id {
			return st, true
		}
	}
	return consoleStation{}, false
}
