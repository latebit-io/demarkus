package firstcall

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
)

func records(t *testing.T) string {
	t.Helper()
	return filepath.Join(registrytest.SetupHome(t), ".demarkus", recordsRel)
}

func settleTurn(t *testing.T, session, turn string) bool {
	t.Helper()
	first, err := SettleTurn(Call{Session: session, Turn: turn})
	if err != nil {
		t.Fatalf("SettleTurn(%s, %s): %v", session, turn, err)
	}
	return first
}

func settleSession(t *testing.T, session string) bool {
	t.Helper()
	first, err := SettleSession(session)
	if err != nil {
		t.Fatalf("SettleSession(%s): %v", session, err)
	}
	return first
}

func settled(t *testing.T, session string) bool {
	t.Helper()
	done, err := Settled(session)
	if err != nil {
		t.Fatalf("Settled(%s): %v", session, err)
	}
	return done
}

func age(t *testing.T, dir, session string) {
	t.Helper()
	stale := time.Now().Add(-recordTTL - time.Hour)
	if err := os.Chtimes(filepath.Join(dir, session), stale, stale); err != nil {
		t.Fatal(err)
	}
}

func oneOf(t *testing.T, settle func() (bool, error)) {
	t.Helper()
	var wg sync.WaitGroup
	results := make([]bool, 8)
	for i := range results {
		wg.Go(func() {
			first, err := settle()
			if err != nil {
				t.Errorf("settle: %v", err)
			}
			results[i] = first
		})
	}
	wg.Wait()
	if n := len(slices.DeleteFunc(results, func(first bool) bool { return !first })); n != 1 {
		t.Fatalf("%d parallel calls were the first, want 1", n)
	}
}

func TestATurnSettlesOnce(t *testing.T) {
	records(t)
	if !settleTurn(t, "s1", "t1") || settleTurn(t, "s1", "t1") {
		t.Fatal("a turn's first call must be the only first")
	}
	if !settleTurn(t, "s1", "t2") || !settleTurn(t, "s2", "t1") {
		t.Fatal("another turn or session was settled by s1/t1")
	}
	if settleTurn(t, "s1", "t1") {
		t.Fatal("an interleaved turn reset an earlier one")
	}
}

func TestOnlyRecentTurnsAreKept(t *testing.T) {
	dir := records(t)
	for i := range turnsKept + 1 {
		settleTurn(t, "s1", fmt.Sprintf("t%d", i))
	}
	raw, err := os.ReadFile(filepath.Join(dir, "s1", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"turns":["t1","t2","t3","t4","t5","t6","t7","t8"]}`; strings.TrimSpace(string(raw)) != want {
		t.Fatalf("record = %s, want %s", raw, want)
	}
	if settleTurn(t, "s1", "t8") || !settleTurn(t, "s1", "t0") {
		t.Fatal("want a kept turn settled and the evicted one new")
	}
}

func TestASessionSettlesOnce(t *testing.T) {
	records(t)
	if settled(t, "s1") {
		t.Fatal("a new session is settled")
	}
	if !settleSession(t, "s1") || settleSession(t, "s1") || !settled(t, "s1") {
		t.Fatal("a session's first call must be the only first and settle it")
	}
	if settled(t, "s2") {
		t.Fatal("another session was settled by s1")
	}
}

func TestSessionAndTurnsKeepTheirOwnState(t *testing.T) {
	records(t)
	settleTurn(t, "s1", "t1")
	if settled(t, "s1") || !settleSession(t, "s1") {
		t.Fatal("a settled turn settled its session")
	}
	if !settleTurn(t, "s1", "t2") || settleTurn(t, "s1", "t1") {
		t.Fatal("settling the session changed its turns")
	}
}

func TestUnusableIDsAreErrors(t *testing.T) {
	records(t)
	for _, c := range []Call{{}, {Session: "s1"}, {Turn: "t1"}, {Session: "../s", Turn: "t1"}, {Session: "s1", Turn: "a/b"}} {
		if first, err := SettleTurn(c); first || err == nil {
			t.Errorf("SettleTurn(%+v) = %v, %v; want false and an error", c, first, err)
		}
	}
	for _, session := range []string{"", "../s", "a/b"} {
		if first, err := SettleSession(session); first || err == nil {
			t.Errorf("SettleSession(%q) = %v, %v; want false and an error", session, first, err)
		}
		if done, err := Settled(session); done || err == nil {
			t.Errorf("Settled(%q) = %v, %v; want false and an error", session, done, err)
		}
	}
}

func TestUnwritableRecordIsAnError(t *testing.T) {
	dir := records(t)
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if first, err := SettleTurn(Call{Session: "s1", Turn: "t1"}); first || err == nil {
		t.Fatalf("SettleTurn = %v, %v; want false and an error", first, err)
	}
}

func TestCorruptRecordIsAnError(t *testing.T) {
	dir := records(t)
	if err := os.MkdirAll(filepath.Join(dir, "s1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "s1", "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if first, err := SettleTurn(Call{Session: "s1", Turn: "t1"}); first || err == nil {
		t.Errorf("SettleTurn = %v, %v; want false and an error", first, err)
	}
	if first, err := SettleSession("s1"); first || err == nil {
		t.Errorf("SettleSession = %v, %v; want false and an error", first, err)
	}
	if done, err := Settled("s1"); done || err == nil {
		t.Errorf("Settled = %v, %v; want false and an error", done, err)
	}
}

func TestParallelCallsSettleOnce(t *testing.T) {
	records(t)
	oneOf(t, func() (bool, error) { return SettleTurn(Call{Session: "s1", Turn: "t1"}) })
	oneOf(t, func() (bool, error) { return SettleSession("s2") })
}

func TestNewSessionPrunesOldRecords(t *testing.T) {
	dir := records(t)
	settleTurn(t, "old", "t1")
	settleTurn(t, "recent", "t1")
	age(t, dir, "old")
	settleTurn(t, "new", "t1")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	left := make([]string, 0, len(entries))
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if want := []string{"new", "recent"}; !slices.Equal(left, want) {
		t.Fatalf("sessions left after a new one = %v, want %v", left, want)
	}
}

func TestASessionInUseOutlastsTheTTL(t *testing.T) {
	for name, use := range map[string]func(t *testing.T){
		"a new turn":            func(t *testing.T) { settleTurn(t, "long", "t2") },
		"a settled turn again":  func(t *testing.T) { settleTurn(t, "long", "t1") },
		"a settled check":       func(t *testing.T) { settled(t, "long") },
		"a settled session try": func(t *testing.T) { settleSession(t, "long") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := records(t)
			settleTurn(t, "long", "t1")
			settleSession(t, "long")
			age(t, dir, "long")
			use(t)
			settleSession(t, "new")
			if !settled(t, "long") || settleTurn(t, "long", "t1") {
				t.Fatal("a session used after going stale lost its record to the prune")
			}
			info, err := os.Stat(filepath.Join(dir, "long"))
			if err != nil || time.Since(info.ModTime()) > recordFresh {
				t.Fatalf("record directory not refreshed: %v, %v", info, err)
			}
		})
	}
}

func TestAnUnusedSessionIsPruned(t *testing.T) {
	dir := records(t)
	settleSession(t, "gone")
	age(t, dir, "gone")
	settleSession(t, "new")
	if settled(t, "gone") {
		t.Fatal("a record nobody used for the TTL was kept")
	}
}
