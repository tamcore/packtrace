package battery

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// samplesOf returns one sample for each fixture, some of them twice, and two recordings without a shown interval.
func samplesOf(t *testing.T) []Sample {
	t.Helper()
	p := shipped(t, ByHand)
	var out []Sample
	add := func(name string, r Report) {
		out = append(out, Sample{ID: fmt.Sprint(len(out)), Label: name, Engine: "test@1", Profile: p, Report: r,
			Imported: time.Date(2026, 2, 1, 0, len(out), 0, 0, time.UTC)})
	}
	for files := range strings.FieldsSeq("snapshot.txt start.txt,end.txt drive.csv midtrip.csv midtrip.csv charge.csv " +
		"conflict.csv duplicates.csv reset.csv parking.csv") {
		var raw []string
		for f := range strings.SplitSeq(files, ",") {
			b, err := os.ReadFile("../../testdata/" + f)
			if err != nil {
				t.Fatal(err)
			}
			raw = append(raw, string(b))
		}
		r, err := Shipped.Analyze(raw, p)
		if err != nil {
			t.Fatal(files, err)
		}
		add(files, r)
	}
	add("unshown", logged(-1, drain(100, 110), drain(120, 172)))
	add("unshown again", logged(-1, drain(100, 110), drain(120, 172)))
	confirmed := out[7].Report
	confirmed.Intervals = slices.Clone(confirmed.Intervals)
	for i := range confirmed.Intervals {
		confirmed.Intervals[i].Confirmed = confirmed.Intervals[i].Status == Ambiguous
	}
	add("confirmed", confirmed)
	return out
}

// shownBy is everything that the trend page takes from the groups.
func shownBy(gs []Group) []string {
	var out []string
	for _, g := range gs {
		out = append(out, fmt.Sprintf("%s|%s|%+v", g.Name, g.Note, g.Lows))
		for _, r := range g.Rows {
			out = append(out, fmt.Sprintf("%s|%s|%+v|%v|%v|%v|%v", r.Path(), r.When(), r.Cells, r.Twins, r.Details(),
				r.Warnings(), r.Conditions(true)))
		}
		for _, s := range g.Series {
			out = append(out, fmt.Sprintf("%v|%s|%s|%d", s.Figure, s.Window, s.Methods, len(s.Points)))
		}
	}
	return out
}

func TestTrendNeedsOnlyTheOutlines(t *testing.T) {
	full := samplesOf(t)
	reduced := slices.Clone(full)
	for i := range reduced {
		b, err := json.Marshal(reduced[i].Reduced())
		if err != nil {
			t.Fatal(err)
		}
		var r Report
		if err = json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		reduced[i].Report = r
		for _, iv := range r.Intervals {
			if iv.Result != nil {
				t.Fatal("an outline has a result")
			}
		}
	}
	want, got := shownBy(Trend(full)), shownBy(Trend(reduced))
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("\n%s\nwant\n%s", got[i], want[i])
		}
	}
	twins := 0
	for _, g := range Trend(reduced) {
		for _, r := range g.Rows {
			twins += len(r.Twins)
		}
	}
	if twins < 4 {
		t.Error("the fixtures compare no recordings", twins)
	}
}

func TestReducedKeepsWhatDecidesAboutAnInterval(t *testing.T) {
	for _, s := range samplesOf(t) {
		r := s.Reduced()
		for i, iv := range s.Intervals {
			short := r.Intervals[i]
			if short.Selectable() != iv.Selectable() || short.Selectable() && short.Contradictory() != iv.Contradictory() ||
				short.From != iv.From || short.To != iv.To || short.SOCFrom != iv.SOCFrom || short.SOCTo != iv.SOCTo {
				t.Errorf("%s: interval %d", s.Label, i)
			}
			if _, err := r.Select(i); iv.Result != nil && err == nil {
				t.Error("an outline has no figures to select")
			}
		}
		if again := r.Reduced(); !reflect.DeepEqual(again, r) {
			t.Error(s.Label, "changes when it is reduced again")
		}
	}
}

// A saved result must not change. Only an outline has counters.
func TestCountersAreNotInASavedResult(t *testing.T) {
	for _, s := range samplesOf(t) {
		for _, iv := range s.Intervals {
			if iv.Counters != nil {
				t.Fatal(s.Label)
			}
		}
	}
}
