package server

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/ui"
)

// testFormLimit fits every field at its maximum length with each character percent-encoded.
const testFormLimit = 8192

var decimal = regexp.MustCompile("^" + battery.Decimals + "$")

// formOrder is the order of the fields on the page.
var formOrder = []string{"date", "provider", "odometer", "method", "window", "health", "gross_current", "gross_new",
	"net_current", "net_new", "usable_current", "usable_new"}

type fieldReader struct {
	form     url.Values
	problems []battery.Problem
}

func (f *fieldReader) text(name string) string { return strings.TrimSpace(f.form.Get(name)) }

func (f *fieldReader) fail(field, format string, args ...any) {
	f.problems = append(f.problems, battery.Problem{Field: field, Reason: fmt.Sprintf(format, args...)})
}

// choice reads a text together with its answer. Only the answer "own" gives the text that a comparison needs.
func (f *fieldReader) choice(name, label, own string) string {
	text, answer := f.text(name), f.form.Get(name+ui.ChoiceSuffix)
	switch {
	case text != "" && (answer == ui.ChoiceNone || answer == ui.ChoiceOwn):
		f.fail(name, "remove this text, or select “Text from the certificate” for the %s", label)
	case answer == ui.ChoiceOwn:
		return own
	case text == "" && answer == ui.ChoiceOther:
		f.fail(name, "enter the text for the %s, or select another answer", label)
	case text == own:
		f.fail(name, "this is the %s of Packtrace. If the certificate describes it, remove this text and select “Same as "+
			"Packtrace”", label)
	}
	return text
}

// number returns nil for an empty field, so that a missing value never becomes zero.
func (f *fieldReader) number(name, label string) *float64 {
	s := f.text(name)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || !decimal.MatchString(s) {
		f.fail(name, "enter the %s as a number, for example 75.5. Use up to 3 digits after a point or 2 after a "+
			"comma", label)
		return nil
	}
	return &v
}

func (f *fieldReader) odometer() *int {
	s := f.text("odometer")
	if s == "" {
		return nil
	}
	v, err := strconv.ParseUint(s, 10, 31)
	if err != nil {
		f.fail("odometer", "enter the odometer reading as a whole number of kilometers")
		return nil
	}
	return new(int(v))
}

func (f *fieldReader) pair(kind battery.CapacityKind) battery.Pair {
	label := string(kind) + " capacity"
	return battery.Pair{Current: f.number(string(kind)+"_current", label+" at the test"),
		New: f.number(string(kind)+"_new", label+" when new")}
}

// parseTest returns the problems in the order of the page, at most one for each field.
func parseTest(form url.Values, now time.Time) (battery.IndependentTest, []battery.Problem) {
	f := fieldReader{form: form}
	method, window := battery.OwnMethod()
	t := battery.IndependentTest{Date: f.text("date"), Provider: f.text("provider"),
		Method: f.choice("method", "method", method), Window: f.choice("window", "charge window", window),
		Odometer: f.odometer(), Health: f.number("health", "state of health"),
		Gross: f.pair(battery.Gross), Net: f.pair(battery.Net), Usable: f.pair(battery.Usable)}
	f.problems = append(f.problems, t.Problems()...)
	if t.Date > battery.LatestTestDate(now) {
		f.fail("date", "the test date is in the future")
	}
	slices.SortStableFunc(f.problems, func(a, b battery.Problem) int {
		return cmp.Compare(slices.Index(formOrder, a.Field), slices.Index(formOrder, b.Field))
	})
	return t, slices.CompactFunc(f.problems, func(a, b battery.Problem) bool { return a.Field == b.Field })
}

// testFields is the inverse of parseTest.
func testFields(t battery.IndependentTest) url.Values {
	form := url.Values{"date": {t.Date}, "provider": {t.Provider}}
	method, window := battery.OwnMethod()
	for name, s := range map[string]struct{ text, own string }{"method": {t.Method, method},
		"window": {t.Window, window}} {
		switch s.text {
		case "":
		case s.own:
			form.Set(name+ui.ChoiceSuffix, ui.ChoiceOwn)
		default:
			form.Set(name+ui.ChoiceSuffix, ui.ChoiceOther)
			form.Set(name, s.text)
		}
	}
	set := func(name string, v *float64) {
		if v != nil {
			form.Set(name, strconv.FormatFloat(*v, 'f', -1, 64))
		}
	}
	if t.Odometer != nil {
		form.Set("odometer", strconv.Itoa(*t.Odometer))
	}
	set("health", t.Health)
	for kind, p := range map[battery.CapacityKind]battery.Pair{battery.Gross: t.Gross, battery.Net: t.Net,
		battery.Usable: t.Usable} {
		set(string(kind)+"_current", p.Current)
		set(string(kind)+"_new", p.New)
	}
	return form
}
