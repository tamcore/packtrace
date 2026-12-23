package battery

import (
	"encoding/csv"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	maxColumns     = 2048
	daySeconds     = 24 * 3600.0
	midnightWindow = 1800.0 // s on each side of midnight
)

// entry is one recorded sample in either layout.
type entry struct {
	rule                    rule
	time, name, value, unit string
}

// column is a mapped signal of a wide recording.
type column struct {
	entry
	index int
}

// rows yields the rows of a recording until io.EOF.
type rows interface{ Read() ([]string, error) }

// feed passes the samples of one row to the recorder.
type feed func(r *recorder, row []string) error

var wideHeader = regexp.MustCompile(`(?i)^"?time"?([,;])`)

func isRecording(header string) bool {
	if isBRC(header) {
		return true
	}
	upper := strings.ToUpper(header)
	return wideHeader.MatchString(header) || strings.Contains(upper, "PID") && strings.Contains(upper, "VALUE")
}

func layout(src, header string, p *profile) (rows, feed, error) {
	reader, cols, wide, err := table(src, header)
	if err != nil {
		return nil, nil, err
	}
	if b, ok := reader.(*brcReader); ok {
		return b, b.feed, nil
	}
	if wide {
		return reader, wideForm(cols, p), nil
	}
	return reader, longForm, nil
}

// table opens a recording, reads its header and reports whether it has the wide layout. A native recording has rows
// like the long layout.
func table(src, header string) (rows, []string, bool, error) {
	if isBRC(src) {
		b, err := openBRC(src)
		return b, nil, false, err
	}
	reader := csv.NewReader(strings.NewReader(src))
	reader.ReuseRecord = true
	wide := wideHeader.FindStringSubmatch(header)
	if wide != nil && wide[1] == ";" || wide == nil && strings.Count(header, ";") > strings.Count(header, ",") {
		reader.Comma = ';'
	}
	if crowded(src, byte(reader.Comma)) {
		return nil, nil, false, fmt.Errorf("too many CSV columns. The limit is %d", maxColumns)
	}
	cols, err := reader.Read()
	if err != nil {
		return nil, nil, false, errors.New("invalid CSV header")
	}
	if wide == nil {
		err = checkLong(cols)
	}
	return reader, cols, wide != nil, err
}

// crowded finds a record above the column limit before the CSV reader allocates its fields.
func crowded(src string, comma byte) bool {
	fields, quoted := 1, false
	for i := range len(src) {
		switch c := src[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '\n':
			fields = 1
		case c == comma:
			if fields++; fields > maxColumns {
				return true
			}
		}
	}
	return false
}

func checkLong(cols []string) error {
	if len(cols) < 4 {
		return errors.New("invalid CSV header")
	}
	for i, want := range []string{"SECONDS", "PID", "VALUE", "UNITS"} {
		if !strings.EqualFold(strings.TrimSpace(cols[i]), want) {
			return errors.New("expected SECONDS, PID, VALUE, UNITS")
		}
	}
	return nil
}

func longForm(r *recorder, row []string) error {
	name := squash(row[1])
	rule, ok := r.cur.rules[name]
	if !ok {
		return nil
	}
	return r.ingest(entry{rule, row[0], name, row[2], row[3]}, seconds)
}

func seconds(s string) (float64, error) {
	at, valid := decimal(s)
	if !valid {
		return 0, errOrder
	}
	return at, nil
}

// wideForm reads mapped columns only. An empty cell is a missing sample.
func wideForm(cols []string, p *profile) feed {
	var mapped []column
	for i, head := range cols[1:] {
		name, unit := splitUnit(head)
		if rule, ok := p.rules[name]; ok {
			mapped = append(mapped, column{entry{rule: rule, name: name, unit: unit}, i + 1})
		}
	}
	return func(r *recorder, row []string) error {
		for _, c := range mapped {
			c.time, c.value = row[0], row[c.index]
			if strings.TrimSpace(c.value) == "" {
				continue
			}
			if err := r.ingest(c.entry, timeOfDay); err != nil {
				return err
			}
		}
		return nil
	}
}

// splitUnit takes the last parenthesized group as the unit, because the export always appends one.
// Earlier groups belong to the label, for example "Total accumulated charge (kWh) (kWh)".
func splitUnit(head string) (string, string) {
	head = squash(head)
	i := strings.LastIndex(head, "(")
	if i < 0 || !strings.HasSuffix(head, ")") {
		return head, ""
	}
	return strings.TrimSpace(head[:i]), head[i+1 : len(head)-1]
}

// timeOfDay divides whole nanoseconds, so the result equals the same time parsed from decimal seconds.
func timeOfDay(s string) (float64, error) {
	t, err := time.Parse(time.TimeOnly, strings.TrimSpace(s))
	if err != nil {
		return 0, errors.New("expected times as HH:MM:SS")
	}
	h, m, sec := t.Clock()
	return float64(int64(h*3600+m*60+sec)*1e9+int64(t.Nanosecond())) / 1e9, nil
}

// dayClock turns recorded times into nondecreasing elapsed seconds across at most one midnight.
type dayClock struct{ last, offset float64 }

func (d *dayClock) elapsed(t float64) (float64, bool) {
	switch {
	case d.offset == 0 && t < d.last:
		if !beforeMidnight(d.last) || !afterMidnight(t) {
			return 0, false
		}
		d.offset = daySeconds
	case d.offset > 0 && (t < d.last || t >= daySeconds || afterMidnight(d.last) && beforeMidnight(t)):
		return 0, false
	}
	d.last = t
	return t + d.offset, true
}

func beforeMidnight(t float64) bool { return t >= daySeconds-midnightWindow && t < daySeconds }

func afterMidnight(t float64) bool { return t >= 0 && t < midnightWindow }
