package battery

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// QualityNote ends every quality summary, also one without a limitation.
const QualityNote = "These are automated checks of the export. They say nothing about the health of the battery."

// The HTML page has a section with each of these ids.
const (
	sectionIntervals  = "intervals"
	sectionLimits     = "limits"
	sectionChecks     = "checks"
	sectionConditions = "conditions"
	sectionReadings   = "readings"
)

// Finding is one statement of the quality summary. Section is the id of the HTML section with the details, or empty.
type Finding struct {
	Line
	Section string
}

// Quality states what limits the headline values, the most important first, and then what the readings cover.
func (r Report) Quality(p Profile) []Finding {
	intervals, charge := sectionIntervals, sectionLimits
	if len(r.Intervals) == 1 && r.Selected == 0 {
		intervals = sectionChecks
	}
	if r.Start == nil {
		charge = sectionConditions
	}
	cells := r.End.CellSpread().quality("Cell voltages", "cell-group", p)
	if r.End.Mismatch && !r.CSV { // a recording reads both at different times
		cells.Text += " The highest or lowest value that the vehicle states is different."
	}
	all := []Finding{
		{Line{"Intervals", r.intervalQuality()}, intervals},
		{Line{"Charge readings", r.chargeQuality()}, charge},
		{Line{"Energy", r.energyQuality()}, sectionLimits},
		{Line{"Excluded data", r.exclusions()}, sectionChecks},
		cells,
		r.End.TempSpread().quality("Temperatures", "temperature", p),
	}
	return slices.DeleteFunc(all, func(f Finding) bool { return f.Text == "" })
}

func (r Report) intervalQuality() string {
	if r.Selected < 0 {
		return "No interval passed every check. This report shows no measured energy. Found: " + tallied(r.Intervals) + "."
	}
	if len(r.Intervals) == 0 {
		return ""
	}
	var out []string
	if len(r.Intervals) > 1 {
		others := slices.Delete(slices.Clone(r.Intervals), r.Selected, r.Selected+1)
		out = append(out, fmt.Sprintf("The figures cover interval %d of %d only. Others: %s.", r.Selected+1,
			len(r.Intervals), tallied(others)))
	}
	if r.Intervals[r.Selected].Status == Ambiguous {
		out = append(out, "The user confirmed this interval in spite of open questions.")
	}
	return strings.Join(out, " ")
}

// tallied counts the intervals by status.
func tallied(ivs []Interval) string {
	var out []string
	for _, status := range []string{Unresolved, Ambiguous, Excluded, Accepted} {
		n := 0
		for _, iv := range ivs {
			if iv.Status == status {
				n++
			}
		}
		if n > 0 {
			out = append(out, fmt.Sprintf("%d %s", n, status))
		}
	}
	return strings.Join(out, ", ")
}

func (r Report) chargeQuality() string {
	var out []string
	if r.Unresolved || r.End.Conflict || r.Start != nil && r.Start.Conflict {
		out = append(out, "The charge channels of the vehicle disagree. Packtrace picks none of them.")
	}
	if r.End.undisplayed() || r.Start != nil && r.Start.undisplayed() {
		out = append(out, "The displayed charge is missing.")
	}
	switch {
	case r.Manual == nil:
	case r.Manual.Reason != "":
		out = append(out, "The dashboard readings of the user fail the charge checks.")
	default:
		out = append(out, "A second result uses the dashboard readings of the user.")
	}
	return strings.Join(out, " ")
}

func (r Report) energyQuality() string {
	if r.Unmeasured != "" {
		return "Not measured. " + r.Unmeasured
	}
	var out []string
	if r.Check != nil && r.Check.Status == Inconsistent {
		out = append(out, "The integrated pack power contradicts the energy counters.")
	}
	if r.ChargeCheck != nil && r.ChargeCheck.Status == Inconsistent {
		out = append(out, "The integrated pack current contradicts the Ah counters.")
	}
	return strings.Join(out, " ")
}

func (r Report) exclusions() string {
	var out []string
	if r.End.Bad || r.Start != nil && r.Start.Bad {
		out = append(out, "readings that failed range or unit checks")
	}
	if len(r.Misread) > 0 {
		out = append(out, "wrong single charge readings")
	}
	if len(r.Excess) > 0 {
		out = append(out, "channels beyond the number in the profile")
	}
	if len(out) == 0 {
		return ""
	}
	text := strings.Join(out, ", ")
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// quality states a total only if the stored profile names a vehicle that declares it. Reports from before profiles
// have a grid of fixed size, which proves no total.
func (s Spread) quality(label, kind string, p Profile) Finding {
	if s.Count == 0 {
		return Finding{Line: Line{label, "This export has no usable " + kind + " channels."}}
	}
	missing := len(s.Tiles) - s.Count
	text := fmt.Sprintf("Readings from %d of %d %ss.", s.Count, len(s.Tiles), s.Noun)
	if s.Open || p.Variant == (Ref{}) {
		text = "Readings from " + s.counted(s.Count) + "."
		if missing > 0 {
			text += fmt.Sprintf(" Positions without a reading: %d.", missing)
		}
		text += " The expected number is unknown."
	}
	// The spread has the resolution of the readings.
	spread := number((s.High.Value-s.Low.Value)*s.factor, s.decimals-int(math.Log10(s.factor))) + " " + s.Diff
	if missing > 0 {
		text += " The spread of " + spread + " covers only these."
	} else {
		text += " The spread is " + spread + "."
	}
	if s.coarse {
		text += fmt.Sprintf(" The readings appear rounded to %g %s.", s.step, s.Diff)
	}
	return Finding{Line{label, text}, sectionReadings}
}
