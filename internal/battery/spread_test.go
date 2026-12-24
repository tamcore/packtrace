package battery

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

// gridOf builds a grid from readings. NaN marks a channel without a reading.
func gridOf(vs ...float64) Grid {
	s, size := readings{values: map[Signal]float64{}}, len(vs)
	for i, v := range vs {
		if !math.IsNaN(v) {
			s.values[CellVoltage+Signal(i+1)] = v
		}
	}
	return s.grid(CellVoltage, &size)
}

func cellsOf(vs ...float64) Spread { return Point{Cells: gridOf(vs...)}.CellSpread() }

func shades(s Spread) []int {
	out := make([]int, len(s.Tiles))
	for i, c := range s.Tiles {
		out[i] = c.Shade
	}
	return out
}

func spreadText(s Spread) string {
	parts := slices.Clone(s.Notes())
	for _, l := range s.Lines() {
		parts = append(parts, l.Label+": "+l.Text)
	}
	return strings.Join(parts, "\n")
}

func TestSpreadNamesExtremes(t *testing.T) {
	nan := math.NaN()
	for name, c := range map[string]struct {
		s    Spread
		want []string
	}{
		"one low": {cellsOf(3.801, 3.721, 3.801, 3.801), []string{"Lowest: Group 2 at 3.721 V, 60 mV below the average",
			"Highest: Groups 1, 3 and 4 at 3.801 V, 20 mV above the average", "Average: 3.781 V across 4 groups"}},
		"two tied": {cellsOf(3.701, 3.703, 3.701, 3.707), []string{"Lowest: Groups 1 and 3 at 3.701 V, 2 mV below"}},
		"many tied": {cellsOf(3.78, 3.78, 3.78, 3.78, 3.78, 3.78, 3.79), []string{
			"Lowest: 6 groups at 3.780 V, 1 mV below the average: 1–6\n",
			"Highest: Group 7 at 3.790 V, 9 mV above", "rounded to 10 mV. Finer differences are not resolved"}},
		"all equal": {cellsOf(3.854, 3.854), []string{
			"Lowest and highest: Groups 1 and 2 at 3.854 V, equal to the average"}},
		"six apart": {cellsOf(3.7, 3.78, 3.7, 3.78, 3.7, 3.7, 3.78, 3.7, 3.78, 3.7), []string{
			"Lowest: 6 groups at 3.700 V, 32 mV below the average: 1, 3, 5, 6, 8, 10\n",
			"Highest: Groups 2, 4, 7 and 9 at 3.780 V"}},
		"all of many": {cellsOf(slices.Repeat([]float64{3.7}, 96)...), []string{
			"Lowest and highest: 96 groups at 3.700 V, equal to the average: 1–96\n"}},
		"gaps in a tie": {cellsOf(3.7, 3.7, 3.7, nan, 3.7, 3.7, 3.8, 3.7), []string{"average: 1–3, 5, 6, 8\n"}},
		"missing": {cellsOf(3.701, nan, 3.703, nan), []string{"Average: 3.702 V across 2 groups",
			"2 of the positions 1 to 4 have no reading, marked with a dash. The figures cover the available groups only."}},
		"one missing": {cellsOf(3.701, nan), []string{"1 of the positions 1 to 2 has no reading",
			"highest: Group 1 at 3.701 V", "across 1 group"}},
		"temperatures": {Point{Temps: gridOf(-1.5, 0, 1.496, 0)}.TempSpread(), []string{
			"Lowest: Sensor 1 at −1.50 °C, 1.5 °C below the average", "Highest: Sensor 3 at 1.50 °C, 1.5 °C above the average",
			"Average: 0.00 °C across 4 sensors"}},
		"tied sensors": {Point{Temps: gridOf(20, nan, 22, 20)}.TempSpread(), []string{
			"Lowest: Sensors 1 and 4 at 20.00 °C, 0.7 °C below the average", "Highest: Sensor 3 at 22.00 °C, 1.3 °C above",
			"1 of the positions 1 to 4 has no reading", "rounded to 1 °C. Finer differences are not resolved."}},
		"whole degrees": {Point{Temps: gridOf(20, 21)}.TempSpread(), []string{"rounded to 1 °C"}},
	} {
		has(t, name+"\n"+spreadText(c.s), slices.Concat(c.want,
			[]string{"Charge level, load, temperature and rounding affect the spread", "not a health threshold"})...)
	}
	if s := spreadText(cellsOf(3.701, 3.703)); strings.Contains(s, "rounded to") || strings.Contains(s, "no reading") {
		t.Error(s)
	}
}

func TestSpreadIgnoresMissingChannels(t *testing.T) {
	s := cellsOf(3.7, math.NaN(), 3.8)
	if math.Abs(s.Average-3.75) > 1e-9 || s.Count != 2 || !slices.Equal(s.Low.Channels, []int{1}) {
		t.Fatalf("%+v", s)
	}
	if m := s.Tiles[1]; m.Present || m.Value != "–" || m.Deviation != "" || m.Shade != 0 {
		t.Errorf("missing channel shown as %+v", m)
	}
	for _, g := range []Grid{{}, gridOf(math.NaN()), {Values: []float64{3.7}, Count: 1}} {
		s = Point{Cells: g}.CellSpread()
		if s.Count != 0 || s.Lines() != nil || s.Notes() != nil || len(s.Tiles) != len(g.Values) {
			t.Errorf("statistics without readings: %+v", s)
		}
	}
}

func TestSpreadMarksTiesAndMissingChannels(t *testing.T) {
	nan := math.NaN()
	for name, c := range map[string]struct {
		s              Spread
		marks, missing string
	}{
		"ties":        {cellsOf(3.7, 3.8, 3.7, 3.75, 3.8), "l h l - h", ""},
		"one gap":     {cellsOf(3.7, nan, 3.8), "l - h", "Group 2"},
		"many gaps":   {cellsOf(nan, nan, nan, 3.7, nan, 3.8), "- - - l - h", "Groups 1–3, 5"},
		"all equal":   {cellsOf(3.7, 3.7), "- -", ""},
		"one reading": {cellsOf(3.7, nan), "- -", "Group 2"},
		"sensors":     {Point{Temps: gridOf(21, nan, 22)}.TempSpread(), "l - h", "Sensor 2"},
	} {
		marks := make([]string, len(c.s.Tiles))
		for i, tile := range c.s.Tiles {
			marks[i] = (tile.Extreme + "-")[:1]
		}
		if got := strings.Join(marks, " "); got != c.marks || c.s.Missing() != c.missing {
			t.Errorf("%s: %q, missing %q", name, got, c.s.Missing())
		}
	}
}

func TestSpreadShadesHaveFixedMeaning(t *testing.T) {
	uneven := func(span float64) Spread { return cellsOf(3.700, 3.700+span, 3.700+span/2) }
	for name, c := range map[string]struct {
		s    Spread
		want []int
	}{
		"8 mV":             {uneven(0.008), []int{0, 0, 0}},
		"80 mV":            {uneven(0.080), []int{-3, 3, 0}},
		"first step":       {uneven(0.020), []int{0, 0, 0}},
		"second step":      {uneven(0.022), []int{-1, 1, 0}},
		"end of second":    {uneven(0.040), []int{-1, 1, 0}},
		"third step":       {uneven(0.042), []int{-2, 2, 0}},
		"end of third":     {uneven(0.060), []int{-2, 2, 0}},
		"last step":        {uneven(0.062), []int{-3, 3, 0}},
		"10 mV rounding":   {cellsOf(append(slices.Repeat([]float64{3.78}, 95), 3.79)...), make([]int, 96)},
		"temperatures":     {Point{Temps: gridOf(21, 23.2, 22.1)}.TempSpread(), []int{-1, 1, 0}},
		"even temperature": {Point{Temps: gridOf(21, 23, 22)}.TempSpread(), []int{0, 0, 0}},
	} {
		if got := shades(c.s); !slices.Equal(got, c.want) {
			t.Errorf("%s: shades %v, want %v", name, got, c.want)
		}
	}
	got := uneven(0.080).Tiles
	if got[0].Deviation != "−40" || got[1].Deviation != "+40" || got[2].Deviation != "0" || got[0].Value != "3.700" {
		t.Errorf("%+v", got)
	}
}

func TestSpreadLegend(t *testing.T) {
	want := []string{"−31 or less", "−30 to −21", "−20 to −11", "−10 to +10", "+11 to +20", "+21 to +30", "+31 or more"}
	for i, b := range cellsOf(3.7).Legend() {
		if b.Shade != i-3 || b.Text != want[i] {
			t.Errorf("%d: %+v", i, b)
		}
	}
	l := Point{}.TempSpread().Legend()
	if l[2].Text != "−2.0 to −1.1" || l[3].Text != "−1.0 to +1.0" || l[6].Text != "+3.1 or more" {
		t.Errorf("%+v", l)
	}
}

func TestSpreadFollowsProfile(t *testing.T) {
	src := shared()
	src.Sources = []Source{{Signal: CellVoltage, Labels: []string{"Cell "}, Units: []string{unitMV}, Min: 1.5, Max: 5,
		Channels: 8}}
	const export = "Cell 1: 3700 mV\nCell 2: 3710 mV\nCell 5: 3790 mV"
	for name, c := range map[string]struct {
		declared *int
		average  float64
		size     int
	}{"declared": {new(2), 3.705, 2}, "undeclared": {nil, 11.2 / 3, 5}} {
		v := variant("synthetic-a", src)
		v.CellGroups, v.TempSensors = c.declared, nil
		s, err := snapshot(export, resolved(t, src, v))
		if err != nil {
			t.Fatal(err)
		}
		got := s.point().CellSpread()
		text, open := spreadText(got), "no declared number of groups. The figures cover the groups in the export only."
		if strings.Contains(text, open) != (c.declared == nil) || strings.Contains(text, "positions") {
			t.Errorf("%s: %s", name, text)
		}
		if math.Abs(got.Average-c.average) > 1e-9 || len(got.Tiles) != c.size {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Reports saved by the first release hold the grid only. The statistics must not enter the stored JSON.
func TestSpreadOfStoredReport(t *testing.T) {
	const saved = `{"Values":[3.7,0,3.78],"Present":[true,false,true],"Count":2,"Min":3.7,"Max":3.78}`
	var g Grid
	if err := json.Unmarshal([]byte(saved), &g); err != nil {
		t.Fatal(err)
	}
	has(t, spreadText(Point{Cells: g}.CellSpread()), "Group 1 at 3.700 V, 40 mV below", "Group 3 at 3.780 V, 40 mV above")
	if b, err := json.Marshal(g); err != nil || string(b) != saved {
		t.Errorf("%v %s", err, b)
	}
}
