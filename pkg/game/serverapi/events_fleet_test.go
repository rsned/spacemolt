package serverapi

import "testing"

func TestFleetEventSummaryNamesOnlyWhatWasSent(t *testing.T) {
	left := FleetEvent{Action: "fleet_member_left", PlayerID: "p1", PlayerName: "Daniel Reyes"}
	if got, want := left.Summary(), "fleet_member_left · player Daniel Reyes p1"; got != want {
		t.Errorf("member left: got %q, want %q", got, want)
	}
	invite := FleetEvent{Action: "fleet_invite", FleetID: "f1", LeaderID: "l1", LeaderName: "Art", Message: "Art invited you."}
	if got, want := invite.Summary(), "fleet_invite · Art invited you. · fleet f1 · leader Art l1"; got != want {
		t.Errorf("invite: got %q, want %q", got, want)
	}
}
