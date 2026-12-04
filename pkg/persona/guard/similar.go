package guard

import "strings"

// Trigram is the Jaccard similarity over the character trigrams of a and b,
// after lowercasing and collapsing runs of whitespace. Identical text scores
// 1; a text with no trigrams (fewer than three characters) scores 1 only when
// the normalised texts are equal, otherwise 0.
func Trigram(a, b string) float64 {
	na, nb := normalizeText(a), normalizeText(b)
	if na == nb {
		return 1
	}
	ta, tb := trigrams(na), trigrams(nb)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	inter := 0
	for g := range ta {
		if _, ok := tb[g]; ok {
			inter++
		}
	}
	union := len(ta) + len(tb) - inter
	return float64(inter) / float64(union)
}

func normalizeText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

func trigrams(s string) map[string]struct{} {
	r := []rune(s)
	out := make(map[string]struct{})
	for i := 0; i+3 <= len(r); i++ {
		out[string(r[i:i+3])] = struct{}{}
	}
	return out
}
