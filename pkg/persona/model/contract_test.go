package model

import "testing"

func TestParseReplyStripsQuotesAndPrefix(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Billy: \"Noted.\"", "Noted."},
		{"  \"Noted.\"\n", "Noted."},
		{"Billy: Noted.", "Noted."},
		{"plain reply", "plain reply"},
		{"Noted.\n", "Noted."},
	}
	for _, tc := range tests {
		got, err := ParseReply(tc.in, 10)
		if err != nil || got != tc.want {
			t.Errorf("ParseReply(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestParseReplyRejectsMultiline(t *testing.T) {
	for _, in := range []string{"one\ntwo", "one\r\ntwo", "Billy: a\n\nb", "Billy:\nhello",
		"a\u2028b", "a\u2029b", "a\x00b", "a\vb", "a\fb", "a\u0085b"} {
		if got, err := ParseReply(in, 10); err == nil {
			t.Errorf("ParseReply(%q) = %q, want error", in, got)
		}
	}
}

func TestParseReplyRejectsOverMaxWords(t *testing.T) {
	if _, err := ParseReply("one two three four", 3); err == nil {
		t.Error("want error for 4 words with max 3")
	}
	if _, err := ParseReply("one two three", 3); err != nil {
		t.Errorf("3 words with max 3: %v", err)
	}
}

func TestParseReplyRejectsEmpty(t *testing.T) {
	for _, in := range []string{"", "   ", "\"\"", "Billy:", "Billy: \"\""} {
		if got, err := ParseReply(in, 10); err == nil {
			t.Errorf("ParseReply(%q) = %q, want error", in, got)
		}
	}
}

var cands = []string{"greet", "ignore"}

func TestParseChoiceExact(t *testing.T) {
	thought, choice, err := ParseChoice(` {"thought": "hi there", "choice": "greet"} `, cands)
	if err != nil || thought != "hi there" || choice != "greet" {
		t.Fatalf("got %q %q %v", thought, choice, err)
	}
}

func TestParseChoiceFencedJSON(t *testing.T) {
	for _, in := range []string{
		"```json\n{\"thought\":\"t\",\"choice\":\"ignore\"}\n```",
		"```\n{\"thought\":\"t\",\"choice\":\"ignore\"}\n```\n",
	} {
		_, choice, err := ParseChoice(in, cands)
		if err != nil || choice != "ignore" {
			t.Errorf("ParseChoice(%q) = %q, %v", in, choice, err)
		}
	}
}

func TestParseChoiceRejectsUnknownCandidate(t *testing.T) {
	for _, c := range []string{"attack", "Greet", "greet ", ""} {
		in := `{"thought":"t","choice":"` + c + `"}`
		if _, got, err := ParseChoice(in, cands); err == nil {
			t.Errorf("choice %q accepted as %q", c, got)
		}
	}
}

func TestParseChoiceRejectsExtraFields(t *testing.T) {
	if _, _, err := ParseChoice(`{"thought":"t","choice":"greet","say":"hello"}`, cands); err == nil {
		t.Error("want error for extra key")
	}
}

func TestParseChoiceRejectsMalformed(t *testing.T) {
	for _, in := range []string{
		"",
		"greet",
		`{"thought":"t","choice":"greet"} trailing`,
		`{"thought":"t","choice":"greet"}{"thought":"t","choice":"ignore"}`,
		`{"thought":"t","choice":42}`,
		"```json\n{\"thought\":\"t\",\"choice\":\"greet\"}\n``` more",
		"Sure! {\"thought\":\"t\",\"choice\":\"greet\"}",
	} {
		if _, got, err := ParseChoice(in, cands); err == nil {
			t.Errorf("ParseChoice(%q) = %q, want error", in, got)
		}
	}
}
