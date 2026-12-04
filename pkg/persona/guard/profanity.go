package guard

import (
	"strings"
	"unicode"
)

// containStems are matched anywhere inside a word ("motherfucking",
// "shithead"), so only stems with no everyday word containing them belong
// here; exceptions that do occur are in allowedWords.
var containStems = []string{
	"fuck", "phuck", "shit", "bitch", "biatch", "dick", "cock", "slut", "whore", "pussy",
	"bastard", "nigg", "faggot", "prick", "bollock", "asshole", "asshat", "arsehole",
	"dumbass", "jackass", "smartass", "fatass", "goddamn", "piss", "jizz",
}

// wholeStems must be a whole word, optionally with a common suffix, because
// everyday words contain them (Scunthorpe, class, swank, he'll, scrap...).
var wholeStems = []string{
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
	"snigger", "niggle", "niggling",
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
	shortToken = 3 // tokens this short may be fragments of a split word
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
		case r >= 0x0300 && r <= 0x036F:
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return accents.Replace(b.String())
}

// candidates are the words one folded variant of a text offers for matching.
type candidates struct {
	words []string // whole tokens and runs of single letters
	joins []string // adjacent fragments glued together; containment checks only
}

// foldTokens splits already-normalised text into words. With leetMode set,
// symbol and digit substitutions are undone and '*' becomes a wildcard;
// without it every non-letter separates words.
func foldTokens(text string, leetMode bool) candidates {
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range text {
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

	c := candidates{words: append([]string(nil), tokens...)}
	// runs of single letters ("F U C K") are also whole words
	run, n := "", 0
	for _, t := range append(append([]string(nil), tokens...), "") {
		if len([]rune(t)) == 1 {
			run += t
			n++
			continue
		}
		if n >= 2 {
			c.words = append(c.words, run)
		}
		run, n = "", 0
	}
	// adjacent fragments: runs of short tokens, and any pair with a short member
	short := func(t string) bool { return len([]rune(t)) <= shortToken }
	run, n = "", 0
	for _, t := range append(append([]string(nil), tokens...), "") {
		if t != "" && short(t) {
			run += t
			n++
			continue
		}
		if n >= 2 {
			c.joins = append(c.joins, run)
		}
		run, n = "", 0
	}
	for i := 0; i+1 < len(tokens); i++ {
		if short(tokens[i]) || short(tokens[i+1]) {
			c.joins = append(c.joins, tokens[i]+tokens[i+1])
		}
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
		for _, suf := range suffixes {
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
	text = normalize(text)
	for _, leetMode := range []bool{false, true} {
		c := foldTokens(text, leetMode)
		for _, w := range c.words {
			if m.isProfaneWord(w) || m.containsProfanity(w) {
				return true
			}
		}
		for _, w := range c.joins {
			if m.containsProfanity(w) {
				return true
			}
		}
	}
	return false
}
