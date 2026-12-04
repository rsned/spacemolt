package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

// speakerPrefix matches a leading "Name:" a model sometimes adds: one token
// with no spaces, followed by a colon and whitespace (or end of text).
var speakerPrefix = regexp.MustCompile(`^[\p{L}\p{N}_-]{1,32}:(?:[ \t]+|$)`)

// ParseReply turns raw model text into exactly one chat line. It repairs only
// surrounding whitespace, surrounding quotes and a leading "Name:" prefix; an
// empty result, more than one line, or more than maxWords words is an error.
func ParseReply(text string, maxWords int) (string, error) {
	s := strings.TrimSpace(text)
	s = strings.TrimSpace(trimQuotes(s))
	s = strings.TrimSpace(speakerPrefix.ReplaceAllString(s, ""))
	s = strings.TrimSpace(trimQuotes(s))
	if s == "" {
		return "", errors.New("reply is empty")
	}
	if strings.ContainsFunc(s, isLineBreakOrControl) {
		return "", errors.New("reply contains a line break or control character")
	}
	if n := len(strings.Fields(s)); n > maxWords {
		return "", fmt.Errorf("reply has %d words, limit %d", n, maxWords)
	}
	return s, nil
}

// isLineBreakOrControl reports control characters (including \n, \r, \v, \f,
// NUL and U+0085) and the Unicode line/paragraph separators.
func isLineBreakOrControl(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

// trimQuotes removes one pair of matching surrounding double quotes.
func trimQuotes(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

type choiceReply struct {
	Thought string `json:"thought"`
	Choice  string `json:"choice"`
}

// ParseChoice parses {"thought": "...", "choice": "..."} (optionally inside a
// ```json fence) and requires choice to equal one of candidates exactly.
// Unknown keys and any content after the JSON object are errors.
func ParseChoice(text string, candidates []string) (thought, choice string, err error) {
	s := stripFence(strings.TrimSpace(text))
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	var r choiceReply
	if err := dec.Decode(&r); err != nil {
		return "", "", fmt.Errorf("choice is not a valid JSON object: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return "", "", errors.New("unexpected content after JSON object")
	}
	for _, c := range candidates {
		if r.Choice == c {
			return r.Thought, r.Choice, nil
		}
	}
	return "", "", fmt.Errorf("choice %q is not a candidate", r.Choice)
}

// stripFence removes a surrounding ``` or ```json fence, if the text both
// starts and ends with one.
func stripFence(s string) string {
	if !strings.HasPrefix(s, "```") || !strings.HasSuffix(s, "```") || len(s) < 6 {
		return s
	}
	body := s[3 : len(s)-3]
	body = strings.TrimPrefix(body, "json")
	return string(bytes.TrimSpace([]byte(body)))
}
