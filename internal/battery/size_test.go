package battery

import (
	"encoding/json"
	"testing"

	"github.com/tamcore/packtrace/internal/brctest"
)

func zigzag(t *testing.T, p Profile, groups, sensors, sets int) Report {
	t.Helper()
	r, err := Shipped.Analyze([]string{brctest.Zigzag(midnight, brctest.VIN, groups, sensors, sets).BRC()}, p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func known(t *testing.T) Profile {
	t.Helper()
	p, err := Shipped.Apply(defaultVariant, ByHand)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSizeIsThatOfTheSavedResult(t *testing.T) {
	reports := map[string]Report{"many intervals": zigzag(t, known(t), 96, 24, 101)}
	for name, src := range recordings(t) {
		if r, err := Analyze([]string{src}); err == nil {
			reports[name] = r
		}
	}
	snapshot, err := Analyze([]string{sample(t, "snapshot.txt")})
	if err != nil || len(reports) < 5 {
		t.Fatal(len(reports), err)
	}
	reports["snapshot"] = snapshot
	for name, r := range reports {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := r.Size(); err != nil || n < len(data) || n > len(data)+20 {
			t.Errorf("%s: %d bytes, want %d: %v", name, n, len(data), err)
		}
	}
}

// docs/analysis.md states this margin.
func TestLimitLeavesAMarginForRealRecordings(t *testing.T) {
	r := zigzag(t, known(t), 96, 24, 201)
	n, err := r.Size()
	if err != nil || n > MaxResult || len(r.Intervals) != 200 {
		t.Errorf("%d intervals need %d bytes: %v", len(r.Intervals), n, err)
	}
	for _, iv := range r.Intervals {
		if !iv.Selectable() {
			t.Fatal("only an interval with readings needs much space", iv.Status, iv.Reasons)
		}
	}
}

// docs/analysis.md states these limits: a change of 70 points, and 0.19 to 1.17 times the capacity of the pack.
func TestProjectionLimits(t *testing.T) {
	const refused = "refused"
	for _, c := range []struct {
		net, drop, size float64
		want            string
	}{
		{50, 69.9, 77, ""}, {50, 70, 77, "71.4"},
		{11.9, 80, 77, refused}, {12.1, 80, 77, "15.1"}, {71.9, 80, 77, "89.9"}, {72.1, 80, 77, refused},
		{7.7, 80, 50, refused}, {7.9, 80, 50, "9.9"}, {46.7, 80, 50, "58.4"}, {46.9, 80, 50, refused},
		{-71.9, -80, 77, ""}, {-72.1, -80, 77, refused},
	} {
		_, got, err := window(c.net, 0, c.drop, c.size)
		if err != nil {
			got = refused
		}
		if got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
}

func TestSizeStopsAboveTheLimit(t *testing.T) {
	for name, r := range map[string]Report{"known vehicle": zigzag(t, known(t), 96, 24, maxRuns),
		"unknown vehicle with all channels": zigzag(t, unidentified(t), maxChannels, maxChannels, maxRuns)} {
		if n, err := r.Size(); err != nil || n <= MaxResult || n > MaxResult+200_000 {
			t.Errorf("%s: %d bytes %v", name, n, err)
		}
	}
}
