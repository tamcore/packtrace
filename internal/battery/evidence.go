package battery

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
)

// item is one labelled value of an export, before any mapping.
type item struct{ label, value, unit string }

// coverage says what one mapping can read in one file. Numbered channels count as one signal.
type coverage struct {
	fits, misfits map[Signal]bool
	top           map[Signal]int // highest channel with a valid reading
	complaint     string
}

// evidence is what one file says about the vehicle. coverages has one entry per mapping of the registry.
type evidence struct {
	name      string // the connection profile named in a snapshot or a native recording
	recording bool
	coverages []coverage
}

// kind is the signal without its channel number.
func (s Signal) kind() Signal {
	switch {
	case s > Temperature:
		return Temperature
	case s > CellVoltage:
		return CellVoltage
	}
	return s
}

func (t *coverage) add(r rule, it item) {
	if _, numeric := decimal(it.value); !numeric {
		return
	}
	kind := r.signal.kind()
	if !slices.Contains(r.units, unitName(it.unit)) {
		t.misfits[kind] = true
		if t.complaint == "" {
			t.complaint = fmt.Sprintf("“%s” needs %s", it.label, strings.Join(r.units, " or "))
		}
		return
	}
	if _, valid := r.decode(it.value, it.unit); valid {
		t.fits[kind] = true
		t.top[kind] = max(t.top[kind], int(r.signal-kind))
	}
}

const profileLine = "Selected connection profile:"

// gather compares a file with the labels, units and ranges of every rule set.
func gather(src string, sets []map[string]rule) (evidence, error) {
	header, _, _ := strings.Cut(src, "\n")
	e := evidence{recording: isRecording(header), coverages: make([]coverage, len(sets))}
	for i := range sets {
		e.coverages[i] = coverage{fits: map[Signal]bool{}, misfits: map[Signal]bool{}, top: map[Signal]int{}}
	}
	visit := func(it item) {
		for i, rules := range sets {
			if r, known := rules[it.label]; known {
				e.coverages[i].add(r, it)
			}
		}
	}
	if isBRC(src) {
		if b, err := brcHeader(src); err == nil {
			e.name = strings.Join(words(b.model), " ")
		}
	}
	if e.recording {
		if err := tabular(src, header, visit); err != nil {
			return e, err
		}
		return e, e.readable()
	}
	for line := range strings.SplitSeq(src, "\n") {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, profileLine); ok && e.name == "" {
			e.name = strings.Join(words(name), " ")
		}
		if key, val, ok := strings.Cut(line, ": "); ok {
			raw, unit, _ := strings.Cut(squash(val), " ")
			visit(item{squash(key), raw, unit})
		}
	}
	return e, e.readable()
}

// tabular visits every value of a recording.
func tabular(src, header string, visit func(item)) error {
	reader, cols, wide, err := table(src, header)
	if err != nil {
		return err
	}
	heads := make([]item, len(cols))
	for i, c := range cols {
		heads[i].label, heads[i].unit = splitUnit(c)
	}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errMalformed
		}
		if !wide {
			visit(item{squash(row[1]), row[2], row[3]})
			continue
		}
		for i, h := range heads[1:] {
			visit(item{h.label, row[i+1], h.unit})
		}
	}
}

// readable explains why no mapping can read the file.
func (e evidence) readable() error {
	if slices.ContainsFunc(e.coverages, func(t coverage) bool { return len(t.fits) > 0 }) {
		return nil
	}
	i := slices.IndexFunc(e.coverages, func(t coverage) bool { return len(t.misfits) > 0 })
	if i < 0 {
		return errNoReadings
	}
	return fmt.Errorf("the export has known battery signals, but none in a supported unit. For example, %s. "+
		"Change the units in Car Scanner and export again", e.coverages[i].complaint)
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// mentions reports whether a profile name contains every word of a model.
func mentions(name, model string) bool {
	have, want := words(name), words(model)
	return len(want) > 0 && !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(have, w) })
}
