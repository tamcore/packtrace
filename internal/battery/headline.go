package battery

import "fmt"

const (
	notAvailable = "Not available"
	fullPack     = "Full pack projection"
	relative     = "Relative to reference"
)

func amount(s, unit string) string {
	if s == "" {
		return notAvailable
	}
	return s + " " + unit
}

func (p Profile) unknown() bool { return p.Provenance == Unidentified }

// Headline returns the three main values in the same words for the HTML page and the PDF.
func (r Report) Headline(p Profile) []Line {
	if p.Mapping.LeafLayout() != "" {
		return r.End.leafHeadline()
	}
	if r.Start == nil {
		return []Line{{"Gateway maximum (vehicle estimate)", amount(r.End.Maximum, unitKWh)}, {relative, "No benchmark"},
			{"Pack voltage", amount(r.End.Voltage, unitV)}}
	}
	energy := "Net pack energy"
	if p.unknown() {
		energy = "Net counter change"
	}
	return []Line{{energy, amount(r.Energy, unitKWh)}, {"Displayed charge", r.chargeWindow()},
		{fullPack, amount(r.Projected, unitKWh)}}
}

func (r Report) chargeWindow() string {
	switch {
	case r.Start.Display != "" && r.End.Display != "":
		return r.Start.Display + " → " + r.End.Display + "%"
	case r.Unresolved || r.Start.displayed() != "" && r.End.displayed() != "":
		return "Unresolved"
	}
	return notAvailable
}

// Summary explains the headline values.
func (r Report) Summary(p Profile) []string {
	switch {
	case r.Start != nil && r.Energy == "":
		return []string{"This report shows the readings of both ends without energy figures. See Validation and limits."}
	case r.Start != nil:
		return r.flows(p)
	case r.End.Maximum == "":
		return []string{"This report shows readings only. See Validation and limits."}
	}
	return []string{"The gateway maximum is an estimate by the vehicle. Packtrace does not compare it with a new-pack " +
		"capacity. See Validation and limits."}
}

func (r Report) flows(p Profile) []string {
	out := []string{fmt.Sprintf("Output %.2f kWh · Input %.2f kWh.", r.Drawn, r.Returned)}
	if p.unknown() {
		out = []string{fmt.Sprintf("Discharge counter %.2f kWh · Charge counter %.2f kWh. Nobody verified these "+
			"counters for this vehicle.", r.Drawn, r.Returned)}
	}
	if r.Projected != "" || r.Manual != nil && r.Manual.Projected != "" {
		out = append(out, "Projections assume equal energy per displayed percentage point.")
	}
	return out
}

// noProjection explains a missing projection of an interval.
func (r Report) noProjection(p Profile) string { return "Not shown. " + r.whyNoProjection(p) }

func (r Report) whyNoProjection(p Profile) string {
	why := "A projection requires a discharge of at least 70 percentage points."
	switch {
	case r.Energy == "":
		why = "This report has no measured energy."
	case p.unknown():
		why = noVehicle + ", so there is no pack size to check a projection against."
	case r.Unresolved:
		why = "The charge channels disagree."
	case r.Kind == kindRecharge:
		why = "A projection needs a discharge."
	case p.size() == 0 && p.Variant != (Ref{}):
		why = noReference + " to check a projection against."
	}
	return why
}
