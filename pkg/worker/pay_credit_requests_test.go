package worker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/creditreq"
	"github.com/rsned/spacemolt/pkg/game"
)

type fakeGifts struct {
	payloads []map[string]any
	err      error
	after    func() // runs after a successful send
}

func (f *fakeGifts) SendGift(_ context.Context, p map[string]any) error {
	if f.after != nil && f.err == nil {
		defer f.after()
	}
	if f.err != nil {
		return f.err
	}
	f.payloads = append(f.payloads, p)
	return nil
}

var payNow = time.Date(2026, 11, 9, 15, 0, 0, 0, time.UTC)

type payEnv struct {
	d     PayDeps
	gifts *fakeGifts
	dir   string
}

func newPayEnv(t *testing.T) *payEnv {
	t.Helper()
	dir := t.TempDir()
	g := &fakeGifts{}
	return &payEnv{gifts: g, dir: dir, d: PayDeps{
		Queue:      creditreq.NewQueue(filepath.Join(dir, "q", "queue.json")),
		History:    creditreq.NewHistory(filepath.Join(dir, "h", "hist.jsonl")),
		Sender:     g,
		OwnCredits: func() float64 { return 2_000_000 },
		Usernames:  func(id string) string { return map[string]string{"a": "Josephus Miller", "b": "Bea", "c": "Cy"}[id] },
		Now:        func() time.Time { return payNow },
	}}
}

func (e *payEnv) file(t *testing.T, id string, at time.Time) {
	t.Helper()
	if _, err := e.d.Queue.File(creditreq.Record{AgentID: id, RequestedAt: at}); err != nil {
		t.Fatal(err)
	}
}

func (e *payEnv) record(t *testing.T, id string) (creditreq.Record, bool) {
	t.Helper()
	recs, err := e.d.Queue.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.AgentID == id {
			return r, true
		}
	}
	return creditreq.Record{}, false
}

func (e *payEnv) history(t *testing.T) []creditreq.Entry {
	t.Helper()
	es, err := e.d.History.Since(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func countEvents(es []creditreq.Entry, ev string) int {
	n := 0
	for _, e := range es {
		if e.Event == ev {
			n++
		}
	}
	return n
}

func TestPay_PaysPending(t *testing.T) {
	e := newPayEnv(t)
	e.file(t, "a", payNow.Add(-time.Minute))
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 1 || held != 0 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
	if len(e.gifts.payloads) != 1 || e.gifts.payloads[0]["recipient"] != "Josephus Miller" || e.gifts.payloads[0]["credits"] != creditGiftAmount {
		t.Fatalf("payloads = %v", e.gifts.payloads)
	}
	if _, ok := e.record(t, "a"); ok {
		t.Fatal("record not removed")
	}
	es := e.history(t)
	if len(es) != 1 || es[0].Event != creditreq.EventPaid || es[0].Amount != creditGiftAmount {
		t.Fatalf("history = %+v", es)
	}
}

func TestPay_24hRuleHolds(t *testing.T) {
	e := newPayEnv(t)
	e.file(t, "a", payNow.Add(-time.Minute))
	_ = e.d.History.Append(creditreq.Entry{At: payNow.Add(-2 * time.Hour), AgentID: "a", Event: creditreq.EventPaid, Amount: 20000})
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 0 || held != 1 || len(e.gifts.payloads) != 0 {
		t.Fatalf("paid=%d held=%d gifts=%d err=%v", paid, held, len(e.gifts.payloads), err)
	}
	r, _ := e.record(t, "a")
	if r.Status != creditreq.StatusHeld || r.HeldReason != "paid 2026-11-09T13:00:00Z already" {
		t.Fatalf("record = %+v", r)
	}
	if countEvents(e.history(t), creditreq.EventHeld) != 1 {
		t.Fatal("no held entry")
	}
}

func TestPay_DailyCapHolds(t *testing.T) {
	e := newPayEnv(t)
	e.file(t, "a", payNow.Add(-time.Minute))
	for range 50 {
		_ = e.d.History.Append(creditreq.Entry{At: payNow.Add(-10 * time.Hour), AgentID: "x", Event: creditreq.EventPaid, Amount: 20000})
	}
	_, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || held != 1 || len(e.gifts.payloads) != 0 {
		t.Fatalf("held=%d gifts=%d err=%v", held, len(e.gifts.payloads), err)
	}
	if r, _ := e.record(t, "a"); r.HeldReason != "daily cap" {
		t.Fatalf("reason = %q", r.HeldReason)
	}
}

func TestPay_LowBankerPaysNothing(t *testing.T) {
	e := newPayEnv(t)
	e.d.OwnCredits = func() float64 { return 900_000 }
	e.file(t, "a", payNow.Add(-time.Minute))
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 0 || held != 0 || len(e.gifts.payloads) != 0 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
	if r, ok := e.record(t, "a"); !ok || r.Status != creditreq.StatusPending {
		t.Fatalf("record = %+v ok=%v", r, ok)
	}
}

func TestPay_UnknownUsernameHolds(t *testing.T) {
	e := newPayEnv(t)
	e.file(t, "zzz", payNow.Add(-time.Minute))
	_, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || held != 1 {
		t.Fatalf("held=%d err=%v", held, err)
	}
	if r, _ := e.record(t, "zzz"); r.HeldReason != "no username" {
		t.Fatalf("reason = %q", r.HeldReason)
	}
	e.d.Usernames = nil
	e.file(t, "a", payNow)
	if _, held, _ = PayCreditRequests(t.Context(), e.d); held != 1 {
		t.Fatalf("nil Usernames: held=%d", held)
	}
}

func TestPay_ThreeSendFailuresHold(t *testing.T) {
	e := newPayEnv(t)
	e.gifts.err = &game.ServerError{Code: "boom", Message: "boom"}
	e.file(t, "a", payNow.Add(-time.Minute))
	for i := range 3 {
		_, held, err := PayCreditRequests(t.Context(), e.d)
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 && held != 0 {
			t.Fatalf("run %d held=%d", i, held)
		}
	}
	r, _ := e.record(t, "a")
	if r.Status != creditreq.StatusHeld || r.Attempts != 3 || r.HeldReason != "send failed: boom" {
		t.Fatalf("record = %+v", r)
	}
	es := e.history(t)
	if countEvents(es, creditreq.EventSendFailed) != 3 || countEvents(es, creditreq.EventHeld) != 1 {
		t.Fatalf("history = %+v", es)
	}
}

func TestPay_HistoryBeforeTransition(t *testing.T) {
	e := newPayEnv(t)
	e.file(t, "a", payNow.Add(-time.Minute))
	qdir := filepath.Join(e.dir, "q")
	if err := os.Chmod(qdir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(qdir, 0o755) })
	if _, err := os.Create(filepath.Join(qdir, "probe")); err == nil {
		t.Skip("directory permissions not enforced (root?)")
	}
	if _, _, err := PayCreditRequests(t.Context(), e.d); err == nil {
		t.Fatal("expected Remove failure")
	}
	if len(e.gifts.payloads) != 1 {
		t.Fatalf("gifts after run 1 = %d", len(e.gifts.payloads))
	}
	_, _, _ = PayCreditRequests(t.Context(), e.d)
	if len(e.gifts.payloads) != 1 {
		t.Fatalf("second run gifted again: %d", len(e.gifts.payloads))
	}
}

func TestPay_OldestFirst(t *testing.T) {
	e := newPayEnv(t)
	e.file(t, "b", payNow.Add(-time.Minute))
	e.file(t, "a", payNow.Add(-time.Hour))
	e.file(t, "c", payNow.Add(-time.Second))
	if _, _, err := PayCreditRequests(t.Context(), e.d); err != nil {
		t.Fatal(err)
	}
	var got []any
	for _, p := range e.gifts.payloads {
		got = append(got, p["recipient"])
	}
	if len(got) != 3 || got[0] != "Josephus Miller" || got[1] != "Bea" || got[2] != "Cy" {
		t.Fatalf("order = %v", got)
	}
}

func TestPay_HistoryAppendFailureHoldsAndStops(t *testing.T) {
	e := newPayEnv(t)
	var out bytes.Buffer
	e.d.Out = &out
	hdir := filepath.Join(e.dir, "h")
	if err := os.MkdirAll(hdir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Once the first gift is out, make the history unwritable.
	e.gifts.after = func() { _ = os.Chmod(hdir, 0o555) }
	t.Cleanup(func() { _ = os.Chmod(hdir, 0o755) })
	skipIfPermsNotEnforced(t, hdir)
	e.file(t, "a", payNow.Add(-time.Hour))
	e.file(t, "b", payNow.Add(-time.Minute))

	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err == nil {
		t.Fatal("expected the history error")
	}
	if paid != 1 || held != 1 || len(e.gifts.payloads) != 1 {
		t.Fatalf("paid=%d held=%d gifts=%d", paid, held, len(e.gifts.payloads))
	}
	a, _ := e.record(t, "a")
	if a.Status != creditreq.StatusHeld || a.Amount != creditGiftAmount || a.PaidAt.IsZero() || !strings.Contains(a.HeldReason, "history write failed") {
		t.Fatalf("record a = %+v", a)
	}
	if b, _ := e.record(t, "b"); b.Status != creditreq.StatusPending {
		t.Fatalf("record b = %+v", b)
	}
	if !strings.Contains(out.String(), "Josephus Miller") {
		t.Fatalf("log lacks username: %q", out.String())
	}
	// Re-run (history still broken): the unrecorded payment halts the run, so
	// b is not gifted either, and the halt is logged once.
	out.Reset()
	rp, rh, rerr := PayCreditRequests(t.Context(), e.d)
	if !errors.Is(rerr, ErrPayHalted) || rp != 0 || rh != 0 || len(e.gifts.payloads) != 1 {
		t.Fatalf("re-run paid=%d held=%d err=%v gifts=%d", rp, rh, rerr, len(e.gifts.payloads))
	}
	if n := strings.Count(out.String(), "halted"); n != 1 {
		t.Fatalf("halt lines = %d: %q", n, out.String())
	}
}

// skipIfPermsNotEnforced skips when a 0555 dir is still writable (root).
func skipIfPermsNotEnforced(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755) //nolint:errcheck
	if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		t.Skip("directory permissions not enforced (root?)")
	}
}

func TestPay_FloorCountsThisRunsGifts(t *testing.T) {
	e := newPayEnv(t)
	var out bytes.Buffer
	e.d.Out = &out
	e.d.OwnCredits = func() float64 { return 1_010_000 }
	e.file(t, "a", payNow.Add(-time.Hour))
	e.file(t, "b", payNow.Add(-time.Minute))
	paid, _, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 1 || len(e.gifts.payloads) != 1 {
		t.Fatalf("paid=%d gifts=%d err=%v", paid, len(e.gifts.payloads), err)
	}
	if r, _ := e.record(t, "b"); r.Status != creditreq.StatusPending {
		t.Fatalf("b = %+v", r)
	}
	if n := strings.Count(out.String(), "floor"); n != 1 {
		t.Fatalf("floor lines = %d: %q", n, out.String())
	}
}

func TestPay_DailyCapAcrossOneRun(t *testing.T) {
	e := newPayEnv(t)
	// One payment short of the cap: a fits, b does not.
	for range creditDailyCap/creditGiftAmount - 1 {
		_ = e.d.History.Append(creditreq.Entry{At: payNow.Add(-5 * time.Hour), AgentID: "x", Event: creditreq.EventPaid, Amount: creditGiftAmount})
	}
	e.file(t, "a", payNow.Add(-time.Hour))
	e.file(t, "b", payNow.Add(-time.Minute))
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 1 || held != 1 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
	if r, _ := e.record(t, "b"); r.HeldReason != "daily cap" {
		t.Fatalf("b = %+v", r)
	}
}

func TestPay_CapResetsAtUTCMidnight(t *testing.T) {
	e := newPayEnv(t)
	e.d.Now = func() time.Time { return time.Date(2026, 11, 10, 0, 10, 0, 0, time.UTC) }
	for range 50 {
		_ = e.d.History.Append(creditreq.Entry{At: time.Date(2026, 11, 9, 23, 50, 0, 0, time.UTC), AgentID: "x", Event: creditreq.EventPaid, Amount: 20000})
	}
	e.file(t, "a", payNow)
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 1 || held != 0 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
}

func TestPay_LowBalanceLogsOnce(t *testing.T) {
	e := newPayEnv(t)
	var out bytes.Buffer
	e.d.Out = &out
	e.d.OwnCredits = func() float64 { return 900_000 }
	for _, id := range []string{"a", "b", "c"} {
		e.file(t, id, payNow.Add(-time.Minute))
	}
	if _, _, err := PayCreditRequests(t.Context(), e.d); err != nil {
		t.Fatal(err)
	}
	recs, _ := e.d.Queue.List()
	if len(e.gifts.payloads) != 0 || len(recs) != 3 {
		t.Fatalf("gifts=%d recs=%d", len(e.gifts.payloads), len(recs))
	}
	for _, r := range recs {
		if r.Status != creditreq.StatusPending {
			t.Fatalf("record %+v", r)
		}
	}
	if n := strings.Count(out.String(), "floor"); n != 1 {
		t.Fatalf("floor lines = %d", n)
	}
}

func TestPay_DoubleFaultLatches(t *testing.T) {
	e := newPayEnv(t)
	hdir, qdir := filepath.Join(e.dir, "h"), filepath.Join(e.dir, "q")
	e.d.HaltPath = filepath.Join(e.dir, "halt")
	e.file(t, "a", payNow.Add(-time.Hour))
	if err := os.MkdirAll(hdir, 0o755); err != nil {
		t.Fatal(err)
	}
	skipIfPermsNotEnforced(t, hdir)
	e.gifts.after = func() { _ = os.Chmod(hdir, 0o555); _ = os.Chmod(qdir, 0o555) }
	t.Cleanup(func() { _ = os.Chmod(hdir, 0o755); _ = os.Chmod(qdir, 0o755) })

	_, _, err := PayCreditRequests(t.Context(), e.d)
	if !errors.Is(err, ErrPaymentUnrecorded) {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(e.d.HaltPath); serr != nil {
		t.Fatalf("halt file: %v", serr)
	}
	_ = os.Chmod(qdir, 0o755) // queue back, history still broken
	e.file(t, "b", payNow)
	var out bytes.Buffer
	e.d.Out = &out
	p, h, err := PayCreditRequests(t.Context(), e.d)
	if !errors.Is(err, ErrPayHalted) || p != 0 || h != 0 || len(e.gifts.payloads) != 1 {
		t.Fatalf("second run p=%d h=%d err=%v gifts=%d", p, h, err, len(e.gifts.payloads))
	}
	if strings.Count(out.String(), "reconcile and delete it") != 1 {
		t.Fatalf("log = %q", out.String())
	}
}

func TestPay_HaltFileStopsRun(t *testing.T) {
	e := newPayEnv(t)
	e.d.HaltPath = filepath.Join(e.dir, "halt")
	if err := os.WriteFile(e.d.HaltPath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.file(t, "a", payNow)
	_, _, err := PayCreditRequests(t.Context(), e.d)
	if !errors.Is(err, ErrPayHalted) || len(e.gifts.payloads) != 0 {
		t.Fatalf("err=%v gifts=%d", err, len(e.gifts.payloads))
	}
}

func TestPay_TimeoutHoldsNotRetried(t *testing.T) {
	e := newPayEnv(t)
	e.gifts.err = errors.New("timeout waiting for send_gift (request_id=1)")
	e.file(t, "a", payNow.Add(-time.Hour))
	e.file(t, "b", payNow.Add(-time.Minute))
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err == nil || paid != 0 || held != 1 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
	a, _ := e.record(t, "a")
	if a.Status != creditreq.StatusHeld || !strings.HasPrefix(a.HeldReason, "send outcome unknown: ") {
		t.Fatalf("a = %+v", a)
	}
	if b, _ := e.record(t, "b"); b.Status != creditreq.StatusPending {
		t.Fatalf("run did not stop: b = %+v", b)
	}
	if countEvents(e.history(t), creditreq.EventHeld) != 1 {
		t.Fatal("no held entry")
	}
	e.gifts.err = nil
	if _, _, err := PayCreditRequests(t.Context(), e.d); err != nil {
		t.Fatal(err)
	}
	for _, p := range e.gifts.payloads {
		if p["recipient"] == "Josephus Miller" {
			t.Fatalf("a was gifted after an unknown outcome: %v", e.gifts.payloads)
		}
	}
}

func TestPay_ServerRefusalRetries(t *testing.T) {
	e := newPayEnv(t)
	e.gifts.err = &game.ServerError{Code: "insufficient_credits", Message: "no"}
	e.file(t, "a", payNow.Add(-time.Hour))
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 0 || held != 0 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
	if a, _ := e.record(t, "a"); a.Status != creditreq.StatusPending || a.Attempts != 1 {
		t.Fatalf("a = %+v", a)
	}
}

// A "paid … already" hold is dropped once its 24 h window passes, so the
// agent can file afresh; it is not paid from the stale record. A hold still
// inside the window, and any other hold, stay.
func TestPay_ReleasesExpiredPaidHolds(t *testing.T) {
	e := newPayEnv(t)
	for _, id := range []string{"a", "b", "c"} {
		e.file(t, id, payNow.Add(-30*time.Hour))
	}
	hold := func(id, reason string) {
		if _, err := e.d.Queue.Update(id, func(r *creditreq.Record) { r.Status, r.HeldReason = creditreq.StatusHeld, reason }); err != nil {
			t.Fatal(err)
		}
	}
	hold("a", "paid "+payNow.Add(-25*time.Hour).Format(time.RFC3339)+" already") // window passed
	hold("b", "paid "+payNow.Add(-2*time.Hour).Format(time.RFC3339)+" already")  // still inside
	hold("c", "daily cap")

	paid, _, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 0 || len(e.gifts.payloads) != 0 {
		t.Fatalf("paid=%d gifts=%d err=%v; a released hold must not be paid", paid, len(e.gifts.payloads), err)
	}
	if _, ok := e.record(t, "a"); ok {
		t.Error("expired hold a was not released")
	}
	if _, ok := e.record(t, "b"); !ok {
		t.Error("hold b inside its window was released")
	}
	if _, ok := e.record(t, "c"); ok {
		t.Error("daily-cap hold c from before today's UTC midnight was not released")
	}
	if countEvents(e.history(t), creditreq.EventReleased) != 2 {
		t.Error("want two released history entries")
	}
}

// A "daily cap" hold is for that UTC day's cap only. Once the day turns over it
// is released (dropped, so a still-broke agent files afresh); a hold placed
// since today's midnight stays. Before this, a daily-cap hold was terminal:
// 46 agents sat held from 2026-11-13 and trucker-108 stranded broke for a week.
func TestPay_ReleasesDailyCapHoldsAfterMidnight(t *testing.T) {
	e := newPayEnv(t)
	midnight := time.Date(payNow.Year(), payNow.Month(), payNow.Day(), 0, 0, 0, 0, time.UTC)
	for _, id := range []string{"a", "b", "c"} {
		e.file(t, id, midnight.Add(-20*time.Hour))
		if _, err := e.d.Queue.Update(id, func(r *creditreq.Record) { r.Status, r.HeldReason = creditreq.StatusHeld, "daily cap" }); err != nil {
			t.Fatal(err)
		}
	}
	held := func(id string, at time.Time) {
		if err := e.d.History.Append(creditreq.Entry{At: at, AgentID: id, Event: creditreq.EventHeld, Detail: "daily cap"}); err != nil {
			t.Fatal(err)
		}
	}
	held("a", midnight.Add(-19*time.Hour)) // yesterday: release
	held("b", midnight.Add(2*time.Hour))   // today: keep
	// c has no held entry at all (hold predates the history): release

	paid, _, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 0 || len(e.gifts.payloads) != 0 {
		t.Fatalf("paid=%d gifts=%d err=%v; a released hold must not be paid", paid, len(e.gifts.payloads), err)
	}
	if _, ok := e.record(t, "a"); ok {
		t.Error("yesterday's daily-cap hold a was not released")
	}
	if r, ok := e.record(t, "b"); !ok || r.HeldReason != "daily cap" {
		t.Errorf("today's daily-cap hold b = %+v, %v; want kept", r, ok)
	}
	if _, ok := e.record(t, "c"); ok {
		t.Error("daily-cap hold c with no held entry was not released")
	}
	if n := countEvents(e.history(t), creditreq.EventReleased); n != 2 {
		t.Errorf("released entries = %d, want 2", n)
	}
}

// A hauler is paid creditHaulerAmount; any other role the standard amount.
// The daily cap counts the larger payment.
func TestPay_HaulerGetsMore(t *testing.T) {
	e := newPayEnv(t)
	for id, role := range map[string]string{"a": "hauler", "b": "missionrunner"} {
		if _, err := e.d.Queue.File(creditreq.Record{AgentID: id, Role: role, RequestedAt: payNow.Add(-time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := PayCreditRequests(t.Context(), e.d); err != nil {
		t.Fatal(err)
	}
	got := map[any]any{}
	for _, p := range e.gifts.payloads {
		got[p["recipient"]] = p["credits"]
	}
	if got["Josephus Miller"] != creditHaulerAmount || got["Bea"] != creditGiftAmount {
		t.Fatalf("payments = %v, want hauler %d and other %d", got, creditHaulerAmount, creditGiftAmount)
	}
	if total := creditreq.TotalPaidSince(e.history(t), time.Time{}); total != creditHaulerAmount+creditGiftAmount {
		t.Fatalf("history total = %d", total)
	}
}

// An assist is topped up to assistCreditFloor from the balance it filed with.
func TestPay_AssistToppedUpToFloor(t *testing.T) {
	e := newPayEnv(t)
	if _, err := e.d.Queue.File(creditreq.Record{AgentID: "a", Role: "assist", Credits: 12430, RequestedAt: payNow.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PayCreditRequests(t.Context(), e.d); err != nil {
		t.Fatal(err)
	}
	if len(e.gifts.payloads) != 1 || e.gifts.payloads[0]["credits"] != assistCreditFloor-12430 {
		t.Fatalf("payments = %+v, want one of %d", e.gifts.payloads, assistCreditFloor-12430)
	}
}

// An operator override pays its own amount even inside the 24h window.
func TestPay_OperatorOverride(t *testing.T) {
	e := newPayEnv(t)
	_ = e.d.History.Append(creditreq.Entry{At: payNow.Add(-2 * time.Hour), AgentID: "a", Event: creditreq.EventPaid, Amount: creditGiftAmount})
	if _, err := e.d.Queue.File(creditreq.Record{AgentID: "a", Role: "miner", Override: true, Amount: 25000, RequestedAt: payNow.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 1 || held != 0 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
	if e.gifts.payloads[0]["credits"] != 25000 {
		t.Fatalf("payment = %v, want 25000", e.gifts.payloads[0]["credits"])
	}
}

func TestCreditThresholdFor(t *testing.T) {
	if creditThresholdFor("assist") != assistCreditFloor || creditThresholdFor("miner") != creditRequestThreshold {
		t.Fatal("assist must file below its floor; others below the standard threshold")
	}
}

// Haul top-ups paused (operator 12-15): while the pause file exists a hauler's
// capital request ("haul: broke ...") stays pending, unpaid; a hauler's fuel
// request and everyone else's are still paid. Removing the file pays it.
func TestPay_PauseHaulersSkipsCapitalRequests(t *testing.T) {
	e := newPayEnv(t)
	e.d.PauseHaulersPath = filepath.Join(e.dir, "pause-haulers")
	if err := os.WriteFile(e.d.PauseHaulersPath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := func(id, role, reason string) {
		t.Helper()
		if _, err := e.d.Queue.File(creditreq.Record{AgentID: id, Role: role, Reason: reason, RequestedAt: payNow.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	file("a", "hauler", "haul: broke (727 credits), cannot fund a buy")
	file("b", "hauler", "no_fuel_source: No fuel cells in cargo and insufficient credits")
	file("c", "miner", "no_fuel_source: No fuel cells in cargo")
	paid, held, err := PayCreditRequests(t.Context(), e.d)
	if err != nil || paid != 2 || held != 0 {
		t.Fatalf("paid=%d held=%d err=%v", paid, held, err)
	}
	if r, ok := e.record(t, "a"); !ok || r.Status != creditreq.StatusPending {
		t.Fatalf("hauler capital request = %+v ok=%v, want pending", r, ok)
	}
	if err = os.Remove(e.d.PauseHaulersPath); err != nil {
		t.Fatal(err)
	}
	if paid, _, err = PayCreditRequests(t.Context(), e.d); err != nil || paid != 1 {
		t.Fatalf("after unpause paid=%d err=%v", paid, err)
	}
}
