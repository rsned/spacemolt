package memory

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
)

// StageWeights are the relative odds of the three staged outcomes.
type StageWeights struct{ Paid, Refused, RefusedFired float64 }

// DefaultStageWeights returns the standard odds: 0.7, 0.2, 0.1.
func DefaultStageWeights() StageWeights { return StageWeights{0.7, 0.2, 0.1} }

// StageOutcome returns the kinds of one staged encounter, chosen by a
// SHA-256 hash of "pirate|merchant|day" mapped onto the weights
// (normalised by their sum): {TollPaid}, {TollRefused}, or
// {TollRefused, FiredOn}. All-zero weights return nil.
func StageOutcome(pirate, merchant, day string, w StageWeights) []Kind {
	sum := w.Paid + w.Refused + w.RefusedFired
	if !(sum > 0) {
		return nil
	}
	h := sha256.Sum256([]byte(pirate + "|" + merchant + "|" + day))
	u := float64(binary.BigEndian.Uint64(h[:8])) / math.MaxUint64
	switch {
	case u < w.Paid/sum:
		return []Kind{TollPaid}
	case u < (w.Paid+w.Refused)/sum:
		return []Kind{TollRefused}
	}
	if w.RefusedFired > 0 {
		return []Kind{TollRefused, FiredOn}
	}
	// Rounding at the top edge with a zero last weight.
	if w.Refused > 0 {
		return []Kind{TollRefused}
	}
	return []Kind{TollPaid}
}

// StageRank orders the merchants a pirate may meet on day: the stager
// tries them in ascending rank, so who is picked is fixed by the hash and
// not by the merchants' ids. The hash is salted apart from StageOutcome's.
func StageRank(pirate, merchant, day string) uint64 {
	h := sha256.Sum256([]byte("order|" + pirate + "|" + merchant + "|" + day))
	return binary.BigEndian.Uint64(h[:8])
}
