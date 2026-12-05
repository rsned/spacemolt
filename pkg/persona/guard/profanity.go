package guard

import (
	"regexp"
	"strings"
	"unicode"
)

// containStems are matched anywhere inside a word ("motherfucking",
// "shithead"), so only stems with no everyday word containing them belong
// here; exceptions that do occur are in allowedWords.
var containStems = []string{
	"fuck", "phuck", "phuk", "shit", "bitch", "biatch", "dick", "cock", "slut", "whore", "pussy",
	"bastard", "nigg", "faggot", "prick", "bollock", "goddamn", "piss", "jizz",
}

// wholeStems must be a whole word, optionally with a common suffix, because
// everyday words contain them (Scunthorpe, class, swank, he'll, scrap...).
var wholeStems = []string{
	"asshole", "asshat", "arsehole", "dumbass", "jackass", "smartass", "fatass",
	"cunt", "ass", "hell", "damn", "dammit", "goddam", "crap", "fag", "spic", "kike", "chink",
	"dyke", "tranny", "retard", "wank", "twat", "arse", "bugger", "tosser", "cum", "coon", "paki",
	"tits", "wtf", "stfu", "gtfo", "fml", "lmfao", "sht", "fuk", "fck", "fuq", "fuc",
}

// DefaultProfanity lists every stem CheckReply always applies;
// ReplyCtx.Profanity adds to it.
var DefaultProfanity = append(append([]string(nil), containStems...), wholeStems...)

// allowedWords are everyday words (and names) that contain a containStem;
// they are blanked out before the containment check.
var allowedWords = []string{
	"cockpit", "cocktail", "peacock", "hancock", "hitchcock", "babcock", "cockburn", "wilcock",
	"cockatoo", "cockatiel", "cockney", "cockroach", "woodcock", "shuttlecock", "cockerel",
	"dickens", "dickson", "dickinson", "dickerson", "dickey", "shiitake", "shitake",
	"snigger", "niggle", "niggling", "cocky", "cockier", "cockiest", "cockiness",
	"prickly", "prickle", "prickles", "mishit", "pussycat", "pussycats",
}

// allowedPhrases are removed from the text before it is tokenised.
var allowedPhrases = regexp.MustCompile(`cock-a-doodle|moby[\s-]*dick|dick\s+tracy`)

// restrictedSuffixes limits the endings of stems that begin everyday words
// (spice, cumin, damning); stems not listed use the full suffixes list.
var restrictedSuffixes = map[string][]string{
	"spic": {"", "s"}, "kike": {"", "s"}, "coon": {"", "s"}, "paki": {"", "s"},
	"cum": {"", "s"}, "tits": {""}, "damn": {"", "s", "ed", "it"},
}

func suffixesFor(stem string) []string {
	if r, ok := restrictedSuffixes[stem]; ok {
		return r
	}
	return suffixes
}

// suffixes a whole stem may carry and still count as the same word.
var suffixes = []string{"", "s", "es", "ed", "er", "ers", "ing", "in", "y", "ty", "py", "ies", "it"}

// leet maps look-alike symbols to letters. '*' is a wildcard instead (see
// foldTokens) because "f*ck" and "sh*t" hide different vowels.
var leet = map[rune]rune{
	'@': 'a', '$': 's', '0': 'o', '1': 'i', '!': 'i', '|': 'i',
	'3': 'e', '4': 'a', '5': 's', '7': 't', '+': 't', 'v': 'u',
}

const (
	wildcard   = '?'
	shortToken = 2 // tokens this short may be fragments of a split word
)

var accents = func() *strings.Replacer {
	table := map[string]string{
		"a": "àáâãäåāăą", "c": "çćčĉċ", "d": "ďđ", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ",
		"i": "ìíîïĩīĭįı", "j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņň", "o": "òóôõöøōŏő",
		"r": "ŕŗř", "s": "śŝşš", "t": "ţťŧ", "u": "ùúûüũūŭůűų", "w": "ŵ", "y": "ýÿŷ", "z": "źżž",
	}
	var pairs []string
	for plain, marked := range table {
		for _, r := range marked {
			pairs = append(pairs, string(r), plain)
		}
	}
	return strings.NewReplacer(pairs...)
}()

// normalize folds full-width forms to ASCII, drops combining marks, lowercases
// and strips common accents. (golang.org/x/text is not a direct dependency, so
// this is done by hand.)
func normalize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			r -= 0xFEE0
		case r >= 0x0300 && r <= 0x036F, r == 0x00AD, r == 0x2060, r == 0xFEFF, r >= 0x200B && r <= 0x200F:
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return accents.Replace(b.String())
}

// candidates are the words one folded variant of a text offers for matching.
type candidates struct {
	words []string // single tokens: matched whole, by containment and squeezed
	joins []string // runs of 1-2 letter fragments glued together: exact whole match only
}

// contraction endings ("he'll", "that's") are dropped so they cannot glue into a word.
var reContraction = regexp.MustCompile(`['’](?:ll|re|ve|d|s|t|m)\b`)

// foldTokens splits already-normalised text into words. With leetMode set,
// symbol and digit substitutions are undone ('*' becomes a wildcard), but only
// inside a whitespace-delimited chunk that holds a letter, so a bare number
// stays a number. Without it every non-letter separates words.
func foldTokens(text string, leetMode bool) candidates {
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, string(cur))
			cur = cur[:0]
		}
	}
	// A sub-token is a run of letters, digits and look-alike symbols. Symbol
	// folding applies only to a sub-token holding a letter, so "455" stays a
	// number; '*' is a wildcard only between letters ("f*ck"), never at an
	// edge ("*waves*", "**bold**").
	process := func(sub []rune) {
		if leetMode && strings.ContainsFunc(string(sub), unicode.IsLetter) {
			for _, r := range strings.Trim(string(sub), "*") {
				if r == '*' {
					cur = append(cur, wildcard)
					continue
				}
				if m, ok := leet[r]; ok {
					r = m
				}
				if unicode.IsLetter(r) {
					cur = append(cur, r)
				} else {
					flush()
				}
			}
		} else {
			for _, r := range sub {
				if unicode.IsLetter(r) {
					cur = append(cur, r)
				} else {
					flush()
				}
			}
		}
		flush()
	}
	wordish := func(r rune) bool {
		_, sym := leet[r]
		return unicode.IsLetter(r) || unicode.IsDigit(r) || sym || r == '*'
	}
	var sub []rune
	for _, r := range reContraction.ReplaceAllString(text, "") + " " {
		if wordish(r) {
			sub = append(sub, r)
			continue
		}
		if len(sub) > 0 {
			process(sub)
			sub = sub[:0]
		}
	}

	c := candidates{words: tokens}
	run, n := "", 0
	for _, t := range append(append([]string(nil), tokens...), "") {
		if t != "" && len([]rune(t)) <= shortToken {
			run += t
			n++
			continue
		}
		if n >= 2 {
			c.joins = append(c.joins, run)
		}
		run, n = "", 0
	}
	return c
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
func matchForm(word, form string) bool { return matchRunes([]rune(word), []rune(form)) }

func matchRunes(w, f []rune) bool {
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

// containsForm reports whether word contains form, '?' in word matching any letter.
func containsForm(word, form string) bool {
	w, f := []rune(word), []rune(form)
	for i := 0; i+len(f) <= len(w); i++ {
		if matchRunes(w[i:i+len(f)], f) {
			return true
		}
	}
	return false
}

type matcher struct {
	contain, containCollapsed []string
	whole, wholeCollapsed     []string
}

func newMatcher(extra []string) matcher {
	var m matcher
	addContain := func(s string) {
		m.contain = append(m.contain, s)
		if c := squeezeRuns(s, 1); len([]rune(c)) >= 4 {
			m.containCollapsed = append(m.containCollapsed, c)
		}
	}
	addWhole := func(s string) {
		long := len([]rune(squeezeRuns(s, 1))) >= 4
		for _, suf := range suffixesFor(s) {
			m.whole = append(m.whole, s+suf)
			if long {
				m.wholeCollapsed = append(m.wholeCollapsed, squeezeRuns(s+suf, 1))
			}
		}
	}
	for _, s := range containStems {
		addContain(s)
	}
	for _, s := range wholeStems {
		addWhole(s)
	}
	for _, s := range extra {
		s = normalize(strings.TrimSpace(s))
		switch {
		case s == "":
		case len([]rune(s)) >= 4:
			addContain(s)
		default:
			addWhole(s)
		}
	}
	return m
}

func blankAllowed(w string) string {
	for _, a := range allowedWords {
		w = strings.ReplaceAll(w, a, "_")
	}
	return w
}

func (m matcher) containsProfanity(w string) bool {
	w = blankAllowed(w)
	two, one := squeezeRuns(w, 2), squeezeRuns(w, 1)
	for _, s := range m.contain {
		if containsForm(w, s) || containsForm(two, s) {
			return true
		}
	}
	for _, s := range m.containCollapsed {
		if containsForm(one, s) {
			return true
		}
	}
	return false
}

// isExactStem reports whether w equals a whole stem (with optional suffix) exactly.
func (m matcher) isExactStem(w string) bool {
	for _, f := range m.whole {
		if matchForm(w, f) {
			return true
		}
	}
	for _, st := range m.contain {
		for _, suf := range suffixes {
			if matchForm(w, st+suf) {
				return true
			}
		}
	}
	return false
}

func (m matcher) isProfaneWord(w string) bool {
	two, one := squeezeRuns(w, 2), squeezeRuns(w, 1)
	for _, f := range m.whole {
		if matchForm(w, f) || matchForm(two, f) {
			return true
		}
	}
	for _, f := range m.wholeCollapsed {
		if matchForm(one, f) {
			return true
		}
	}
	return false
}

// profaneWord reports whether text contains profanity from the built-in
// stems or extra, after folding case, accents, full-width forms, symbol
// substitutions, spacing and repeated letters.
func profaneWord(text string, extra []string) bool {
	m := newMatcher(extra)
	text = allowedPhrases.ReplaceAllString(normalize(text), " ")
	for _, leetMode := range []bool{false, true} {
		c := foldTokens(text, leetMode)
		for _, w := range c.words {
			if m.isProfaneWord(w) || m.containsProfanity(w) {
				return true
			}
		}
		for _, w := range c.joins {
			if m.isExactStem(w) {
				return true
			}
		}
	}
	return false
}
