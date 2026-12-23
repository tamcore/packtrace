package battery

import (
	"fmt"
	"strings"
)

// Line is one labelled statement shared by the HTML page and the PDF.
type Line struct{ Label, Text string }

// Validation explains the energy window, channel provenance, cross-check, losses, omitted figures and benchmark.
// The stored profile p decides which statements the report may make.
func (r Report) Validation(p Profile) []Line {
	ls := []Line{{"Energy window", r.windowText(p)}}
	if r.Start != nil {
		ls = append(ls, Line{"Charge channels", channelText(*r.Start, r.End)},
			Line{"Integrated cross-check", checkText(r.Check, "V·I", unitKWh)})
		if r.ChargeCheck != nil {
			ls = append(ls, Line{"Charge cross-check", checkText(r.ChargeCheck, "I·t", unitAh)})
		}
		where := "Counters and V·I both measure at the pack terminals. "
		if p.unknown() {
			where = "Where the counters of this vehicle measure is unknown. "
		}
		ls = append(ls, Line{"Recharge losses", where +
			"Charger and wall losses are not measured and are not part of any figure."})
		if r.Projected == "" {
			ls = append(ls, Line{fullPack, r.noProjection(p)})
		}
	}
	if s := r.ends(func(p Point) string { return percent(p.Health) }); s != "" {
		ls = append(ls, Line{"State of health reported by the vehicle", s + ". How the vehicle calculates it is " +
			"unknown. Packtrace did not calculate or check it and uses it for no other figure."})
	}
	return append(ls, Line{relative, r.benchmarkText(p)})
}

func (r Report) windowText(p Profile) string {
	switch {
	case r.Unmeasured != "":
		return "Not measured. " + r.Unmeasured
	case r.Start == nil && r.End.Maximum == "":
		return "This report measures no energy."
	case r.Start == nil:
		return "The gateway maximum is a vehicle estimate. Whether it covers net, usable or gross energy is undocumented."
	}
	var b strings.Builder
	if r.Start.Display != "" && r.End.Display != "" {
		fmt.Fprintf(&b, "Displayed charge %s → %s%%. ", r.Start.Display, r.End.Display)
	} else if r.Manual == nil {
		b.WriteString("Unresolved: the charge channels disagree and no dashboard readings are entered. ")
	}
	if m := r.Manual; m != nil {
		result := m.Projected + " kWh"
		if m.Projected == "" {
			result = "none"
		}
		fmt.Fprintf(&b, "Dashboard readings entered by the user: %.1f → %.1f%%, projection with this window: %s. ",
			m.Start, m.End, result)
	}
	if p.unknown() {
		b.WriteString("The counter changes are differences of values that the vehicle states. " +
			"Nobody verified their meaning for this vehicle.")
		return b.String()
	}
	b.WriteString("Counters measure energy at the pack terminals. " +
		"A projection scales it linearly to the displayed 0–100% window.")
	b.WriteString(" Hidden reserves outside the displayed window are not measured.")
	return b.String()
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s + "%"
}

func channelText(start, end Point) string {
	f := func(p Point) string {
		return fmt.Sprintf("display %s, BMS %s, normalized %s", dash(p.displayed()), dash(p.SoC.BMS),
			dash(p.SoC.Normalized))
	}
	return "Start: " + f(start) + ". End: " + f(end) + ". Packtrace never picks one of these channels for you."
}

func checkText(c *CrossCheck, integral, unit string) string {
	if c == nil {
		return "Needs a continuous recording with pack voltage and current. Snapshot pairs and older reports have none."
	}
	head := strings.ToUpper(c.Status[:1]) + c.Status[1:] + "."
	if c.Status == Unavailable || c.Status == Withheld {
		return strings.Join(append([]string{head}, c.Reasons...), " ")
	}
	o, i := c.Output, c.Input
	flow := func(c Comparison) string {
		return fmt.Sprintf("counter %.2f %s, %s %.2f %s ± %.3f %s", c.Counter, unit, integral, c.Integrated, unit,
			c.Bound(), unit)
	}
	text := fmt.Sprintf("%s Output: %s (quantization %.3f, sampling %.3f, gaps %.3f, calibration %.3f). "+
		"Input: %s. Coverage %.0f%%.", head, flow(o), o.Quantization, o.Sampling, o.Extrapolation, o.Calibration,
		flow(i), c.Coverage)
	return strings.Join(append([]string{text}, c.Reasons...), " ")
}
