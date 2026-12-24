package battery

import (
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
)

func TestNativePositionsAgreeWithCSV(t *testing.T) {
	for name, src := range recordings(t) {
		for _, start := range []time.Time{midnight, midnight.Add(-5 * time.Minute)} {
			t.Run(name+start.Format(" 15:04"), func(t *testing.T) {
				rec := brctest.FromLong(src, start)
				want, located := analyzeShape(t, rec.BRC()), rec.WithLocation()
				got := analyzeShape(t, located.BRC())
				same(t, got, want)
				for _, csv := range []string{located.Long(), located.Wide(","), located.Wide(";")} {
					same(t, analyzeShape(t, csv), bare(got))
				}
			})
		}
	}
}

// Every channel can be late, also one that an analysis needs.
func TestNativeLateChannel(t *testing.T) {
	for name, src := range recordings(t) {
		rec := brctest.FromLong(src, midnight)
		want := analyzeShape(t, rec.BRC())
		for _, label := range []string{display, charged, discharged, distance, voltage, soc} {
			t.Run(name+" "+label, func(t *testing.T) {
				late := rec.Late(label, 70)
				same(t, analyzeShape(t, late.BRC()), want)
				same(t, analyzeShape(t, late.Long()), bare(want))
			})
		}
	}
}
