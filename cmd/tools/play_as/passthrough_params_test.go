package main

import "testing"

func TestPassthroughParamName(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		n    int
		want string
	}{
		{"faction_scan_poi", 1, "poi_id"},
		{"faction_scan_poi", 2, "arg2"},
		{"some_unknown_cmd", 1, "arg1"},
		{"treaty", 1, "action"},
		{"treaty", 2, "treaty_id"},
	} {
		if got := passthroughParamName(tc.cmd, tc.n); got != tc.want {
			t.Errorf("passthroughParamName(%q, %d) = %q, want %q", tc.cmd, tc.n, got, tc.want)
		}
	}
}

func TestPassthroughValueDecodesJSON(t *testing.T) {
	got, ok := passthroughValue(`[{"type":"claim","systems":["beid"]}]`).([]any)
	if !ok || len(got) != 1 {
		t.Fatalf("JSON array not decoded: %#v", got)
	}
	if v := passthroughValue("[not json"); v != "[not json" {
		t.Errorf("malformed JSON should stay a string, got %#v", v)
	}
	if v := passthroughValue("proclamation"); v != "proclamation" {
		t.Errorf("plain value changed: %#v", v)
	}
}
