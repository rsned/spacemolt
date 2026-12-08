package guard

import (
	"regexp"
	"strconv"
	"strings"
)

// A model asked for a line in character invents prices, spreads and counts
// ("roughly forty percent over the ask"). On public chat that is a pilot
// quoting false market numbers, so a line may only quote a figure its own
// prompt contains.

// figureFloor is the smallest spelled-out number treated as a figure: below
// it, number words are ordinary speech ("two of us", "one small crowd").
const figureFloor = 13

var (
	reDigits  = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)
	reWord    = regexp.MustCompile(`[a-z]+`)
	rePercent = regexp.MustCompile(`(?i)%|\bper\s?cent\b`)
)

var numberUnits = map[string]int{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7,
	"eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13,
	"fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18,
	"nineteen": 19, "twenty": 20, "thirty": 30, "forty": 40, "fifty": 50,
	"sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

var numberScales = map[string]int{"hundred": 100, "thousand": 1000, "million": 1000000, "billion": 1000000000}

// spelledNumber is one run of number words and the value it spells.
type spelledNumber struct {
	words string
	value int
}

// spelledNumbers finds the runs of number words in text ("ninety-two",
// "three hundred") and their values.
func spelledNumbers(text string) []spelledNumber {
	var out []spelledNumber
	var run []string
	total, cur := 0, 0
	flush := func() {
		if len(run) > 0 {
			out = append(out, spelledNumber{strings.Join(run, " "), total + cur})
		}
		run, total, cur = nil, 0, 0
	}
	for _, w := range reWord.FindAllString(strings.ToLower(text), -1) {
		if v, ok := numberUnits[w]; ok {
			cur += v
			run = append(run, w)
			continue
		}
		if s, ok := numberScales[w]; ok {
			cur = max(cur, 1) * s
			if s >= 1000 {
				total, cur = total+cur, 0
			}
			run = append(run, w)
			continue
		}
		flush()
	}
	flush()
	return out
}

// digitFigures is every number written in digits, with thousands commas
// and a trailing ".0" form left as written apart from the commas.
func digitFigures(text string) []string {
	var out []string
	for _, m := range reDigits.FindAllString(text, -1) {
		out = append(out, strings.TrimRight(strings.ReplaceAll(m, ",", ""), "."))
	}
	return out
}

// unsourcedFigure returns the first figure in text that source does not
// contain, or "". Digits always count; spelled-out numbers count from
// figureFloor up; a percentage needs a percentage in the source.
func unsourcedFigure(text, source string) string {
	known := map[string]bool{}
	for _, d := range digitFigures(source) {
		known[d] = true
	}
	for _, n := range spelledNumbers(source) {
		known[strconv.Itoa(n.value)] = true
	}
	for _, d := range digitFigures(text) {
		if !known[d] {
			return d
		}
	}
	for _, n := range spelledNumbers(text) {
		if n.value >= figureFloor && !known[strconv.Itoa(n.value)] {
			return n.words
		}
	}
	if m := rePercent.FindString(text); m != "" && !rePercent.MatchString(source) {
		return m
	}
	return ""
}
