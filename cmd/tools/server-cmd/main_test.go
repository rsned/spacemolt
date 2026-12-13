package main

import (
	"reflect"
	"testing"
)

func TestParseValueJSON(t *testing.T) {
	got := parseValue(`[{"type":"claim","systems":["cloverfield","beid"]}]`)
	want := []any{map[string]any{"type": "claim", "systems": []any{"cloverfield", "beid"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON array: got %#v, want %#v", got, want)
	}
	if got := parseValue(`{"a":1}`); !reflect.DeepEqual(got, map[string]any{"a": float64(1)}) {
		t.Fatalf("JSON object: got %#v", got)
	}
}

func TestParseValueScalarsUnchanged(t *testing.T) {
	cases := map[string]any{
		"true":                             true,
		"42":                               int64(42),
		"1.5":                              1.5,
		"158222749cdf759839e4cacd4f943691": "158222749cdf759839e4cacd4f943691",
		"[not json":                        "[not json",
	}
	for in, want := range cases {
		if got := parseValue(in); !reflect.DeepEqual(got, want) {
			t.Errorf("parseValue(%q) = %#v, want %#v", in, got, want)
		}
	}
}
