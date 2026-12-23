package server

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const chargeFile = "charge.csv"

var firstVersion = battery.Ref{ID: "skoda-enyaq-77", Version: 1}

// A profile remembered before the update still names the same vehicle, so nobody has to answer again.
func TestRememberedOldVersionUsesNewest(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	v, _ := store.VehicleFor(testVIN)
	if err := db.Remember(t.Context(), c.Value, v, time.Now(), firstVersion); err != nil {
		t.Fatal(err)
	}
	home := page(t, h, c, "/")
	contains(t, home, "remembered profile <b>"+defaultProfile+"</b>: Škoda Enyaq, 77 kWh", "Clear remembered profile")
	if strings.Contains(home, "does not contain this profile") {
		t.Error("the old version looks unknown")
	}
	for _, name := range []string{"snapshot.txt", startFile, chargeFile} {
		e, _ := entry(t, db, imported(t, h, c, fixture(t, name)))
		if e.Profile.Variant.String() != defaultProfile || e.Profile.Provenance != battery.Confirmed {
			t.Errorf("%s: %+v", name, e.Profile)
		}
	}
	check(t, h, uploadAs(t, c, askFirst, fixture(t, "snapshot.txt")), 303)
	review := page(t, h, c, reviewPath)
	contains(t, review, "Remembered")
	if n := strings.Count(review, "Škoda Enyaq, 77 kWh"); n != 1 || strings.Contains(review, "Profile conflict") {
		t.Errorf("the review lists the vehicle %d times", n)
	}
	if ref, err := db.Preference(t.Context(), v); err != nil || ref == nil || *ref != firstVersion {
		t.Error("an import changed the preference", ref, err)
	}
}

// A form from before the update can still name the old version.
func TestSelectedOldVersionUsesNewest(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, uploadAs(t, c, firstVersion.String(), fixture(t, chargeFile)), 303).Header().Get("Location")
	if e, _ := entry(t, db, path); e.Profile.Variant.String() != defaultProfile ||
		e.Profile.Provenance != battery.ByHand {
		t.Fatalf("%+v", e.Profile)
	}
	contains(t, page(t, h, c, path), "Charge cross-check", "120 A, charging")
}

func TestFormsListEachVehicleOnce(t *testing.T) {
	h, _ := app(t)
	home := page(t, h, login(t, h, testVIN), "/")
	for _, id := range []string{"profile", "remember"} {
		_, list, _ := strings.Cut(home, `<select id="`+id+`"`)
		list, _, _ = strings.Cut(list, "</select>")
		if strings.Count(list, "Škoda") != 1 || !strings.Contains(list, `value="`+defaultProfile+`"`) {
			t.Errorf("%s: %s", id, list)
		}
	}
}

// A saved report keeps its version. Its recalculation applies new evidence, but no new signal.
func TestSavedOldVersionRecalculates(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	src := fixture(t, chargeFile)
	then := battery.Shipped
	then.Directions = nil
	p, err := then.Apply(firstVersion, battery.Confirmed)
	if err != nil {
		t.Fatal(err)
	}
	r, err := then.Analyze([]string{src}, p)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := store.VehicleFor(testVIN)
	id, err := db.Save(t.Context(), v, time.Now(), r, p, []string{src}, "")
	if err != nil {
		t.Fatal(err)
	}
	const profile = "skoda-enyaq-77@1 with signal mapping skoda-enyaq-en@1"
	path := "/reports/" + id
	before, again := page(t, h, c, path), page(t, h, c, path+"/latest")
	contains(t, before, profile, "−120 A in the export, direction unknown")
	contains(t, again, profile, "Start 120 A, charging")
	if strings.Contains(before+again, "Charge cross-check") {
		t.Error("a released mapping reads Ah counters")
	}
	if page(t, h, c, path) != before {
		t.Error("the recalculation changed the saved report")
	}
	if e, raw := entry(t, db, path); e.Profile.Variant != firstVersion || !slices.Equal(raw, []string{src}) {
		t.Errorf("%+v", e.Profile)
	}
}
