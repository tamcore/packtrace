package battery

import (
	"errors"
	"fmt"
	"slices"
)

// minSignals is the number of different signals below which an export never identifies a pack.
const minSignals = 3

// Match compares an import with the current entries of the registry. It decides nothing.
type Match struct {
	Fits     []Fit    // the variants whose mapping can read every file
	Mappings []Ref    // the mappings that can read every file, for an unknown vehicle
	Doubts   []string // differences between two snapshots that only the user can judge

	found []evidence // per file, for Join
}

// Fit holds the evidence for and against one variant in plain words.
type Fit struct {
	Variant
	For, Against []string
	// Beyond says that the export has more channels than the pack.
	Beyond bool

	signals, foreign int  // signals in an accepted and in another unit
	exact            bool // the highest channels equal the declared counts in every file
	named, misnamed  bool // what the connection profile says. Only a hint
}

// detected needs three facts together, because each of them alone also fits other vehicles.
func (f Fit) detected() bool {
	return f.signals >= minSignals && f.foreign == 0 && f.exact && f.named && !f.misnamed
}

// connection reads only a native header. Full validation still runs in gather, even for an unknown profile.
func connection(src string) string {
	if isBRC(src) {
		if b, err := brcHeader(src); err == nil {
			return b.model
		}
	}
	return ""
}

// rulesFor keeps the indexes used by Join. A native layout with its own rules never falls back to another pack.
func (g Registry) rulesFor(src string) []map[string]rule {
	name := connection(src)
	if !slices.ContainsFunc(g.Mappings, func(m Mapping) bool { return m.BRCProfile == name }) {
		name = ""
	}
	sets := make([]map[string]rule, len(g.Mappings))
	for i, m := range g.Mappings {
		if m.BRCProfile == name {
			sets[i], _ = m.compile() // validated in Match
		}
	}
	return sets
}

// Match gathers evidence and rejects files that nothing can read and snapshots that do not belong together.
func (g Registry) Match(files []string) (Match, error) {
	if len(files) < 1 || len(files) > 2 {
		return Match{}, errCount
	}
	if err := validate(g.Mappings, g.Variants); err != nil {
		return Match{}, err
	}
	g = g.Current()
	sets := g.rulesFor(files[0])
	found := make([]evidence, len(files))
	for i, f := range files {
		text, err := prepare(f)
		if err == nil {
			found[i], err = gather(text, sets)
		}
		if err == nil {
			continue
		}
		if len(files) == 2 {
			err = fmt.Errorf("%s file: %w", [...]string{"start", "end"}[i], err)
		}
		return Match{}, err
	}
	if len(files) == 2 && (found[0].recording || found[1].recording) {
		return Match{}, errOneCSV
	}
	return g.compare(found)
}

func (g Registry) compare(found []evidence) (Match, error) {
	m := Match{found: found}
	for i, mapping := range g.Mappings {
		if slices.ContainsFunc(found, func(e evidence) bool { return len(e.coverages[i].fits) == 0 }) {
			continue
		}
		if mapping.LeafLayout() != "" && slices.ContainsFunc(found, func(e evidence) bool {
			fits := e.coverages[i].fits
			return !fits[PackVoltage] && !fits[CellVoltage] && !fits[Temperature]
		}) {
			return Match{}, errLeafReadings
		}
		m.Mappings = append(m.Mappings, mapping.Ref)
		for _, v := range g.Variants {
			if v.Mapping != mapping.Ref {
				continue
			}
			f, err := v.weigh(found, i)
			if err != nil {
				return Match{}, err
			}
			m.Fits = append(m.Fits, f)
		}
	}
	if len(m.Mappings) == 0 {
		return Match{}, errors.New("the two snapshots have no common signals that a profile can read. " +
			"Export both with the same Car Scanner profile, language and units")
	}
	if len(found) == 2 {
		m.Doubts = doubts(found[0], found[1])
	}
	return m, nil
}

// weigh compares every file with one variant, whose mapping has index i.
func (v Variant) weigh(found []evidence, i int) (Fit, error) {
	f := Fit{Variant: v, exact: true, signals: len(found[0].coverages[i].fits)}
	some := false
	for _, e := range found {
		t := e.coverages[i]
		f.signals, f.foreign = min(f.signals, len(t.fits)), max(f.foreign, len(t.misfits))
		beyond, exact := v.counts(t.top)
		f.exact = f.exact && exact
		some = some || beyond == "" && v.CellGroups != nil && t.top[CellVoltage] == *v.CellGroups
		if beyond != "" && !f.Beyond {
			f.Beyond, f.Against = true, append(f.Against, beyond)
		}
		if e.name != "" {
			yes := mentions(e.name, v.Model)
			f.named, f.misnamed = f.named || yes, f.misnamed || !yes
		}
	}
	if f.Beyond && some {
		return f, errors.New("the two snapshots come from different packs, because only one of them has more " +
			"cell groups or temperature sensors than a known pack. Choose two snapshots of the same vehicle")
	}
	f.explain()
	return f, nil
}

// counts compares the highest valid channels with the pack. Missing channels are no contradiction.
func (v Variant) counts(top map[Signal]int) (beyond string, exact bool) {
	exact = v.CellGroups != nil
	for _, c := range []struct {
		name string
		have int
		want *int
	}{{"cell groups", top[CellVoltage], v.CellGroups}, {"temperature sensors", top[Temperature], v.TempSensors}} {
		if c.want == nil {
			continue
		}
		exact = exact && c.have == *c.want
		if c.have > *c.want && beyond == "" {
			beyond = fmt.Sprintf("The export has %s up to %d. This pack has %d.", c.name, c.have, *c.want)
		}
	}
	return beyond, exact
}

func (f *Fit) explain() {
	f.For = append(f.For, fmt.Sprintf("Reads %d battery signals of the export in supported units.", f.signals))
	if f.exact {
		f.For = append(f.For, "The highest channel numbers in the export equal the numbers of this pack.")
	} else if !f.Beyond {
		f.Against = append(f.Against, "The channel numbers in the export do not confirm this pack.")
	}
	if f.misnamed {
		f.Against = append(f.Against, "The connection profile in the export names another vehicle. This is only a hint.")
	} else if f.named {
		f.For = append(f.For, "The connection profile in the export names this model. This is only a hint, "+
			"because one name can cover several packs.")
	}
	if f.foreign > 0 {
		f.Against = append(f.Against, fmt.Sprintf("Signals in another unit than this profile expects: %d.", f.foreign))
	}
}

// doubts lists differences that can have a harmless cause, for example a missing reading.
func doubts(a, b evidence) []string {
	var out []string
	if a.name != "" && b.name != "" && a.name != b.name {
		out = append(out, "The two snapshots name different connection profiles.")
	}
	for i := range a.coverages {
		x, y := a.coverages[i].top[CellVoltage], b.coverages[i].top[CellVoltage]
		if x > 0 && y > 0 && x != y {
			return append(out, fmt.Sprintf("The start snapshot has cell groups up to %d, the end snapshot up to %d.", x, y))
		}
	}
	return out
}

// Suggestion returns the only variant that the evidence points to, or nil.
func (m Match) Suggestion() *Fit {
	for _, good := range []func(Fit) bool{Fit.detected, func(f Fit) bool { return !f.Beyond && !f.misnamed }} {
		i := slices.IndexFunc(m.Fits, good)
		if i < 0 {
			continue
		}
		if slices.ContainsFunc(m.Fits[i+1:], good) {
			return nil
		}
		return &m.Fits[i]
	}
	return nil
}

// Decide applies the matching rule. It reports false when only the user can decide.
func (g Registry) Decide(m Match, remembered *Ref) (Ref, Provenance, bool) {
	if len(m.Doubts) > 0 {
		return Ref{}, "", false
	}
	if remembered != nil {
		return *remembered, Confirmed, !m.contradicts(*remembered)
	}
	s := m.Suggestion()
	if s == nil {
		return Ref{}, "", false
	}
	if s.detected() {
		return s.Ref, Detected, true
	}
	others := slices.ContainsFunc(m.Fits, func(f Fit) bool { return !f.Beyond && f.Ref != s.Ref })
	return s.Ref, ByDefault, !others && s.Ref == g.Default
}

// contradicts reports better evidence for another variant. A connection profile name alone is no contradiction,
// because its text changes between versions of the app.
func (m Match) contradicts(want Ref) bool {
	i := slices.IndexFunc(m.Fits, func(f Fit) bool { return f.Ref == want })
	if i < 0 {
		return true
	}
	f := m.Fits[i]
	return f.Beyond || !f.exact && slices.ContainsFunc(m.Fits, func(o Fit) bool { return o.exact }) ||
		!f.detected() && slices.ContainsFunc(m.Fits, Fit.detected)
}
