package battery

import (
	"errors"
	"fmt"
	"strings"
)

const (
	compatLow  = 0.5 // lowest share of the reference a compatible pack estimate may reach
	compatHigh = 1.1 // highest share, above which the reference likely describes another pack
)

// Reference is an operator-supplied new-pack capacity with its source. Gross is 0 when unknown.
type Reference struct {
	Name, Source  string
	Usable, Gross float64
}

// NewReference validates operator input. All fields empty means no reference.
func NewReference(name, source string, usable, gross float64) (*Reference, error) {
	name, source = strings.TrimSpace(name), strings.TrimSpace(source)
	if name == "" && source == "" && usable == 0 && gross == 0 {
		return nil, nil
	}
	switch {
	case name == "" || source == "" || len(name) > 100 || len(source) > 200:
		return nil, errors.New("a reference needs a name of up to 100 and a source of up to 200 characters")
	case !(usable >= 10 && usable <= 250):
		return nil, errors.New("reference usable energy must be between 10 and 250 kWh")
	case gross != 0 && !(gross >= usable && gross <= 300):
		return nil, errors.New("reference gross energy must be at least the usable energy and at most 300 kWh")
	}
	return &Reference{Name: name, Source: source, Usable: usable, Gross: gross}, nil
}

// Benchmark relates one estimate to the reference. Ratio is 0 when no benchmark applies.
type Benchmark struct {
	Ratio, Value  float64
	Basis, Reason string
}

func (b Benchmark) Percent() string {
	if b.Ratio == 0 {
		return ""
	}
	return fmt.Sprintf("%.1f%%", 100*b.Ratio)
}

func (r Report) Benchmark(ref *Reference) Benchmark {
	if ref == nil {
		return Benchmark{Reason: "No new-pack reference is configured."}
	}
	basis, value, reason := r.basis()
	if reason != "" {
		return Benchmark{Reason: reason}
	}
	ratio := value / ref.Usable
	if ratio < compatLow || ratio > compatHigh {
		return Benchmark{Reason: fmt.Sprintf("%.1f kWh is outside %.0f–%.0f%% of the reference. "+
			"The reference may not match this pack.", value, 100*compatLow, 100*compatHigh)}
	}
	return Benchmark{Ratio: ratio, Value: value, Basis: basis}
}

func (r Report) basis() (string, float64, string) {
	if r.Start == nil {
		if r.End.Maximum == "" {
			return "", 0, "The snapshot has no gateway maximum."
		}
		v, _ := decimal(r.End.Maximum)
		return "gateway maximum estimate (vehicle-reported)", v, ""
	}
	if r.Manual != nil && r.Manual.Projected != "" {
		v, _ := decimal(r.Manual.Projected)
		return "full-window projection from dashboard readings entered by the user", v, ""
	}
	if r.Projected != "" {
		v, _ := decimal(r.Projected)
		return "full-window projection from the displayed charge", v, ""
	}
	return "", 0, "No full-window projection. It needs a discharge of at least 70 points with a resolved charge window."
}
