package main

import "testing"

// `facility faction_fire poi:<id>` went out as facility_type (live
// 2026-12-26), and the server answered invalid_target.
func TestBuildFacilityPayload_GatePositionals(t *testing.T) {
	cases := []struct {
		in        []string
		key, want string
	}{
		{[]string{"facility", "faction_fire", "poi:94270e00dcb6561f73f5f02af77e5113"}, "target", "poi:94270e00dcb6561f73f5f02af77e5113"},
		{[]string{"facility", "repair", "5c614f940678aeb1969fcb60b09dc11f"}, "facility_id", "5c614f940678aeb1969fcb60b09dc11f"},
		{[]string{"facility", "dismantle", "abc"}, "facility_id", "abc"},
		{[]string{"facility", "faction_dismantle", "abc"}, "facility_id", "abc"},
		{[]string{"facility", "faction_build", "crystal_infusion_still"}, "facility_type", "crystal_infusion_still"},
	}
	for _, c := range cases {
		p, _, err := buildFacilityPayload(c.in)
		if err != nil {
			t.Errorf("%v: %v", c.in, err)
			continue
		}
		if p[c.key] != c.want {
			t.Errorf("%v: %s = %#v, want %q (payload %v)", c.in, c.key, p[c.key], c.want, p)
		}
	}
}
