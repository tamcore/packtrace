package server

import (
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

// confirmedReports saves reports that open without figures and have a confirmed interval. A comparison loads the
// complete result of each one.
func confirmedReports(t *testing.T, db *store.Store, c *http.Cookie, from time.Time, count int) {
	t.Helper()
	const intervals = 100
	v, _ := store.VehicleFor(testVIN)
	r, err := battery.Analyze([]string{fixture(t, "duplicates.csv")})
	if err != nil {
		t.Fatal(err)
	}
	first := r.Intervals[0]
	for i := range intervals {
		next := first
		next.From, next.To = first.To+float64(100*i), first.To+float64(100*i+90)
		r.Intervals = append(r.Intervals, next)
	}
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	for i := range count {
		id, err := db.Save(t.Context(), v, from.Add(time.Duration(i)*time.Second), r, p, []string{"synthetic"}, "")
		if err != nil {
			t.Fatal(err)
		}
		b := store.Bounds{Algorithm: r.Algorithm, From: first.From, To: first.To}
		if err = db.Confirm(t.Context(), c.Value, v, time.Now(), id, b); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTestComparisonIsBounded(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	check(t, h, uploadNamed(t, c, tripName, fixture(t, startFile), fixture(t, "end.txt")), 303)
	path, now := entered(t, h, c, matchingForm()), time.Now()
	load := func() (string, uint64) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		body := page(t, h, c, path)
		took := time.Since(start)
		runtime.ReadMemStats(&after)
		used := after.TotalAlloc - before.TotalAlloc
		t.Logf("%v, %d KB allocated", took, used>>10)
		return body, used
	}
	confirmedReports(t, db, c, now.Add(time.Second), trendReports-1)
	body, limit := load()
	contains(t, body, tripName, "71.1 kWh usable capacity")
	lacks(t, body, "older reports")
	confirmedReports(t, db, c, now.Add(time.Hour), trendReports/2)
	body, used := load()
	if used > limit+limit/10 {
		t.Errorf("%d bytes for 200 reports, but %d for 300", limit, used)
	}
	contains(t, body, "Packtrace compares the 200 newest imports of 300 reports. The older reports stay in the")
	lacks(t, body, tripName)
}
