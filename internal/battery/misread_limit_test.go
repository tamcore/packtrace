package battery

import (
	"runtime"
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

func zigzag(i int) float64 { return float64(i % 2 * 100) }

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
		"alternating without counters": {maxSamples, zigzag, unmetered, 0},
		"alternating with counters":    {maxSamples / 3, zigzag, metered, 0},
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
