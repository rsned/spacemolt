// Package memory is the persona layer's fading event memory: a store of
// who did what to whom, kept as events with a kind, a grade and a time.
package memory

import (
	"strings"
	"time"
)

// Kind names one sort of remembered event.
type Kind string

// Event kinds.
const (
	TollPaid    Kind = "toll_paid"
	TollRefused Kind = "toll_refused"
	FiredOn     Kind = "fired_on"
	StoodGround Kind = "stood_ground"
	GangedUp    Kind = "ganged_up"
	Warned      Kind = "warned"
	Rescued     Kind = "rescued"
	ShipLost    Kind = "ship_lost"
)

// Grade says how deeply an event is remembered.
type Grade int

// Grades.
const (
	Regular Grade = iota
	Core
)

// Party id prefixes.
const (
	OutsidePrefix  = "player:"
	CreaturePrefix = "creature:"
	HazardPrefix   = "hazard:"
)

// IsOutside reports whether id is an outside player.
func IsOutside(id string) bool { return strings.HasPrefix(id, OutsidePrefix) }

// IsThing reports whether id is a danger of the world, not a person.
func IsThing(id string) bool {
	return strings.HasPrefix(id, CreaturePrefix) || strings.HasPrefix(id, HazardPrefix)
}

var kinds = []Kind{TollPaid, TollRefused, FiredOn, StoodGround, GangedUp, Warned, Rescued, ShipLost}

// GradeOf returns the grade of k; false if k is unknown.
func GradeOf(k Kind) (Grade, bool) {
	switch k {
	case TollPaid, TollRefused:
		return Regular, true
	case FiredOn, StoodGround, GangedUp, Warned, Rescued, ShipLost:
		return Core, true
	}
	return Regular, false
}

// Kinds returns every kind, in declaration order.
func Kinds() []Kind { return append([]Kind(nil), kinds...) }

// Event is one remembered happening between two parties.
type Event struct {
	ID, Encounter         string
	At                    time.Time
	Kind                  Kind
	Actor, Target         string // fleet pilot id, or OutsidePrefix + game player id
	ActorName, TargetName string // name at the time; set for outside parties
	SystemID, POIID       string
	Amount                int
	Staged                bool
	Source                string // "operator" | "stager" | "worker"
}
