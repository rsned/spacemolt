package guard

import (
	"strings"
	"unicode"
)

// DefaultProfanity is a compact list of common English profanity and slur
// stems. CheckReply always applies it; ReplyCtx.Profanity adds to it.
var DefaultProfanity = []string{
	"fuck", "motherfucker", "clusterfuck", "shit", "bullshit", "horseshit", "dipshit",
	"bitch", "cunt", "asshole", "ass", "dumbass", "jackass", "dick", "cock", "pussy",
	"bastard", "damn", "hell", "crap", "piss", "whore", "slut", "twat", "wank",
	"nigger", "nigga", "faggot", "fag", "dyke", "tranny", "retard", "spic", "chink", "kike",
}

// suffixes a stem may carry and still count as the same word.
var suffixes = []string{"", "s", "es", "ed", "er", "ers", "ing", "in", "y", "ty", "py", "ies", "it"}

// leet maps look-alike symbols to letters. '*' is a wildcard instead (see
// foldTokens) because "f*ck" and "sh*t" hide different vowels.
var leet = map[rune]rune{
	'@': 'a', '$': 's', '0': 'o', '1': 'i', '!': 'i', '|': 'i',
	'3': 'e', '4': 'a', '5': 's', '7': 't', '+': 't', 'v': 'u',
}

const wildcard = '?'

// foldTokens lowercases text and splits it into words. With leet set,
// symbol and digit substitutions are undone and '*' becomes a wildcard;
// without it every non-letter separates words. Runs of single-letter words
// ("F U C K", "f.u.c.k") are also emitted joined into one word.
func foldTokens(text string, leetMode bool) []string {
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range strings.ToLower(text) {
		if leetMode {
			if r == '*' {
				cur = append(cur, wildcard)
				continue
			}
			if m, ok := leet[r]; ok {
				r = m
			}
		}
		if unicode.IsLetter(r) {
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()

	// join runs of single-letter tokens
	out := append([]string(nil), tokens...)
	run := ""
	n := 0
	for _, t := range append(tokens, "") {
		if len([]rune(t)) == 1 {
			run += t
			n++
			continue
		}
		if n >= 2 {
			out = append(out, run)
		}
		run, n = "", 0
	}
	return out
}

// squeezeRuns shortens runs of identical letters to at most keep.
func squeezeRuns(s string, keep int) string {
	var b strings.Builder
	var last rune
	count := 0
	for _, r := range s {
		if r == last {
			count++
		} else {
			last, count = r, 1
		}
		if count <= keep {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// matchForm reports whether word equals form, where '?' in word matches any letter.
func matchForm(word, form string) bool {
	w, f := []rune(word), []rune(form)
	if len(w) != len(f) {
		return false
	}
	for i := range w {
		if w[i] != f[i] && w[i] != wildcard {
			return false
		}
	}
	return true
}

type stemForms struct {
	exact     []string // stem+suffix
	collapsed []string // fully de-duplicated, only for stems of 4+ distinct-run letters
}

func buildForms(stems []string) stemForms {
	var sf stemForms
	for _, s := range stems {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		long := len([]rune(squeezeRuns(s, 1))) >= 4
		for _, suf := range suffixes {
			sf.exact = append(sf.exact, s+suf)
			if long {
				sf.collapsed = append(sf.collapsed, squeezeRuns(s+suf, 1))
			}
		}
	}
	return sf
}

// profaneWord returns the offending folded word, or "" when the text is clean.
func profaneWord(text string, extra []string) string {
	sf := buildForms(append(append([]string(nil), DefaultProfanity...), extra...))
	for _, leetMode := range []bool{false, true} {
		for _, w := range foldTokens(text, leetMode) {
			two, one := squeezeRuns(w, 2), squeezeRuns(w, 1)
			for _, f := range sf.exact {
				if matchForm(w, f) || matchForm(two, f) {
					return w
				}
			}
			for _, f := range sf.collapsed {
				if matchForm(one, f) {
					return w
				}
			}
		}
	}
	return ""
}
