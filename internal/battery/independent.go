package battery

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// EnteredLabel stands beside every entry of an independent test.
	EnteredLabel = "Entered by the user, not checked by Packtrace"

	MaxProvider = 80
	MaxMethod   = 160
	MaxWindow   = 80
	MaxOdometer = 2_000_000 // km

	MinHealth, MaxHealth     = 1, 120    // %
	MinCapacity, MaxCapacity = 0.1, 1000 // kWh

	FirstTestDate = "2000-01-01"

	// Decimals is the pattern of a number in the form. It excludes signs, exponents, hexadecimal numbers, NaN and
	// infinity, which strconv accepts, and a comma that can separate thousands.
	Decimals = `\d{1,4}(\.\d{1,3}|,\d{1,2})?`

	// healthTolerance allows for rounded capacities and a rounded percentage on a certificate.
	healthTolerance = 1.0 // percentage points
	// firstTimeZone is the offset of the time zone in which each calendar day starts first.
	firstTimeZone = 14 * time.Hour

	notStated = "Not stated"
)

// Pair is a capacity of one kind in kWh. A nil value is not stated by the provider.
type Pair struct {
	Current, New *float64 `json:",omitempty"`
}

// IndependentTest is a battery test by somebody else, as the user entered it. It is never a result of Packtrace.
type IndependentTest struct {
	Date               string // time.DateOnly, the calendar day at the place of the test
	Provider           string
	Method, Window     string   `json:",omitempty"`
	Odometer           *int     `json:",omitempty"` // km
	Health             *float64 `json:",omitempty"` // % as stated by the provider
	Gross, Net, Usable Pair
}

type kindPair struct {
	kind CapacityKind
	Pair
}

// pairs is ordered from the largest kind to the smallest.
func (t IndependentTest) pairs() [3]kindPair {
	return [...]kindPair{{Gross, t.Gross}, {Net, t.Net}, {Usable, t.Usable}}
}

// LatestTestDate is the calendar day in the time zone that is furthest ahead, so no user is refused the local day.
func LatestTestDate(now time.Time) string { return now.UTC().Add(firstTimeZone).Format(time.DateOnly) }

// Problem is a value that an entry cannot have. Field is its name in the form, for example gross_new.
type Problem struct{ Field, Reason string }

// Check validates a stored entry. It does not use the clock, so that a restore gives the same result on every day.
func (t IndependentTest) Check() error {
	if p := t.Problems(); len(p) > 0 {
		return errors.New(p[0].Reason)
	}
	return nil
}

// Problems lists every value that Check refuses.
func (t IndependentTest) Problems() []Problem {
	var out []Problem
	refuse := func(bad bool, field, format string, args ...any) {
		if bad {
			out = append(out, Problem{field, fmt.Sprintf(format, args...)})
		}
	}
	_, err := time.Parse(time.DateOnly, t.Date)
	refuse(err != nil || t.Date < FirstTestDate, "date", "enter a valid test date from the year 2000 or later")
	refuse(t.Provider == "", "provider", "enter the provider of the test")
	refuse(t.Odometer != nil && (*t.Odometer < 0 || *t.Odometer > MaxOdometer), "odometer",
		"enter an odometer reading between 0 and %d km", MaxOdometer)
	refuse(!within(t.Health, MinHealth, MaxHealth), "health", "enter a state of health between %d and %d %%", MinHealth,
		MaxHealth)
	for _, p := range t.pairs() {
		const reason = "enter a %s capacity %s between %.1f and %d kWh"
		refuse(!within(p.Current, MinCapacity, MaxCapacity), string(p.kind)+"_current", reason, p.kind, "at the test",
			MinCapacity, MaxCapacity)
		refuse(!within(p.New, MinCapacity, MaxCapacity), string(p.kind)+"_new", reason, p.kind, "when new", MinCapacity,
			MaxCapacity)
	}
	for _, s := range [...]struct {
		field, label, text string
		limit              int
	}{{"provider", "provider", t.Provider, MaxProvider}, {"method", "method", t.Method, MaxMethod},
		{"window", "charge window", t.Window, MaxWindow}} {
		if err := checkEntry(s.label, s.text, s.limit); err != nil {
			out = append(out, Problem{s.field, err.Error()})
		}
	}
	return out
}

func within(v *float64, low, high float64) bool { return v == nil || *v >= low && *v <= high }

func checkEntry(label, s string, limit int) error {
	if utf8.RuneCountInString(s) > limit {
		return fmt.Errorf("use at most %d characters for the %s", limit, label)
	}
	odd := func(r rune) bool { return !unicode.IsPrint(r) }
	if !utf8.ValidString(s) || strings.ContainsFunc(s, odd) || strings.TrimSpace(s) != s {
		return fmt.Errorf("use only printable characters for the %s", label)
	}
	return nil
}

func kWh(v float64) string { return number(v, -1) + " " + unitKWh }

func stated(v *float64) string {
	if v == nil {
		return notStated
	}
	return kWh(*v)
}

// Notices names contradictions between the entered values. It never states a corrected or calculated value.
func (t IndependentTest) Notices() []string {
	var out []string
	pairs := t.pairs()
	for _, p := range pairs {
		if t.Health == nil || p.Current == nil || p.New == nil ||
			math.Abs(100**p.Current / *p.New - *t.Health) <= healthTolerance {
			continue
		}
		out = append(out, fmt.Sprintf("The %s capacities %s and %s do not fit the entered state of health of %s%%. "+
			"The provider can use another basis for the percentage.", p.kind, kWh(*p.Current), kWh(*p.New),
			number(*t.Health, -1)))
	}
	for i, large := range pairs {
		for _, small := range pairs[i+1:] {
			out = append(out, disorder("At the test", large.kind, small.kind, large.Current, small.Current)...)
			out = append(out, disorder("When new", large.kind, small.kind, large.New, small.New)...)
		}
	}
	return out
}

func disorder(when string, large, small CapacityKind, a, b *float64) []string {
	if a == nil || b == nil || *a >= *b {
		return nil
	}
	return []string{fmt.Sprintf("%s, %s %s is below %s %s. A %s capacity includes the %s capacity.", when, large,
		kWh(*a), small, kWh(*b), large, small)}
}

// Day is the test date in the format of the reports.
func (t IndependentTest) Day() string {
	d, err := time.Parse(time.DateOnly, t.Date)
	if err != nil {
		return t.Date
	}
	return d.Format("02 Jan 2006")
}

// Details lists the entry as entered and says which values are missing.
func (t IndependentTest) Details() []Line {
	odometer, health := notStated, notStated
	if t.Odometer != nil {
		odometer = fmt.Sprintf("%d km", *t.Odometer)
	}
	if t.Health != nil {
		health = number(*t.Health, -1) + "%"
	}
	return []Line{{"Test date", t.Day()}, {"Provider", t.Provider}, {"Method", cmp.Or(t.Method, notStated)},
		{"Charge window", cmp.Or(t.Window, notStated)}, {"Odometer", odometer}, {"State of health", health}}
}

type CapacityRow struct{ Kind, Current, New string }

// Capacities lists the kinds with at least one entered value.
func (t IndependentTest) Capacities() []CapacityRow {
	var out []CapacityRow
	for _, p := range t.pairs() {
		if p.Current != nil || p.New != nil {
			name := strings.ToUpper(string(p.kind[:1])) + string(p.kind[1:])
			out = append(out, CapacityRow{name, stated(p.Current), stated(p.New)})
		}
	}
	return out
}

// OwnMethod is the exact text that an entry needs for a comparison with a projection of Packtrace.
func OwnMethod() (method, window string) { return counterProjection, displayedWindow }

// Compare sets the entry beside the capacity estimate of a report. Without evidence that both describe the same
// quantity, it returns the reason and false.
func (t IndependentTest) Compare(s Sample) (string, bool) {
	q, ok := s.estimate()
	switch {
	case !ok:
		return "The report has no capacity estimate.", false
	case s.Start != nil && s.Check != nil && s.Check.Status == Inconsistent:
		return "The integrated cross-check of the report is inconsistent.", false
	case q.Kind == Undocumented:
		return "What the vehicle estimate covers is undocumented.", false
	}
	own := Quantity{Unit: unitKWh, Kind: q.Kind, Method: t.Method, Window: t.Window}
	for _, p := range t.pairs() {
		if p.kind == q.Kind && p.Current != nil {
			own.Value = *p.Current
		}
	}
	switch {
	case own.Value == 0:
		return fmt.Sprintf("The report estimates %s capacity. The entry has no %s capacity at the test.", q.Kind,
			q.Kind), false
	case own.Method == "":
		return "The entry does not state the method.", false
	case own.Window == "":
		return "The entry does not state the charge window.", false
	}
	if reason := q.differs(own, "test"); reason != "" {
		return fmt.Sprintf("%s. The report uses: %s, %s.", reason, q.Method, q.Window), false
	}
	return strings.Join(slices.DeleteFunc([]string{
		fmt.Sprintf("Packtrace: %s %s capacity. Entered test: %s.", kWh(q.Value), q.Kind, kWh(own.Value)),
		difference(q.Value, own.Value), s.byUser(), t.elapsed(s), t.driven(s.End), uncertain(q),
	}, func(part string) bool { return part == "" }), " "), true
}

// byUser names what the user added to the figure of the report.
func (s Sample) byUser() string {
	confirmed := s.Selected >= 0 && s.Selected < len(s.Intervals) && s.Intervals[s.Selected].Status == Ambiguous
	switch {
	case s.usesManual():
		return "The Packtrace figure uses the dashboard readings of the user."
	case confirmed:
		return "The user confirmed the interval of the Packtrace figure in spite of open questions."
	}
	return ""
}

func uncertain(q Quantity) string {
	if q.Uncertainty == nil {
		return "No uncertainty is known for either figure."
	}
	return fmt.Sprintf("The uncertainty of the Packtrace figure is ±%s%%. The uncertainty of the entered figure is "+
		"unknown.", number(*q.Uncertainty, -1))
}

// exact removes the floating-point noise of a difference. It keeps more decimals than the form accepts.
func exact(d float64) float64 { return math.Round(d*1e6) / 1e6 }

func difference(own, entered float64) string {
	d := exact(own - entered)
	switch {
	case own == entered:
		return "Both figures are equal."
	case d > 0:
		return "The Packtrace figure is " + kWh(d) + " higher."
	}
	return "The Packtrace figure is " + kWh(-d) + " lower."
}

func (t IndependentTest) elapsed(s Sample) string {
	text := t.days(s)
	if s.Corrected != "" {
		text += " The user entered the capture date of the report."
	}
	return text
}

func (t IndependentTest) days(s Sample) string {
	tested, errTest := time.Parse(time.DateOnly, t.Date)
	captured, known := s.Moment()
	if errTest != nil || !known {
		return "The report has no capture time, so the difference in time is unknown."
	}
	days, side := int(captured.Truncate(24*time.Hour).Sub(tested).Hours()/24), "after"
	switch {
	case days == 0:
		return "Packtrace measured on the day of the test."
	case days < 0:
		days, side = -days, "before"
	}
	unit := "days"
	if days == 1 {
		unit = "day"
	}
	return fmt.Sprintf("Packtrace measured %d %s %s the test.", days, unit, side)
}

func (t IndependentTest) driven(p Point) string {
	at, err := strconv.ParseFloat(p.Distance, 64)
	if t.Odometer == nil || err != nil {
		return "An odometer reading is missing, so the difference in distance is unknown."
	}
	entered := float64(*t.Odometer)
	d := exact(at - entered)
	switch {
	case at == entered:
		return "Both have the same odometer reading."
	case d > 0:
		return "The odometer showed " + number(d, -1) + " km more than at the test."
	}
	return "The odometer showed " + number(-d, -1) + " km less than at the test."
}
