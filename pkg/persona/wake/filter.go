package wake

import (
	"regexp"
	"strings"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/persona/fleetid"
)

// FilterConfig holds the case-insensitive substring patterns for NPC sender
// names and advertisement content.
type FilterConfig struct {
	NPCSenderPatterns []string
	AdPatterns        []string
}

// Keep reports whether m is worth considering for a reply by the pilot, with
// the reason it was kept ("outside") or dropped. Ownership is decided by
// SenderID, never by sender name.
func Keep(m mbox.Message, pilotPlayerID, _ string, id *fleetid.Identity, cfg FilterConfig) (keep bool, reason string) {
	switch {
	case pilotPlayerID != "" && m.SenderID == pilotPlayerID:
		return false, "self"
	case id != nil && id.IsOwn(m.SenderID):
		return false, "own"
	case m.EmpireOfficial:
		return false, "alert"
	}
	switch strings.ToLower(m.Channel) {
	case "private", "admin", "support":
		return false, "alert"
	}
	if containsAny(m.Sender, cfg.NPCSenderPatterns) {
		return false, "npc"
	}
	if containsAny(m.Content, cfg.AdPatterns) {
		return false, "ad"
	}
	return true, "outside"
}

func containsAny(s string, patterns []string) bool {
	s = strings.ToLower(s)
	for _, p := range patterns {
		if p != "" && strings.Contains(s, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

// Addresses reports whether content mentions the pilot by name or any alias,
// case-insensitively and as a whole word.
func Addresses(content, pilotName string, aka []string) bool {
	for _, n := range append([]string{pilotName}, aka...) {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		re, err := regexp.Compile(`(?i)(?:^|[^\pL\pN_])` + regexp.QuoteMeta(n) + `(?:$|[^\pL\pN_])`)
		if err == nil && re.MatchString(content) {
			return true
		}
	}
	return false
}
