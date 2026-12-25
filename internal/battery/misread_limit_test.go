package battery

import (
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
)

// keptMemory is the bound for all that a recording keeps after its last sample.
const keptMemory = 4 << 20

// tape is a native recording of n displayed charges. The counters have a sample beside each charge that counted
// selects, and the input rises by step kWh per charge.
func tape(n int, charge func(i int) float64, counted func(i int) bool, step float64) string {
	w := brctest.Header(brcVersion, "", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)).
		Channel(1, display, 14).Channel(2, charged, 60).Channel(3, discharged, 60)
	for i := range n {
		at := float64(i) / 10
		w = w.Sample(at, 1, charge(i))
		if counted(i) {
			w = w.Sample(at, 2, 2000+step*float64(i)).Sample(at, 3, -3000)
		}
	}
	return string(w)
}

func unmetered(int) bool { return false }
func metered(int) bool   { return true }

func flicker(i int) float64 { return float64(i % 2 * 100) }

// apartBy3 has a jump at every third reading, so no two jumps are adjacent.
func apartBy3(i int) float64 {
	if i%3 == 1 {
		return 5
	}
	return 40
}

func liveHeap() int {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int(m.HeapAlloc)
}

func TestSuspectsHaveBoundedMemory(t *testing.T) {
	for name, c := range map[string]struct {
		n       int
		charge  func(int) float64
		counted func(int) bool
		step    float64
	}{
		"alternating without counters": {maxSamples, flicker, unmetered, 0},
		"alternating with counters":    {maxSamples / 3, flicker, metered, 0},
		"never decided":                {maxSamples / 10, apartBy3, unmetered, 0},
		"proven wrong":                 {maxSamples / 10, apartBy3, metered, 0},
		"explained by the counters":    {maxSamples / 10, apartBy3, metered, 5},
	} {
		src := tape(c.n, c.charge, c.counted, c.step)
		before := liveHeap()
		rec, _ := replay(src, defaults(t), misreads{})
		if rec == nil {
			t.Fatal(name, "not read")
		}
		if kept := liveHeap() - before; kept > keptMemory {
			t.Errorf("%s: %d kB in use", name, kept>>10)
		}
		if lines := rec.wrong().lines(); len(lines) > 0 {
			t.Errorf("%s: %q", name, lines)
		}
		runtime.KeepAlive(src)
	}
}

// One more suspect than the limit in one channel keeps the readings of both.
func TestTooManySuspectsExcludeNothing(t *testing.T) {
	for n, want := range map[int][2]int{maxSuspects: {maxSuspects, 1}, maxSuspects + 1: {}} {
		blocks := make([]block, 4*n+1)
		for i := range blocks {
			blocks[i] = block{at: float64(i), soc: 40, bms: 42, in: 2000, out: 3000, odo: 1000}
			if i%4 == 2 {
				blocks[i].soc = 5
			}
		}
		blocks[6].bms = 9
		rec, err := record(write(blocks), defaults(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]int{len(rec.misreads[0]), len(rec.misreads[1])}; got != want {
			t.Errorf("%d suspects: %v excluded, want %v", n, got, want)
		}
	}
}

// The counters stop before the jumps and return after them, so that all jumps wait for a decision.
func TestTooManyUndecidedSuspectsExcludeNothing(t *testing.T) {
	for n, want := range map[int]int{maxSuspects: maxSuspects, maxSuspects + 1: 0} {
		src := tape(3*n+1, apartBy3, func(i int) bool { return i == 0 || i == 3*n }, 0)
		rec, err := record(src, defaults(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := len(rec.misreads[0]); got != want {
			t.Errorf("%d suspects: %d excluded, want %d", n, got, want)
		}
	}
}

func TestUncheckedRecordingHasItsOwnVersion(t *testing.T) {
	const note = "more than 10,000 possible wrong charge readings"
	for n, crowded := range map[int]bool{1000: false, maxSuspects: false, maxSuspects + 1: true} {
		r, err := recording(brctest.Jumps(n).BRC(), defaults(t))
		if err != nil || len(r.Intervals) != 1 || len(r.Misread) != 1 {
			t.Fatal(n, err, r.Misread)
		}
		want, status, listed := "segments/6", Accepted, "Wrong single charge readings."
		if crowded {
			want, status, listed = "segments/6/unchecked", Ambiguous, ""
		}
		if r.Algorithm != want || r.Intervals[0].Status != status || r.exclusions() != listed ||
			strings.Contains(r.Misread[0], note) != crowded {
			t.Errorf("%d: %s, %s, %q, %q", n, r.Algorithm, r.Intervals[0].Status, r.exclusions(), r.Misread)
		}
		r.Intervals[0].Confirmed = true
		if got, err := r.Select(0); err != nil || got.Algorithm != want || !slices.Equal(got.Misread, r.Misread) {
			t.Errorf("%d: the selected interval has %s %q %v", n, got.Algorithm, got.Misread, err)
		}
	}
}

// No reading of such a vehicle is ever excluded, so there is no check to give up.
func TestUnknownVehicleHasNoCheckToGiveUp(t *testing.T) {
	r, err := recording(brctest.Jumps(maxSuspects+1).BRC(), anyone(t))
	if err != nil || r.Algorithm != Algorithm || len(r.Misread) != 0 {
		t.Errorf("%v %s %q", err, r.Algorithm, r.Misread)
	}
}
