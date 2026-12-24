package report

import (
	"bytes"
	"compress/zlib"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func analyze(t *testing.T, name string) battery.Report {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := battery.Analyze([]string{string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPDF(t *testing.T) {
	for _, name := range []string{"drive.csv", "snapshot.txt"} {
		b, err := PDF(store.Entry{Alias: "Test", Report: analyze(t, name)}, false)
		if err != nil || !bytes.HasPrefix(b, []byte("%PDF-")) || !bytes.Contains(b, []byte("%%EOF")) {
			t.Fatal(err)
		}
	}
}

var streamPattern = regexp.MustCompile(`(?s)stream\r?\n(.*?)\nendstream`)

// offsets are byte positions and lengths, which can equal any searched number.
var offsets = regexp.MustCompile(`(?m)^\d{10} \d{5} [fn] ?$|^startxref\n\d+$|/Length \d+`)

// pdfText inflates every content stream so tests can search the drawn strings and metadata.
func pdfText(t *testing.T, b []byte) string {
	t.Helper()
	var out strings.Builder
	for _, m := range streamPattern.FindAllSubmatch(b, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			continue
		}
		plain, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(plain)
	}
	return out.String() + offsets.ReplaceAllString(string(b), "")
}

func checkSanitizedFooters(t *testing.T, pdf []byte, kind string) {
	t.Helper()
	for i, page := range boxes(t, pdf) {
		_, footer := split(page)
		if len(footer) != 2 || footer[1] != kind+"   /   Sanitized copy" {
			t.Errorf("page %d has the footer %q", i+1, footer)
		}
	}
}

func TestSanitizedPDF(t *testing.T) {
	manual, err := pair(t, "conflict-start.txt", "conflict-end.txt").WithDashboard(battery.Dashboard{Start: 100, End: 12},
		battery.Profile{Provenance: battery.Legacy})
	if err != nil {
		t.Fatal(err)
	}
	reports := map[string]battery.Report{"drive.csv": analyze(t, "drive.csv"), "snapshot.txt": analyze(t, "snapshot.txt"),
		"constant.csv": analyze(t, "constant.csv"), "dashboard": manual, "long": longEntry(t).Report,
		"conditions": fullEntry(t).Report, "two": pair(t, "start.txt", "end.txt")}
	for name, r := range reports {
		e := store.Entry{Alias: "VIN ending 7K9W", Name: "Weekend Anna",
			Created: time.Date(2031, 5, 4, 3, 2, 1, 0, time.UTC), Report: r}
		full, err := PDF(e, false)
		if err != nil {
			t.Fatal(err)
		}
		if text := pdfText(t, full); !strings.Contains(text, "7K9W") || !strings.Contains(text, "2031") ||
			!strings.Contains(text, "Weekend Anna") {
			t.Fatal("text extraction does not see identifiers in the full report")
		}
		clean, err := PDF(e, true)
		if err != nil {
			t.Fatal(err)
		}
		text := pdfText(t, clean)
		if !strings.Contains(text, "Sanitized") || !strings.Contains(text, r.Kind) ||
			!strings.Contains(text, "Validation and limits") || !strings.Contains(text, "No benchmark") {
			t.Fatal("sanitized report lacks its label or content")
		}
		secret := []string{"Weekend", "Anna", "7K9W", "VIN", "2031", "May", "Odometer", " km", "77 kWh",
			"Capture time", "time zone", "2000-0", "10:00:00", "12:00:00",
			time.Now().UTC().Format("20060102")}
		if r.End.Distance != "" {
			secret = append(secret, r.End.Distance)
		}
		for _, s := range secret {
			if strings.Contains(text, s) {
				t.Errorf("%s: sanitized PDF contains %q", name, s)
			}
		}
		checkSanitizedFooters(t, clean, r.Kind)
	}
}

func pair(t *testing.T, a, b string) battery.Report {
	t.Helper()
	files := make([]string, 0, 2)
	for _, name := range []string{a, b} {
		raw, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, string(raw))
	}
	r, err := battery.Analyze(files)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func render(t *testing.T, r battery.Report) string {
	t.Helper()
	b, err := PDF(store.Entry{Alias: "Test", Report: r}, false)
	if err != nil {
		t.Fatal(err)
	}
	return pdfText(t, b)
}

// Gateway estimates of 73 and 50 kWh both fit a 77 kWh pack loosely. Neither may get a percentage or a reserve.
func TestNoBenchmarkForOverlappingEstimates(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/rounded.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{string(raw), strings.Replace(string(raw), "73000 Wh", "50000 Wh", 1)} {
		r, err := battery.Analyze([]string{src})
		if err != nil {
			t.Fatal(err)
		}
		for _, sanitized := range []bool{false, true} {
			b, err := PDF(store.Entry{Alias: "Overlap", Report: r}, sanitized)
			if err != nil {
				t.Fatal(err)
			}
			text := pdfText(t, b)
			if !strings.Contains(text, "No benchmark") {
				t.Fatal("missing no-benchmark notice")
			}
			for _, bad := range []string{"94.8%", "64.9%", "77 kWh", "reserves of"} {
				if strings.Contains(text, bad) {
					t.Errorf("%s: PDF shows %q", r.End.Maximum, bad)
				}
			}
		}
	}
}

func TestPDFValidation(t *testing.T) {
	for _, name := range []string{"rounded.txt", "midtrip.csv"} {
		s := render(t, analyze(t, name))
		for _, want := range []string{"Validation and limits", "No benchmark", "Energy window"} {
			if !strings.Contains(s, want) {
				t.Errorf("%s: missing %q", name, want)
			}
		}
		if strings.Contains(s, "77 kWh") {
			t.Errorf("%s: fixed reference still shown", name)
		}
	}
	s := render(t, analyze(t, "constant.csv"))
	for _, want := range []string{"Integrated cross-check", "Consistent", "Recharge losses"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	r, err := pair(t, "conflict-start.txt", "conflict-end.txt").WithDashboard(battery.Dashboard{Start: 100, End: 12},
		battery.Profile{Provenance: battery.Legacy})
	if err != nil {
		t.Fatal(err)
	}
	if s = render(t, r); !strings.Contains(s, "Charge channels") || !strings.Contains(s, "BMS 24.0%") {
		t.Error("channel provenance missing")
	}
}

func TestPDFLargerPackWarning(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/rounded.txt")
	if err != nil {
		t.Fatal(err)
	}
	r, err := battery.Analyze([]string{string(raw) + "\n[8C.BMS] HV Battery cell voltage #108: 4.90 V" +
		"\n[8C.BMS] HV Battery temp point 1: 20 ℃\n[8C.BMS] HV Battery temp point 25: 90 ℃"})
	if err != nil {
		t.Fatal(err)
	}
	s := render(t, r)
	for _, want := range []string{"expects 96 cell groups. The export has 1 more, up to number 108",
		"expects 24 temperature sensors. The export has 1 more, up to number 25"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(s, "4.900") || strings.Contains(s, "90.00") {
		t.Error("extra channel shown as a reading")
	}
}

func TestPDFShowsStoredProfile(t *testing.T) {
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	for want, profile := range map[string]battery.Profile{
		"neither detected from the export":    p,
		"The vehicle model and pack are unkn": {Provenance: battery.Legacy},
	} {
		for _, sanitized := range []bool{false, true} {
			b, err := PDF(store.Entry{Report: analyze(t, "snapshot.txt"), Profile: profile}, sanitized)
			if err != nil {
				t.Fatal(err)
			}
			if text := pdfText(t, b); !strings.Contains(text, want) || strings.Contains(text, "77 kWh") {
				t.Errorf("sanitized=%v: missing %q or shows a capacity", sanitized, want)
			}
		}
	}
}

// A saved report has the times of excluded readings in a finished text.
func TestSanitizedPDFHasNoTimeOfDay(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/midtrip.csv")
	if err != nil {
		t.Fatal(err)
	}
	evening := regexp.MustCompile(`(?m)^\d+`).ReplaceAllStringFunc(string(raw), func(s string) string {
		at, _ := strconv.Atoi(s)
		return strconv.Itoa(at + 63720) // 17:42:00
	})
	r := analyzeText(t, evening)
	r.Misread = []string{"1 displayed charge reading was excluded as wrongly decoded: 5.0% at 17:51:00. No estimate."}
	for sanitized, want := range map[bool][]string{false: {"(17:42:00 ", "5.0% at 17:51:00. No"},
		true: {"(0:00:00 ", "5.0%. No"}} {
		text := bodyText(t, store.Entry{Alias: "VIN ending 0001", Report: r}, sanitized)
		for _, s := range want {
			if !strings.Contains(text, drawnAs(s)) {
				t.Errorf("sanitized=%v: PDF lacks %q", sanitized, s)
			}
		}
		if sanitized && regexp.MustCompile(`1[789]:\d\d:\d\d`).MatchString(text) {
			t.Error("the sanitized PDF shows the time of day")
		}
	}
}
