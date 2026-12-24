package battery

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
)

// Two snapshots have comparable cell voltages only within these differences. They are heuristics. At 10 A, a group
// with a resistance of 1 mΩ moves by 10 mV, which is one color step.
const (
	LowCharge      = 10.0 // percentage points of displayed charge
	LowCurrent     = 10.0 // A
	LowTemperature = 5.0  // °C between the averages of the sensors
)

// LowGroup says how often a cell group had the lowest voltage in a set of comparable reports.
type LowGroup struct {
	ID      int
	Lowest  int
	Shared  int // of Lowest, together with other groups
	Read    int // reports with a reading for this group
	Missing int // reports without one
}

// LowSet holds reports with similar charge, load and temperature. Groups lists only those that were lowest repeatedly.
type LowSet struct {
	Name, Conditions string
	Count            int
	Groups           []LowGroup
}

// maxLows limits the statements about one set. A coarse export can have many tied groups.
const maxLows = 10

// Statements says how often each group was the lowest. It gives no verdict.
func (s LowSet) Statements() []string {
	if len(s.Groups) == 0 {
		return []string{"No group was the lowest more than once."}
	}
	var out []string
	for _, g := range s.Groups[:min(maxLows, len(s.Groups))] {
		text := fmt.Sprintf("Group %d: lowest in %d of %s", g.ID, g.Lowest, reports(g.Read))
		if g.Shared > 0 {
			text += fmt.Sprintf(", %d of them shared with other groups", g.Shared)
		}
		switch {
		case g.Missing == 1:
			text += ". 1 report has no reading for this group"
		case g.Missing > 1:
			text += fmt.Sprintf(". %d reports have no reading for this group", g.Missing)
		}
		out = append(out, text+".")
	}
	if more := len(s.Groups) - maxLows; more > 0 {
		out = append(out, fmt.Sprintf("%d more groups were the lowest more than once.", more))
	}
	return out
}

func reports(n int) string {
	if n == 1 {
		return "1 report"
	}
	return fmt.Sprintf("%d reports", n)
}

// incomparable explains why the lowest groups of a report cannot be compared with those of another report.
func (s Sample) incomparable() string {
	switch {
	case s.End.Cells.Count == 0:
		return "No cell-group voltages"
	case s.CSV:
		return "A recording polls the groups and the current at different times"
	case s.End.Display == "":
		return "No usable displayed charge"
	case s.End.context().Current == nil:
		return "No pack current is stored"
	case s.End.TempSpread().Count == 0:
		return "No temperature"
	}
	return ""
}

func (r Row) conditions() []float64 {
	charge, _ := strconv.ParseFloat(r.End.Display, 64)
	return []float64{charge, r.End.context().Current.rounded(), r.End.TempSpread().Average}
}

// lowest fills the cells of this figure and the sets of comparable reports.
func (g *Group) lowest() {
	index := map[string]int{}
	var usable []Row
	for i, r := range g.Rows {
		index[r.ID] = i
		if r.Cells[Lowest].Reason == "" {
			usable = append(usable, r)
		}
	}
	for n, rows := range bundle(usable, Row.conditions, LowCharge, LowCurrent, LowTemperature) {
		if len(rows) < 2 {
			g.Rows[index[rows[0].ID]].Cells[Lowest] = excused("No other report has similar conditions. " +
				lowText(rows[0].End))
			continue
		}
		set := LowSet{Name: setName(n), Conditions: conditionRange(rows), Count: len(rows), Groups: recurring(rows)}
		g.Lows = append(g.Lows, set)
		for _, r := range rows {
			g.Rows[index[r.ID]].Cells[Lowest].Text = "Set " + set.Name + ": " + lowText(r.End)
		}
	}
}

// setName counts A to Z and then A1, B1 and so on.
func setName(n int) string {
	const letters = 26
	name := string(rune('A' + n%letters))
	if n >= letters {
		name += strconv.Itoa(n / letters)
	}
	return name
}

func conditionRange(rows []Row) string {
	charge, current, warmth := make([]float64, len(rows)), make([]float64, len(rows)), make([]float64, len(rows))
	for i, r := range rows {
		v := r.conditions()
		charge[i], current[i], warmth[i] = v[0], v[1], math.Round(v[2]*10)/10
	}
	return fmt.Sprintf("charge %s%%, current %s A, average temperature %s °C", reach(charge, " to "),
		reach(current, " to "), reach(warmth, " to "))
}

func recurring(rows []Row) []LowGroup {
	size := 0
	for _, r := range rows {
		size = max(size, len(r.End.Cells.Values))
	}
	groups := make([]LowGroup, size)
	for i := range groups {
		groups[i].ID = i + 1
	}
	for _, r := range rows {
		for i := range groups {
			if r.End.Cells.has(i) {
				groups[i].Read++
			} else {
				groups[i].Missing++
			}
		}
		s := r.End.CellSpread()
		if len(s.Low.Channels) == s.Count {
			continue
		}
		for _, id := range s.Low.Channels {
			groups[id-1].Lowest++
			if len(s.Low.Channels) > 1 {
				groups[id-1].Shared++
			}
		}
	}
	groups = slices.DeleteFunc(groups, func(g LowGroup) bool { return g.Lowest < 2 })
	slices.SortStableFunc(groups, func(a, b LowGroup) int { return cmp.Compare(b.Lowest, a.Lowest) })
	return groups
}

// lowText names all tied groups and all groups without a reading.
func lowText(p Point) string {
	s := p.CellSpread()
	text := s.describe(s.Low)
	if len(s.Low.Channels) == s.Count {
		text = fmt.Sprintf("All %s are equal at %s V", s.counted(s.Count), s.reading(s.Low.Value))
	}
	if p.Coarse {
		text += ". Rounded to 10 mV"
	}
	var missing []int
	for i := range p.Cells.Values {
		if !p.Cells.has(i) {
			missing = append(missing, i+1)
		}
	}
	if len(missing) > 0 {
		text += fmt.Sprintf(". No reading for %s of %d: %s", s.counted(len(missing)), len(p.Cells.Values), ranges(missing))
	}
	return text
}
