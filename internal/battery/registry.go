package battery

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Ref names one immutable registry entry. A changed meaning needs a new version beside the old one.
type Ref struct {
	ID      string
	Version int
}

func (r Ref) String() string { return fmt.Sprintf("%s@%d", r.ID, r.Version) }

// Sign relates a source value to the canonical sign of its signal.
type Sign string

const (
	Same       Sign = "same"
	Opposite   Sign = "opposite"
	Unverified Sign = "unverified" // only for SecondCurrent, which no calculation reads
)

// Mapping translates the labels of one export layout. A signal without an entry is unavailable, never zero.
type Mapping struct {
	Ref
	Sources []Source
	// BRCProfile restricts generic labels to this exact native connection profile.
	BRCProfile string `json:",omitzero"`
}

// Source maps alternative labels to one signal. Min and Max limit the value in canonical unit and sign.
// Numbered signals treat each label as a prefix for 1 to Channels, zero-padded to Digits.
// Over is for a displayed charge that the app calculates in steps. A value above Max by less than Over counts as Max.
type Source struct {
	Signal   Signal
	Labels   []string
	Units    []string
	Sign     Sign
	Min, Max float64
	Channels int
	Digits   int
	Over     float64 `json:",omitzero"` // the digests of older entries do not contain it
}

// Variant describes one vehicle and pack. Nil and empty optional fields mean unknown.
type Variant struct {
	Ref
	Make, Model string
	Years       *Years
	Pack        string
	Mapping     Ref
	CellGroups  *int
	TempSensors *int
	Capacities  []Capacity
}

type Years struct{ From, To int }

type CapacityKind string

const (
	Gross        CapacityKind = "gross"
	Net          CapacityKind = "net"    // net capacity as stated by the manufacturer
	Usable       CapacityKind = "usable" // only if the source defines the usable window
	Nominal      CapacityKind = "nominal"
	Undocumented CapacityKind = "undocumented" // never a basis for a relative figure
)

// Capacity is one attributed new-pack reference in kWh or Ah.
type Capacity struct {
	Value  float64
	Unit   string
	Kind   CapacityKind
	Source string
}

type rule struct {
	signal   Signal
	units    []string
	flip     bool
	min, max float64
	over     float64
}

// profile is a variant with its mapping, ready to decode readings.
type profile struct {
	rules        map[string]rule
	signs        map[Signal]Sign // as declared, for normalization
	cells, temps *int
	directions   []Signal // currents whose sign a recording confirmed for this mapping
	unknown      bool     // the vehicle has no variant, so nobody verified the mapping for it
	size         float64  // net kWh of the new pack, zero when unknown
}

// span is a numbered signal with the count that the variant declares.
type span struct {
	base  Signal
	name  string
	count *int
}

func (p *profile) spans() [2]span {
	return [2]span{{CellVoltage, "cell groups", p.cells}, {Temperature, "temperature sensors", p.temps}}
}

// reads reports whether the mapping has a source for every signal.
func (p *profile) reads(signals ...Signal) bool {
	found := map[Signal]bool{}
	for _, r := range p.rules {
		found[r.signal] = true
	}
	return !slices.ContainsFunc(signals, func(s Signal) bool { return !found[s] })
}

// beyond reports a numbered channel above the declared count.
func (p *profile) beyond(s Signal) bool {
	for _, n := range p.spans() {
		if n.count != nil && s > n.base+Signal(*n.count) && s <= n.base+maxChannels {
			return true
		}
	}
	return false
}

var standard = sync.OnceValues(func() (*profile, error) { return resolve(mappings, variants, defaultVariant) })

func resolve(ms []Mapping, vs []Variant, want Ref) (*profile, error) {
	if err := validate(ms, vs); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(vs, func(v Variant) bool { return v.Ref == want })
	if i < 0 {
		return nil, fmt.Errorf("unknown vehicle variant %s", want)
	}
	v := vs[i]
	m, _ := mappingFor(ms, v)
	rules, err := m.compile()
	p := &profile{rules: rules, signs: m.signs(), cells: v.CellGroups, temps: v.TempSensors}
	if c := v.reference(); c != nil {
		p.size = c.Value
	}
	return p, err
}

// Name describes the variant for people.
func (v Variant) Name() string {
	name := v.Make + " " + v.Model
	if v.Pack != "" {
		name += ", " + v.Pack
	}
	return name
}

func mappingFor(ms []Mapping, v Variant) (Mapping, bool) {
	i := slices.IndexFunc(ms, func(m Mapping) bool { return m.Ref == v.Mapping })
	if i < 0 {
		return Mapping{}, false
	}
	return ms[i], true
}

func validate(ms []Mapping, vs []Variant) error {
	seen := map[Ref]bool{}
	for _, m := range ms {
		if err := m.check(seen[m.Ref]); err != nil {
			return fmt.Errorf("mapping %s: %w", m.Ref, err)
		}
		seen[m.Ref] = true
	}
	clear(seen)
	for _, v := range vs {
		m, ok := mappingFor(ms, v)
		if !ok {
			return fmt.Errorf("variant %s: unknown mapping %s", v.Ref, v.Mapping)
		}
		if err := v.check(m, seen[v.Ref]); err != nil {
			return fmt.Errorf("variant %s: %w", v.Ref, err)
		}
		seen[v.Ref] = true
	}
	return checkVersions(vs)
}

var stableID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (r Ref) check(taken bool) error {
	switch {
	case !stableID.MatchString(r.ID):
		return errors.New("ID must use lower-case words joined by hyphens")
	case r.Version < 1:
		return errors.New("version must be at least 1")
	case taken:
		return errors.New("defined twice")
	}
	return nil
}

func (m Mapping) check(taken bool) error {
	if err := m.Ref.check(taken); err != nil {
		return err
	}
	if len(m.Sources) == 0 {
		return errors.New("no signals")
	}
	_, err := m.compile()
	return err
}

// compile expands every accepted label, so any two labels that could match the same reading collide here.
func (m Mapping) compile() (map[string]rule, error) {
	rules, seen := map[string]rule{}, map[Signal]bool{}
	for _, s := range m.Sources {
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("signal %d: %w", s.Signal, err)
		}
		if seen[s.Signal] {
			return nil, fmt.Errorf("signal %d mapped twice", s.Signal)
		}
		seen[s.Signal] = true
		for name, r := range s.expand() {
			if name == "" || name != squash(name) || strings.Contains(name, ": ") {
				return nil, fmt.Errorf("label %q cannot match an export", name)
			}
			if _, taken := rules[name]; taken {
				return nil, fmt.Errorf("conflicting alias %q", name)
			}
			rules[name] = r
		}
	}
	return rules, nil
}

func (m Mapping) signs() map[Signal]Sign {
	out := map[Signal]Sign{}
	for _, s := range m.Sources {
		out[s.Signal] = s.Sign
	}
	return out
}

// expand yields every label of a source with its rule.
func (s Source) expand() iter.Seq2[string, rule] {
	return func(yield func(string, rule) bool) {
		r := rule{signal: s.Signal, units: s.Units, flip: s.Sign == Opposite, min: s.Min, max: s.Max,
			over: s.Over}
		for _, label := range s.Labels {
			if s.Channels == 0 && !yield(label, r) {
				return
			}
			for i := range s.Channels {
				r.signal = s.Signal + Signal(i+1)
				if !yield(fmt.Sprintf("%s%0*d", label, s.Digits, i+1), r) {
					return
				}
			}
		}
	}
}

func squash(label string) string { return strings.Join(strings.Fields(label), " ") }

func (s Source) check() error {
	q, ok := quantities[s.Signal]
	switch {
	case !ok:
		return errors.New("unknown signal")
	case len(s.Labels) == 0:
		return errors.New("no source label")
	case len(s.Units) == 0:
		return errors.New("no accepted unit")
	case q.numbered != (s.Channels > 0) || s.Channels < 0 || s.Channels > maxChannels || s.Digits < 0 || s.Digits > 3:
		return errors.New("channel numbering does not fit the signal")
	}
	for _, u := range s.Units {
		if units[u].base != q.unit {
			return fmt.Errorf("unit %q does not convert to %s", u, q.unit)
		}
	}
	return cmp.Or(s.checkRange(q), s.checkSign(q.signed))
}

func (s Source) checkRange(q quantity) error {
	if !(s.Min < s.Max && s.Min >= q.min && s.Max <= q.max) {
		return errors.New("range is empty or does not fit the canonical unit and sign")
	}
	if !(s.Over >= 0 && s.Over <= 1) || s.Over > 0 && s.Signal != SoCDisplay {
		return errors.New("only a displayed charge can have a step above its range, of at most 1 point")
	}
	return nil
}

func (s Source) checkSign(signed bool) error {
	known := s.Sign == Same || s.Sign == Opposite || s.Sign == Unverified && s.Signal == SecondCurrent
	if signed && !known {
		return errors.New("sign convention is missing or unverified")
	}
	if !signed && s.Sign != "" {
		return errors.New("signal has no sign convention")
	}
	return nil
}

func (v Variant) check(m Mapping, taken bool) error {
	if err := v.Ref.check(taken); err != nil {
		return err
	}
	if v.Make == "" || v.Model == "" {
		return errors.New("make and model are required")
	}
	if v.Years != nil && (v.Years.From < 1990 || v.Years.To < v.Years.From) {
		return errors.New("model years are out of order")
	}
	if !fits(v.CellGroups, m, CellVoltage) {
		return errors.New("expected cell groups do not fit the mapping")
	}
	if !fits(v.TempSensors, m, Temperature) {
		return errors.New("expected temperature sensors do not fit the mapping")
	}
	return checkCapacities(v.Capacities)
}

// fits accepts an unknown count and a count whose channels the mapping does not read at all.
func fits(count *int, m Mapping, signal Signal) bool {
	if count == nil {
		return true
	}
	i := slices.IndexFunc(m.Sources, func(s Source) bool { return s.Signal == signal })
	return *count > 0 && *count <= maxChannels && (i < 0 || *count <= m.Sources[i].Channels)
}

func checkCapacities(cs []Capacity) error {
	for i, c := range cs {
		switch {
		case !(c.Value > 0 && c.Value < inf) || c.Unit != unitKWh && c.Unit != unitAh:
			return errors.New("capacity needs a positive value in kWh or Ah")
		case !slices.Contains([]CapacityKind{Gross, Net, Usable, Nominal, Undocumented}, c.Kind) || c.Source == "":
			return errors.New("capacity needs a kind and a source")
		case slices.ContainsFunc(cs[:i], func(o Capacity) bool { return o.Kind == c.Kind && o.Unit == c.Unit }):
			return fmt.Errorf("two values for %s capacity in %s", c.Kind, c.Unit)
		}
	}
	return nil
}
