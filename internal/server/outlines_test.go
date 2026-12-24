package server

import (
	"reflect"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func confirmedBy(p store.Past) store.Past {
	p.Entry = marked(p.Entry, p.Confirmed)
	return p
}

// fromResult calculates a sample from the complete result, which the trend loads only if it must.
func fromResult(t *testing.T, db *store.Store, v store.Vehicle, p store.Past) battery.Report {
	t.Helper()
	var err error
	if p.Entry, _, err = db.Get(t.Context(), v, p.ID, false); err != nil {
		t.Fatal(err)
	}
	p = confirmedBy(p)
	if n := completed(p); n >= 0 {
		if p.Report, err = p.Select(n); err != nil {
			t.Fatal(err)
		}
	}
	if d, ok := p.Readings[selection(p.Entry)]; ok && p.Start != nil && p.Energy != "" {
		if p.Report, err = p.WithDashboard(d, p.Profile); err != nil {
			t.Fatal(err)
		}
	}
	return p.Report
}

func TestHistoryPagesUseTheSavedValues(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	v, _ := store.VehicleFor(testVIN)
	for _, name := range []string{"snapshot.txt", "drive.csv", "midtrip.csv", "reset.csv"} {
		imported(t, h, c, fixture(t, name))
	}
	doubtful, conflict := imported(t, h, c, fixture(t, "duplicates.csv")), imported(t, h, c, fixture(t, "conflict.csv"))
	check(t, h, confirmForm(c, doubtful+"/intervals", bounds(t, "false")), 303)
	check(t, h, confirmForm(c, conflict+"/dashboard", conflictForm(t, 2, "12")), 303)
	past, _, err := db.Past(t.Context(), v, trendReports)
	if err != nil || len(past) != 6 {
		t.Fatal(len(past), err)
	}
	selected, complete := 0, make([]battery.Sample, len(past))
	for i, p := range past {
		if completed(confirmedBy(p)) >= 0 {
			selected++
		}
		got, err := appServer{db: db}.sampled(t.Context(), v, p)
		complete[i] = got
		complete[i].Report = fromResult(t, db, v, p)
		if want := complete[i].Reduced(); err != nil || !reflect.DeepEqual(got.Report, want) {
			t.Errorf("%s: %v\n%+v\nwant\n%+v", p.Label(), err, got.Report, want)
		}
	}
	if selected == 0 {
		t.Error("no report needs the result of one interval")
	}
	sameComparisons(t, db, v, complete)
}

func sameComparisons(t *testing.T, db *store.Store, v store.Vehicle, complete []battery.Sample) {
	t.Helper()
	past, _, err := db.Past(t.Context(), v, trendReports)
	if err != nil {
		t.Fatal(err)
	}
	list, err := appServer{db: db}.samples(t.Context(), v, past)
	if err != nil {
		t.Fatal(err)
	}
	usable := 60.0
	test := battery.IndependentTest{Date: "2026-05-04", Usable: battery.Pair{Current: &usable}}
	test.Method, test.Window = battery.OwnMethod()
	found, reasons := compare(test, list)
	wantFound, wantReasons := compare(test, complete)
	if len(found) == 0 || !reflect.DeepEqual(found, wantFound) || !reflect.DeepEqual(reasons, wantReasons) {
		t.Error(found, reasons, "want", wantFound, wantReasons)
	}
}

func TestTrendSurvivesADeletedReport(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	v, _ := store.VehicleFor(testVIN)
	path := imported(t, h, c, fixture(t, "duplicates.csv"))
	check(t, h, confirmForm(c, path+"/intervals", bounds(t, "false")), 303)
	past, _, err := db.Past(t.Context(), v, trendReports)
	if err != nil || len(past) != 1 || completed(confirmedBy(past[0])) < 0 {
		t.Fatal(past, err)
	}
	if _, err = db.Remove(t.Context(), v, reportID(path), store.ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	if s, err := (appServer{db: db}).sampled(t.Context(), v, past[0]); err != nil || s.Energy != "" {
		t.Error("a deleted report has figures", s.Energy, err)
	}
}
