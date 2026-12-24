package battery

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// TestRow is an independent test in the trend. It stays apart from every figure of Packtrace.
type TestRow struct {
	ID, Note string
	IndependentTest
}

// origin is what two entered values must share to be comparable.
type origin struct{ quantity, unit, provider, method, window string }

type entered struct {
	quantity, unit string
	value          float64
}

func (t IndependentTest) entered() []entered {
	var out []entered
	if t.Health != nil {
		out = append(out, entered{"State of health", unitPercent, *t.Health})
	}
	for _, p := range t.pairs() {
		if p.Current != nil {
			name := strings.ToUpper(string(p.kind[:1])) + string(p.kind[1:])
			out = append(out, entered{name + " capacity at the test", unitKWh, *p.Current})
		}
	}
	return out
}

// Missing names what the entry needs before another test can be comparable.
func (t IndependentTest) Missing() []string {
	var out []string
	if t.Method == "" {
		out = append(out, "method")
	}
	if t.Window == "" {
		out = append(out, "charge window")
	}
	if len(t.entered()) == 0 {
		out = append(out, "state of health or capacity")
	}
	return out
}

// TestTrend sorts the tests, the newest first, and groups their values. Two values are comparable only with the same
// quantity, provider, method and charge window. A missing method or window never counts as equal.
func TestTrend(rows []TestRow) ([]TestRow, []Series) {
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b TestRow) int { return cmp.Compare(b.Date, a.Date) })
	var keys []origin
	found := map[origin][]SeriesPoint{}
	for _, r := range rows {
		if r.Method == "" || r.Window == "" {
			continue
		}
		for _, v := range r.entered() {
			k := origin{v.quantity, v.unit, r.Provider, r.Method, r.Window}
			if found[k] == nil {
				keys = append(keys, k)
			}
			found[k] = append(found[k], r.point(v))
		}
	}
	joined := map[string]bool{}
	out := make([]Series, len(keys))
	for i, k := range keys {
		out[i] = Series{Figure: Entered, Points: found[k], unit: k.unit,
			Window: strings.Join([]string{k.quantity, k.provider, k.method, k.window}, ", ")}
		for _, p := range found[k] {
			joined[p.ID] = joined[p.ID] || len(found[k]) > 1
		}
	}
	for i, r := range rows {
		switch {
		case r.Method == "" || r.Window == "":
			rows[i].Note = "The method or the charge window is not entered, so no other test is comparable"
		case len(r.entered()) == 0:
			rows[i].Note = "No state of health or capacity at the test is entered, so there is nothing to compare"
		case joined[r.ID]:
			rows[i].Note = "In a series"
		default:
			rows[i].Note = "No other test has the same provider, method, charge window and kind of value"
		}
	}
	return rows, out
}

// point gives the entry a place on the axes of the trend.
func (t TestRow) point(v entered) SeriesPoint {
	s := Sample{ID: t.ID, Label: t.Provider, Corrected: t.Date}
	if t.Odometer != nil {
		s.End.Distance = strconv.Itoa(*t.Odometer)
	}
	return SeriesPoint{Row{Sample: s}, Cell{Value: v.value, Text: number(v.value, -1)}}
}

// Values lists the entry for a table. Every entry has the same labels.
func (t TestRow) Values() []Line {
	rows := t.Capacities()
	capacities := make([]string, len(rows))
	for i, c := range rows {
		capacities[i] = c.Kind + " " + c.Current
	}
	stated := slices.DeleteFunc(t.Details(), func(l Line) bool { return l.Label == "Provider" })
	return append(stated, Line{"Capacity at the test", cmp.Or(strings.Join(capacities, ", "), notStated)},
		Line{"Series", t.Note})
}
