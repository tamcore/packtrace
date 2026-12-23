package server

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// testFormLimit fits every field at its maximum length with each character percent-encoded.
const testFormLimit = 8192

// decimal excludes signs, exponents, hexadecimal numbers, NaN and infinity, which strconv accepts.
var decimal = regexp.MustCompile(`^\d{1,4}(\.\d{1,3})?$`)

type fieldReader struct {
	form url.Values
	err  error
}

func (f *fieldReader) text(name string) string { return strings.TrimSpace(f.form.Get(name)) }

func (f *fieldReader) fail(format string, args ...any) {
	if f.err == nil {
		f.err = fmt.Errorf(format, args...)
	}
}

// number returns nil for an empty field, so that a missing value never becomes zero.
func (f *fieldReader) number(name, label string) *float64 {
	s := f.text(name)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !decimal.MatchString(s) {
		f.fail("enter the %s as a number, for example 75.5", label)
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
		f.fail("enter the odometer reading as a whole number of kilometers")
		return nil
	}
	return new(int(v))
}

func (f *fieldReader) pair(kind battery.CapacityKind) battery.Pair {
	label := string(kind) + " capacity"
	return battery.Pair{Current: f.number(string(kind)+"_current", label), New: f.number(string(kind)+"_new", label)}
}

func parseTest(form url.Values, now time.Time) (battery.IndependentTest, error) {
	f := fieldReader{form: form}
	t := battery.IndependentTest{Date: f.text("date"), Provider: f.text("provider"), Method: f.text("method"),
		Window: f.text("window"), Odometer: f.odometer(), Health: f.number("health", "state of health"),
		Gross: f.pair(battery.Gross), Net: f.pair(battery.Net), Usable: f.pair(battery.Usable)}
	if f.err != nil {
		return t, f.err
	}
	if err := t.Check(); err != nil {
		return t, err
	}
	if t.Date > battery.LatestTestDate(now) {
		return t, errors.New("the test date is in the future")
	}
	return t, nil
}

// testFields is the inverse of parseTest.
func testFields(t battery.IndependentTest) url.Values {
	form := url.Values{"date": {t.Date}, "provider": {t.Provider}, "method": {t.Method}, "window": {t.Window}}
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
