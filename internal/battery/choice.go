package battery

import (
	"errors"
	"fmt"
	"slices"
)

// Provenance says how a report got its profile. It never claims that the profile is right.
type Provenance string

const (
	Legacy    Provenance = "legacy"  // saved before reports recorded a profile
	ByDefault Provenance = "default" // nobody chose it and nothing checked it against the export
	Detected  Provenance = "detected"
	Confirmed Provenance = "confirmed" // a user accepted it, for one import or as the vehicle's preference
	ByHand    Provenance = "manual"
	// Unidentified marks an import without a vehicle variant. Its profile has a mapping, but no pack.
	Unidentified Provenance = "unknown"
)

var origins = map[Provenance]string{
	ByDefault: "Automatic default: neither detected from the export nor confirmed for this vehicle.",
	Detected:  "Detected from the export. No user confirmed it.",
	Confirmed: "A user confirmed this profile. Packtrace did not verify it.",
	ByHand:    "A user selected this profile. Packtrace did not verify it.",
}

var certainty = map[Provenance]string{
	ByDefault: "automatic default, not confirmed",
	Detected:  "detected in the export, not confirmed",
	Confirmed: "confirmed by a user",
	ByHand:    "selected by a user",
}

// ErrUnknownProfile reports a variant or mapping that this build does not contain.
var ErrUnknownProfile = errors.New("unknown vehicle profile")

// Profile is the snapshot stored with a report. A nil Capacity means that the variant has no net reference.
type Profile struct {
	Variant, Mapping Ref
	Capacity         *Capacity
	Provenance       Provenance
}

// Check rejects a snapshot that is incomplete or that assigns a model to a legacy report.
func (p Profile) Check() error {
	if p.Provenance == Legacy {
		if p != (Profile{Provenance: Legacy}) {
			return errors.New("a legacy report has no model")
		}
		return nil
	}
	if p.Provenance == Unidentified {
		if p.Variant != (Ref{}) || p.Capacity != nil {
			return errors.New("an unknown vehicle has no variant and no capacity")
		}
		return p.Mapping.check(false)
	}
	if origins[p.Provenance] == "" {
		return errors.New("unknown profile provenance")
	}
	if err := errors.Join(p.Variant.check(false), p.Mapping.check(false)); err != nil {
		return err
	}
	if p.Capacity == nil {
		return nil
	}
	if p.Capacity.Kind != Net || p.Capacity.Unit != unitKWh {
		return errors.New("a stored capacity must be a net kWh value")
	}
	return checkCapacities([]Capacity{*p.Capacity})
}

// size is the net new-pack energy that limits plausible figures, or zero. Before reports stored a profile, all
// limits were those of one pack.
func (p Profile) size() float64 {
	switch {
	case p.Provenance == Legacy:
		return limitsPack
	case p.Capacity == nil:
		return 0
	}
	return p.Capacity.Value
}

// Line describes the profile for the HTML page and the PDF.
func (p Profile) Line() Line {
	text := "No profile is stored with this report. The vehicle model and pack are unknown."
	if p.Variant != (Ref{}) {
		text = fmt.Sprintf("%s with signal mapping %s. %s", p.Variant, p.Mapping, origins[p.Provenance])
	}
	if p.Provenance == Unidentified {
		text = fmt.Sprintf("Imported without a vehicle profile. The vehicle model, pack, capacity and expected channel "+
			"numbers are unknown. Signal mapping %s read the values. Nobody verified it for this vehicle.", p.Mapping)
	}
	return Line{"Profile", text}
}

// Registry holds the profiles a server can use. Default applies when a vehicle has no preference.
type Registry struct {
	Mappings []Mapping
	Variants []Variant
	Default  Ref
	// Directions names the current channels of a mapping version whose sign a real recording confirmed during
	// charging and discharging. A declared sign alone is no evidence, so reports then state no direction.
	Directions map[Ref][]Signal
}

// Shipped is the registry of this build.
var Shipped = Registry{Mappings: mappings, Variants: variants, Default: defaultVariant, Directions: directions}

// Find looks up a variant by its "id@version" name.
func (g Registry) Find(name string) (Variant, bool) {
	i := slices.IndexFunc(g.Variants, func(v Variant) bool { return v.String() == name })
	if i < 0 {
		return Variant{}, false
	}
	return g.Variants[i], true
}

// Apply takes the snapshot of a variant for a new report.
func (g Registry) Apply(want Ref, how Provenance) (Profile, error) {
	v, ok := g.Find(want.String())
	if !ok {
		return Profile{}, fmt.Errorf("%w %s", ErrUnknownProfile, want)
	}
	return Profile{Variant: v.Ref, Mapping: v.Mapping, Capacity: v.reference(), Provenance: how}, nil
}

// Describe names the vehicle of a stored profile and says how sure that is.
func (g Registry) Describe(p Profile) string {
	switch {
	case p.Provenance == Unidentified:
		if name := p.Mapping.LeafLayout(); name != "" {
			return name + " recording, unknown pack"
		}
		return "Unknown vehicle"
	case p.Variant == (Ref{}):
		return "No vehicle profile stored"
	}
	name := p.Variant.String()
	if v, ok := g.Find(name); ok {
		name = v.Make + " " + v.Model
	}
	return name + ", " + certainty[p.Provenance]
}

// Unidentified returns the profile for an unknown vehicle that a mapping can read.
func (g Registry) Unidentified(mapping Ref) (Profile, error) {
	return g.Reusable(Profile{Mapping: mapping, Provenance: Unidentified})
}

func (g Registry) mapping(want Ref) (Mapping, bool) {
	return mappingFor(g.Mappings, Variant{Mapping: want})
}

// reference is the net value in kWh. Other kinds describe other quantities and never replace it.
func (v Variant) reference() *Capacity {
	for _, c := range v.Capacities {
		if c.Kind == Net && c.Unit == unitKWh {
			return &c
		}
	}
	return nil
}

// Reusable returns the profile for a recalculation. A legacy report gets the only rules that existed before
// profiles were recorded, as an unconfirmed default and never as its stored profile.
func (g Registry) Reusable(p Profile) (Profile, error) {
	if p.Provenance == Legacy {
		return g.Apply(legacyVariant, ByDefault)
	}
	if p.Provenance == Unidentified {
		if _, ok := g.mapping(p.Mapping); !ok {
			return Profile{}, fmt.Errorf("%w with signal mapping %s", ErrUnknownProfile, p.Mapping)
		}
		return p, nil
	}
	if v, ok := g.Find(p.Variant.String()); !ok || v.Mapping != p.Mapping {
		return Profile{}, fmt.Errorf("%w %s with signal mapping %s", ErrUnknownProfile, p.Variant, p.Mapping)
	}
	return p, nil
}

// Analyze reads the files with exactly the variant and mapping of p.
func (g Registry) Analyze(files []string, p Profile) (Report, error) {
	p, err := g.Reusable(p)
	if err != nil {
		return Report{}, err
	}
	m, _ := g.mapping(p.Mapping)
	if m.BRCProfile != "" && (len(files) != 1 || connection(files[0]) != m.BRCProfile) {
		return Report{}, errors.New("this mapping requires a native recording with the matching connection profile")
	}
	if p.Provenance == Unidentified {
		return observe(files, m)
	}
	rules, err := resolve(g.Mappings, g.Variants, p.Variant)
	if err != nil {
		return Report{}, err
	}
	rules.directions = g.Directions[p.Mapping]
	return analyze(files, rules)
}

// observe reads the files without any expectation about the pack. Evidence for a mapping does not cover an unknown
// vehicle, so its currents have no direction and its counters stay unverified.
func observe(files []string, m Mapping) (Report, error) {
	rules, err := m.compile()
	if err != nil {
		return Report{}, err
	}
	r, err := analyze(files, &profile{rules: rules, signs: m.signs(), unknown: true})
	if err == nil && m.LeafLayout() != "" {
		return leafReport(r)
	}
	return r, err
}
