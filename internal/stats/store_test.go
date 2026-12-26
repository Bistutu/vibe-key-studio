package stats

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestStoreUnboundedCountsAbove100AndPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage_stats.json")
	store := NewStore(path)

	base := time.Date(2026, 12, 26, 14, 15, 0, 0, time.Local)
	const total = 250
	const voice = 42
	for i := 0; i < total; i++ {
		store.RecordAction(i < voice, base)
	}

	snap := store.Snapshot(base)
	if snap.TodayDate != "2026-12-26" {
		t.Fatalf("expected TodayDate 2026-12-26, got %q", snap.TodayDate)
	}
	if snap.TodayTaps != total {
		t.Fatalf("expected TodayTaps %d (unbounded >100), got %d", total, snap.TodayTaps)
	}
	if snap.TodayVoice != voice {
		t.Fatalf("expected TodayVoice %d, got %d", voice, snap.TodayVoice)
	}
	if snap.TotalActions != total {
		t.Fatalf("expected TotalActions %d, got %d", total, snap.TotalActions)
	}
	if snap.HourlyActivity[14] != total {
		t.Fatalf("expected hour 14 count %d, got %d", total, snap.HourlyActivity[14])
	}

	if err := store.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat stats file failed: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected file mode 0600, got %o", mode)
	}

	reloaded := NewStore(path)
	snap2 := reloaded.Snapshot(base)
	if snap2 != snap {
		t.Fatalf("reloaded snapshot mismatch: got %+v, want %+v", snap2, snap)
	}
}

func TestStoreMidnightRolloverPreservesTotalActions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_stats.json")
	store := NewStore(path)

	day1 := time.Date(2026, 12, 26, 23, 59, 0, 0, time.Local)
	store.RecordAction(false, day1)
	store.RecordAction(true, day1)
	if err := store.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	// Same day: no rollover.
	if store.RolloverIfNeeded(day1.Add(30 * time.Second)) {
		t.Fatalf("did not expect rollover on same local date")
	}

	// Cross midnight into next day.
	day2 := time.Date(2026, 12, 27, 0, 1, 0, 0, time.Local)
	if !store.RolloverIfNeeded(day2) {
		t.Fatalf("expected RolloverIfNeeded to return true after midnight")
	}
	// Second check on same new day returns false.
	if store.RolloverIfNeeded(day2.Add(time.Minute)) {
		t.Fatalf("did not expect repeated rollover on day2")
	}

	snap := store.Snapshot(day2)
	if snap.TodayDate != "2026-12-27" {
		t.Fatalf("expected TodayDate 2026-12-27, got %q", snap.TodayDate)
	}
	if snap.TodayTaps != 0 || snap.TodayVoice != 0 {
		t.Fatalf("expected today counters zeroed after rollover, got taps=%d voice=%d", snap.TodayTaps, snap.TodayVoice)
	}
	if snap.TotalActions != 2 {
		t.Fatalf("expected TotalActions preserved at 2 after rollover, got %d", snap.TotalActions)
	}
	for h, count := range snap.HourlyActivity {
		if count != 0 {
			t.Fatalf("expected hourly[%d]==0 after rollover, got %d", h, count)
		}
	}

	// Recording on day2 starts today fresh while accumulating TotalActions.
	store.RecordAction(true, day2)
	snapAfter := store.Snapshot(day2)
	if snapAfter.TodayTaps != 1 || snapAfter.TodayVoice != 1 || snapAfter.TotalActions != 3 || snapAfter.HourlyActivity[0] != 1 {
		t.Fatalf("unexpected post-rollover counts: %+v", snapAfter)
	}
}

func TestStoreResetAndCorruptRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_stats.json")
	if err := os.WriteFile(path, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local)
	store := NewStore(path)
	store.RecordAction(true, now)
	store.RecordAction(false, now)

	if err := store.Reset(now); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	snap := store.Snapshot(now)
	if snap.TodayTaps != 0 || snap.TodayVoice != 0 || snap.TotalActions != 0 || snap.TodayDate != "2026-12-26" {
		t.Fatalf("expected zeroed stats after Reset, got %+v", snap)
	}

	reloaded := NewStore(path)
	snap2 := reloaded.Snapshot(now)
	if snap2.TotalActions != 0 || snap2.TodayTaps != 0 {
		t.Fatalf("expected persisted reset across reload, got %+v", snap2)
	}
}

func TestStoreDebouncedAutoSaveAndConcurrency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_stats.json")
	store := NewStore(path)
	store.debounce = 20 * time.Millisecond

	now := time.Date(2026, 12, 26, 9, 30, 0, 0, time.Local)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				store.RecordAction((id+i)%2 == 0, now)
				_ = store.Snapshot(now)
			}
		}(g)
	}
	wg.Wait()

	// Wait for debounced save to fire automatically, then verify via Flush & reload.
	time.Sleep(60 * time.Millisecond)
	if err := store.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	reloaded := NewStore(path)
	snap := reloaded.Snapshot(now)
	if snap.TotalActions != 200 || snap.TodayTaps != 200 || snap.TodayVoice != 100 || snap.HourlyActivity[9] != 200 {
		t.Fatalf("unexpected concurrent stats after reload: %+v", snap)
	}
}
