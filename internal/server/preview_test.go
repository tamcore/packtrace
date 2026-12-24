package server

import (
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	previewTitle = "<small>Recalculated preview</small>"
	savedTitle   = "<small>Saved report</small>"
	otherNotice  = "Another interval"
)

// savedAs stores a report whose analysis differs from what this version calculates.
func savedAs(t *testing.T, db *store.Store, src string, change func(*battery.Report)) string {
	t.Helper()
	r, err := battery.Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	change(&r)
	v, _ := store.VehicleFor(testVIN)
	id, err := db.Save(t.Context(), v, time.Now(), r, automatic(t), []string{src}, "")
	if err != nil {
		t.Fatal(err)
	}
	return "/reports/" + id
}

func automatic(t *testing.T) battery.Profile {
	t.Helper()
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPreviewIsNamedAndChangesNothing(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "midtrip.csv"))
	before, raw := entry(t, db, path)
	report, trend, history := page(t, h, c, path), page(t, h, c, "/trend"), page(t, h, c, "/")
	contains(t, report, savedTitle, "Download the saved report", "Škoda Enyaq, automatic default, not confirmed",
		"Analyzed with Packtrace dev")
	preview := page(t, h, c, path+"/latest")
	contains(t, preview, previewTitle, "Download the recalculated preview", "Back to the saved report",
		"Opening or downloading this new analysis changes nothing", "Battery over time")
	for _, body := range []string{report, preview} {
		if strings.Contains(body, "dev@unknown") {
			t.Error("shows the build string")
		}
	}
	for _, p := range []string{"/pdf", "/pdf?sanitized=1", "/latest/pdf", "/latest/pdf?sanitized=1"} {
		check(t, h, visit(path+p, c), 200)
	}
	after, now := entry(t, db, path)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(raw, now) {
		t.Error("the stored report changed")
	}
	if page(t, h, c, path) != report || page(t, h, c, "/trend") != trend || page(t, h, c, "/") != history {
		t.Error("the preview changed another page")
	}
}

func TestEditsNameTheirScope(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "duplicates.csv"))
	pair := check(t, h, upload(t, c, fixture(t, "start.txt"), fixture(t, "end.txt")), 303).Header().Get("Location")
	for _, p := range []string{path, path + "/latest"} {
		contains(t, page(t, h, c, p), "Changes the name of the saved report", "It belongs to the saved report",
			"only for the same interval under the same rules ("+battery.Algorithm+")")
	}
	contains(t, page(t, h, c, pair+"/latest"), "for the saved report, the recalculated preview")
	before, _ := entry(t, db, path)
	check(t, h, rename(c, path, "Commute"), 303)
	check(t, h, confirmForm(c, path+"/captured", url.Values{"captured": {"2026-02-03"}}), 303)
	after, _ := entry(t, db, path)
	if after.Name != "Commute" || after.Corrected != "2026-02-03" {
		t.Fatal(after.Name, after.Corrected)
	}
	after.Name, after.Corrected = before.Name, before.Corrected
	if !reflect.DeepEqual(before, after) {
		t.Error("an edit changed the analysis")
	}
}

func TestReadableProvenance(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, uploadAs(t, c, "unknown", fixture(t, "midtrip.csv")), 303).Header().Get("Location")
	contains(t, page(t, h, c, path), "Unknown vehicle · Analyzed with", "Technical details",
		"<dt>Commit</dt><dd>unknown</dd>", "<dt>Interval rules</dt><dd>"+battery.Algorithm+"</dd>")
}

var switchLink = regexp.MustCompile(`href="(/reports/[^"]*)">(?:Recalculate|← Back to the saved report)<`)

// switched follows the link to the other analysis.
func switched(t *testing.T, body string) string {
	t.Helper()
	m := switchLink.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no link to the other analysis")
	}
	return m[1]
}

func TestSwitchKeepsIntervalByBounds(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	// The saved analysis lacks the first interval, so equal indexes name different intervals.
	path := savedAs(t, db, fixture(t, "midtrip.csv"), func(r *battery.Report) {
		r.Intervals = r.Intervals[1:]
		short, err := r.Select(0)
		if err != nil {
			t.Fatal(err)
		}
		*r = short
	})
	saved := page(t, h, c, path)
	contains(t, saved, "Interval 1 of 2")
	latest := page(t, h, c, switched(t, saved))
	contains(t, latest, previewTitle, "Interval 2 of 3", "/latest/pdf?interval=1")
	back := page(t, h, c, switched(t, latest))
	contains(t, back, savedTitle, "Interval 1 of 2")
	if strings.Contains(latest+back, otherNotice) {
		t.Error("reports a change without one")
	}
	first := page(t, h, c, switched(t, page(t, h, c, path+"/latest?interval=0")))
	contains(t, first, "Interval 1 of 2", otherNotice, "0:00:00 – 1:00:00", "1:00:00 – 1:20:00")
}

func TestSwitchTellsWhenIntervalIsNotShown(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	open := imported(t, h, c, fixture(t, "duplicates.csv"))
	if strings.Contains(page(t, h, c, switched(t, page(t, h, c, open))), otherNotice) {
		t.Error("both analyses show no interval")
	}
	path := savedAs(t, db, fixture(t, "duplicates.csv"), func(r *battery.Report) {
		r.Intervals[0].Status = battery.Accepted
		short, err := r.Select(0)
		if err != nil {
			t.Fatal(err)
		}
		*r = short
	})
	latest := page(t, h, c, switched(t, page(t, h, c, path)))
	contains(t, latest, otherNotice, "This one shows no interval", "Confirm and select")
	contains(t, page(t, h, c, switched(t, latest)), otherNotice, "The other analysis shows no interval")
	contains(t, page(t, h, c, path+"?was=0.001-900"), otherNotice)
	for _, bad := range []string{"x", "5-1", "NaN-NaN", "1-Inf", "-", "<b>-2"} {
		if strings.Contains(page(t, h, c, path+"?was="+url.QueryEscape(bad)), otherNotice) {
			t.Errorf("accepts %q", bad)
		}
	}
}

// The figures and their limits come before the actions. The state and a change of the interval stay above the figures.
func TestValuesComeBeforeActions(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "midtrip.csv"))
	for url, state := range map[string]string{path: savedTitle, path + "/latest": previewTitle} {
		body := page(t, h, c, url+"?was=0-1800")
		last := 0
		for _, part := range []string{state, "<h1>", `href="#downloads"`, `<p class="hint">`, otherNotice, `class="metrics"`,
			"<h2>Quality summary</h2>", `<h2 class="tools" id="downloads">Download the `, "Private PDF", "Omits the report name",
			`<h2 class="tools">Edit the saved report</h2>`, "Changes the name of the saved report", `id="name"`,
			"It belongs to the saved report", `id="captured"`, `id="conditions"`, `id="limits"`, "Technical details"} {
			at := strings.Index(body, part)
			if at < last {
				t.Errorf("%s: %q is missing or too early", url, part)
			}
			last = max(at, last)
		}
	}
}

func TestMovedNamesSmallChanges(t *testing.T) {
	contains(t, moved("0-60", "0-60.2"), "The bounds of the interval 0:00:00 – 0:01:00 differ by less than one second")
	contains(t, moved("0-60", "0-61"), "The other analysis shows 0:00:00 – 0:01:00. This one shows 0:00:00 – 0:01:01.")
}
