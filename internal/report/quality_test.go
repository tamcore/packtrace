package report

import (
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

var (
	inPage  = regexp.MustCompile(`href="#([^"]*)"`)
	pageIDs = regexp.MustCompile(` id="([^"]*)"`)
)

func captured(re *regexp.Regexp, s string) map[string]int {
	out := map[string]int{}
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		out[m[1]]++
	}
	return out
}

func qualityEntries(t *testing.T) map[string]store.Entry {
	t.Helper()
	last, err := analyze(t, "conflict.csv").Select(2)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]store.Entry{
		"complete": confirmed(t, "constant.csv"), "rounded": confirmed(t, "rounded.txt"),
		"partial": confirmed(t, "snapshot.txt"), "contradictory": entry(last),
		"two files": entry(pair(t, "conflict-start.txt", "conflict-end.txt")),
		"ambiguous": entry(analyze(t, "duplicates.csv")), "legacy": legacyEntry(t), "no profile": unknownEntry(t),
		"no energy": noCounters(t), "one signal": fewSignals(t), "many warnings": longEntry(t), "large": largeEntry(t),
	}
}

// The summary must have the same words in every format, stand on the first PDF page and link to existing sections.
func TestQualitySummaryInHTMLAndPDF(t *testing.T) {
	for name, e := range qualityEntries(t) {
		page := htmlOf(e)
		ids := captured(pageIDs, page)
		for id := range captured(inPage, page) {
			if ids[id] != 1 {
				t.Errorf("%s: %d sections with the id %q", name, ids[id], id)
			}
		}
		if at := strings.Index(page, "Quality summary"); at < strings.Index(page, `class="metrics"`) ||
			at > strings.Index(page, "Test conditions") {
			t.Errorf("%s: the summary is not between the headline and the details", name)
		}
		texts := []string{"Quality summary", battery.QualityNote}
		for _, f := range e.Quality() {
			texts = append(texts, f.Label+": "+f.Text)
			if !strings.Contains(strings.ReplaceAll(page, "</a>", ""), f.Label+"</dt><dd>"+f.Text+"</dd>") {
				t.Errorf("%s: HTML lacks %q", name, f)
			}
		}
		checkFirstPage(t, name, e, texts)
	}
}

func checkFirstPage(t *testing.T, name string, e store.Entry, texts []string) {
	t.Helper()
	for _, sanitized := range []bool{false, true} {
		b, err := PDF(e, sanitized)
		if err != nil {
			t.Fatal(err)
		}
		first, _ := split(boxes(t, b)[0])
		all := squeeze(strings.Join(first, ""))
		for _, s := range texts {
			if !strings.Contains(all, printed(e, s)) {
				t.Errorf("%s sanitized=%v: first page lacks %q", name, sanitized, s)
			}
		}
	}
}

func TestGatewayMaximumIsVehicleEstimate(t *testing.T) {
	for format, text := range formats(t, confirmed(t, "rounded.txt")) {
		if !strings.Contains(strings.ToLower(text), squeeze("gateway maximum (vehicle estimate)")) {
			t.Errorf("%s does not say who states the maximum", format)
		}
	}
}

var (
	statedTotal = regexp.MustCompile(`\dof(\d|the)`)
	gridParts   = regexp.MustCompile(`(?s)<div class="grid".*?</details>`)
)

// A grid of fixed size proves no total. The readings, their marks and the stored report stay the same.
func TestTotalNeedsStoredProfile(t *testing.T) {
	known := confirmed(t, "snapshot.txt")
	start := known.End
	known.Start = &start
	grids := gridParts.FindAllString(htmlOf(known), -1)
	if len(grids) != 4 {
		t.Fatalf("%d maps with their tables", len(grids))
	}
	for format, text := range formats(t, known) {
		headings := 1
		if strings.Contains(text, "Startingreadings") {
			headings = 2
		}
		for _, want := range []string{"93of96", "24of24"} {
			if n := strings.Count(strings.ReplaceAll(text, "Readingsfrom"+want, ""), want); n != headings {
				t.Errorf("%s: a known profile states %s in %d headings", format, want, n)
			}
		}
	}
	for _, p := range []battery.Profile{{Provenance: battery.Legacy},
		{Provenance: battery.Unidentified, Mapping: battery.Shipped.Mappings[0].Ref}} {
		e := known
		e.Profile = p
		for format, text := range formats(t, e) {
			if found := statedTotal.FindAllString(text, -1); found != nil {
				t.Errorf("%s: %s states a total: %q", p.Provenance, format, found)
			}
			if !strings.Contains(text, squeeze("no declared number of groups")) {
				t.Errorf("%s: %s does not say that the number is unknown", p.Provenance, format)
			}
		}
		if !slices.Equal(gridParts.FindAllString(htmlOf(e), -1), grids) {
			t.Errorf("%s: the maps or tables changed", p.Provenance)
		}
		if e.End.Cells.Open || e.Start.Cells.Open || !reflect.DeepEqual(e.Report, known.Report) {
			t.Errorf("%s: rendering changed the report", p.Provenance)
		}
	}
}

func TestEverySectionOfTheSummaryExists(t *testing.T) {
	ids := captured(pageIDs, htmlOf(entry(analyze(t, "conflict.csv"))))
	for _, id := range []string{"intervals", "limits", "checks", "conditions"} {
		if ids[id] != 1 {
			t.Errorf("%d sections %q in %v", ids[id], id, slices.Sorted(maps.Keys(ids)))
		}
	}
}

// lowestLine returns the lower edge of the content above the footer.
func lowestLine(page []box) float64 {
	lowest := 0.0
	for _, b := range page {
		if pageNumber.MatchString(b.text) {
			break
		}
		lowest = max(lowest, b.bottom)
	}
	return lowest
}

func TestChargeSlightlyAboveFullIsStatedOnce(t *testing.T) {
	src := strings.Replace(fixtures(t, "constant.csv")[0], "Display;100.0;", "Display;100.03;", 1)
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.Confirmed)
	if err != nil {
		t.Fatal(err)
	}
	for format, text := range formats(t, profiled(t, p, src)) {
		if n := strings.Count(text, squeeze("slightly above 100%")); n != 1 || !strings.Contains(text, "72.00") {
			t.Errorf("%s states the higher charge %d times", format, n)
		}
	}
}
