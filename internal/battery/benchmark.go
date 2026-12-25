package battery

import (
	"fmt"
	"strconv"
)

// Quantity is a capacity with the conditions that make it comparable with another one.
type Quantity struct {
	Capacity
	Method, Window string   // empty means unknown
	Uncertainty    *float64 // ± percent of the value, nil when unknown
}

const (
	counterProjection = "linear projection of the pack counters"
	displayedWindow   = "displayed 0 to 100%"
)

const (
	noVehicle   = "The vehicle is unknown"
	noReference = "The stored profile has no new-pack net capacity"
)

// relate states measured as a percentage of reference. Without evidence that both describe the same quantity, it
// returns the reason and false.
func relate(measured Quantity, reference *Quantity, how Provenance) (string, bool) {
	if measured.Kind == Undocumented {
		return "What the vehicle estimate covers is undocumented, so Packtrace does not compare it with a " +
			"new-pack capacity.", false
	}
	if reason := untrusted(reference, how); reason != "" {
		return reason + ".", false
	}
	if reason := measured.differs(*reference, "reference"); reason != "" {
		return reason + ".", false
	}
	ratio := 100 * measured.Value / reference.Value
	uncertainty := "No uncertainty is known for this percentage."
	if a, b := measured.Uncertainty, reference.Uncertainty; a != nil && b != nil {
		uncertainty = fmt.Sprintf("Uncertainty ±%.1f percentage points.", ratio*(*a+*b)/100)
	}
	return fmt.Sprintf("%.1f%% of the new-pack value (%.1f of %.1f %s %s capacity). %s", ratio, measured.Value,
		reference.Value, measured.Unit, measured.Kind, uncertainty), true
}

// untrusted explains why a report has no reference that surely belongs to its vehicle.
func untrusted(reference *Quantity, how Provenance) string {
	switch {
	case how == Unidentified:
		return noVehicle
	case how == Legacy || how == "":
		return "No profile is stored with this report"
	case reference == nil:
		return noReference
	case how != Confirmed && how != ByHand:
		return "No user confirmed the vehicle profile"
	}
	return ""
}

// differs explains why q and o cannot be compared. other names o in the text.
func (q Quantity) differs(o Quantity, other string) string {
	switch {
	case q.Kind != o.Kind:
		return fmt.Sprintf("The figure describes %s capacity, the %s is %s capacity", q.Kind, other, o.Kind)
	case q.Method == "" || q.Method != o.Method:
		return "The figure and the " + other + " are not determined with the same method"
	case q.Window == "" || q.Window != o.Window:
		return "The figure and the " + other + " do not cover the same charge window"
	case q.Unit != o.Unit:
		return "The figure and the " + other + " have different units"
	case !(q.Value > 0 && o.Value > 0):
		return "The figure or the " + other + " has no usable value"
	}
	return ""
}

// usesManual reports that accepted dashboard readings replace the contradictory charge channels.
func (r Report) usesManual() bool { return r.Unresolved && r.Manual != nil && r.Manual.Reason == "" }

// estimate is the only capacity figure of the report that could be compared with a new pack.
func (r Report) estimate() (Quantity, bool) {
	raw, q := r.End.Maximum, Quantity{Kind: Undocumented, Unit: unitKWh}
	if r.Start != nil {
		raw = r.Projected
		if r.usesManual() {
			raw = r.Manual.Projected
		}
		q.Kind, q.Method, q.Window = Usable, counterProjection, displayedWindow
	}
	var err error
	q.Value, err = strconv.ParseFloat(raw, 64)
	return q, err == nil
}

// reference states no method and no window, because the stored manufacturer value has none.
func (p Profile) reference() *Quantity {
	if p.Capacity == nil {
		return nil
	}
	return &Quantity{Capacity: *p.Capacity}
}

func (r Report) benchmarkText(p Profile) string {
	const never = " This report is not a certified state of health."
	q, ok := r.estimate()
	if !ok {
		return "No benchmark. This report has no capacity estimate to compare." + never
	}
	text, ok := relate(q, p.reference(), p.Provenance)
	if !ok {
		text = "No benchmark. " + text
	}
	return text + never
}
