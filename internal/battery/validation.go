package battery

import (
	"fmt"
	"strings"
)

// Line is one labelled statement shared by the HTML page and the PDF.
type Line struct{ Label, Text string }

// NoBenchmark explains why no relative figure is shown. Relative figures are planned in #35.
const NoBenchmark = "No benchmark. Packtrace does not compare reports with a new-pack capacity. " +
	"This is not a certified state of health."

// Validation explains the energy window, channel provenance, cross-check, losses and benchmark.
func (r Report) Validation() []Line {
	ls := []Line{{"Energy window", r.windowText()}}
	if r.Start != nil {
		ls = append(ls, Line{"Charge channels", channelText(*r.Start, r.End)},
			Line{"Integrated cross-check", checkText(r.Check, "V·I", unitKWh)})
		if r.ChargeCheck != nil {
			ls = append(ls, Line{"Charge cross-check", checkText(r.ChargeCheck, "I·t", unitAh)})
		}
		ls = append(ls, Line{"Recharge losses", "Counters and V·I both measure at the pack terminals. " +
			"Charger and wall losses are not measured and are not part of any figure."})
	}
	return append(ls, Line{"Relative to reference", NoBenchmark})
}

func (r Report) windowText() string {
	if r.Start == nil {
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
		return fmt.Sprintf("display %s, BMS %s, normalized %s", dash(p.SoC.Display), dash(p.SoC.BMS),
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
