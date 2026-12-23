package server

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

const fieldWithout = "without"

// atRest is a short recording of a parked car, which has nothing to measure.
func atRest(t *testing.T, minute int) string {
	t.Helper()
	const three = "[8C.BMS] State of charge Display;80;%\n#;[8C.BMS] Total accumulated charge (kWh);2000;kWh\n" +
		"#;[8C.BMS] Total accumulated discharge (kWh);-3000;kWh\n"
	rows := strings.ReplaceAll("#;"+three, "#", "0") + strings.ReplaceAll("#;"+three, "#", "20")
	rec := brctest.FromLong(rows, recorded.Add(time.Duration(minute)*time.Minute))
	rec.VIN = testVIN
	return rec.BRC()
}

// withoutBattery is an intact recording that contains only other signals.
func withoutBattery(t *testing.T, minute int) string {
	t.Helper()
	rec := brctest.FromLong("0;Vehicle speed;30;km/h\n5;Vehicle speed;31;km/h\n",
		recorded.Add(time.Duration(minute)*time.Minute))
	rec.VIN = testVIN
	return rec.BRC()
}

// restReason is the text of the analysis, which the pages must show as it is.
func restReason(t *testing.T) string {
	t.Helper()
	_, err := battery.Analyze([]string{atRest(t, 0)})
	if err == nil {
		t.Fatal("the recording is usable")
	}
	return strings.TrimSuffix(html.EscapeString(err.Error()), ".")
}

func leave(c *http.Cookie, id, profile string, places ...string) *http.Request {
	return confirmForm(c, reviewPath, url.Values{"id": {id}, fieldAction: {saveAction}, fieldProfile: {profile},
		fieldWithout: places})
}

// asksBatch drops an archive that needs an answer and returns the session, the ID and the page.
func asksBatch(t *testing.T, h http.Handler, src string) (*http.Cookie, string, string) {
	t.Helper()
	w := check(t, h, dropped(t, src), http.StatusSeeOther)
	if to := w.Header().Get("Location"); to != reviewPath {
		t.Fatal("no question", to)
	}
	c := cookieOf(t, w, cookieName)
	body := page(t, h, c, reviewPath)
	return c, importID.FindStringSubmatch(body)[1], body
}

func TestBadRecordingNeedsConfirmation(t *testing.T) {
	h, db := app(t)
	src := zipped(tripAt(t, testVIN, 0).BRC(), withoutBattery(t, 7), tripAt(t, testVIN, 1).BRC(), atRest(t, 2))
	c, id, body := asksBatch(t, h, src)
	contains(t, body, "Recording 2 of 4, started 2026-02-03 10:07:00", "no supported battery readings",
		"Recording 4 of 4, started 2026-02-03 10:02:00",
		restReason(t), "Import the other 2 recordings", `name="without" value="2.4"`, "Nothing is saved yet")
	if strings.Contains(body, `type="radio"`) {
		t.Error("asks for a profile without a reason")
	}
	noCanary(t, "question", body)
	for _, places := range [][]string{nil, {"4"}, {""}} {
		contains(t, check(t, h, leave(c, id, "", places...), http.StatusUnprocessableEntity).Body.String(),
			"Confirm that")
	}
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved before the confirmation")
	}
	to := listed(t, h, leave(c, id, "", "2.4"))
	for range 2 {
		body = page(t, h, c, to)
		tags(t, body, 2, 0)
		contains(t, body, "2 new reports", "Left out", "Recording 4 of 4, started 2026-02-03 10:02:00", restReason(t))
	}
	check(t, h, leave(c, id, "", "2.4"), http.StatusGone)
	if len(reports(t, db, testVIN)) != 2 {
		t.Fatal("wrong reports")
	}
}

// A recording that ended before the first value is intact. It proves its vehicle.
func TestEmptyRecordingCanBeLeftOut(t *testing.T) {
	h, _ := app(t)
	empty := brctest.Recording{Start: recorded, VIN: testVIN, Model: brctest.Model}.BRC()
	c, id, body := asksBatch(t, h, zipped(native(t).BRC(), empty))
	contains(t, body, "no complete sample", "Import the other recording and leave out recording 2")
	tags(t, page(t, h, c, listed(t, h, leave(c, id, "", "2"))), 1, 0)
}

func TestArchiveWithoutUsableRecording(t *testing.T) {
	h, db := app(t)
	body := check(t, h, dropped(t, zipped(atRest(t, 0), withoutBattery(t, 7), atRest(t, 1))),
		http.StatusUnprocessableEntity).Body.String()
	contains(t, body, "none of the 3 recordings", "Nothing was saved", "Recordings 1 and 3", restReason(t), "Recording 2:")
	single := check(t, h, dropped(t, zipped(atRest(t, 0))), http.StatusUnprocessableEntity).Body.String()
	contains(t, single, restReason(t))
	if strings.Contains(single, "none of") || len(reports(t, db, testVIN)) != 0 {
		t.Fatal(single)
	}
}

func TestBatchAsksOneProfileQuestion(t *testing.T) {
	h, db := app(t)
	other := func(minute int) string {
		rec := tripAt(t, testVIN, minute)
		rec.Model = "Other car"
		return rec.BRC()
	}
	c, id, body := asksBatch(t, h, zipped(other(0), native(t).BRC(), other(1), atRest(t, 5)))
	if strings.Count(body, `value="`+defaultProfile+`"`) != 1 || strings.Count(body, "names another vehicle") != 1 {
		t.Error("must ask once for all recordings")
	}
	contains(t, body, "recordings 1 and 3", "Recording 4 of 4", `value="4"`)
	contains(t, check(t, h, leave(c, id, "", "4"), http.StatusUnprocessableEntity).Body.String(), "Select a profile")
	again := check(t, h, leave(c, id, defaultProfile), http.StatusUnprocessableEntity).Body.String()
	contains(t, again, "Confirm that", `value="`+defaultProfile+`" checked`)
	tags(t, page(t, h, c, listed(t, h, leave(c, id, defaultProfile, "4"))), 3, 0)
	how := map[battery.Provenance]int{}
	for _, e := range reports(t, db, testVIN) {
		how[e.Profile.Provenance]++
	}
	if how[battery.ByHand]+how[battery.Confirmed] != 2 || how[battery.ByDefault]+how[battery.Detected] != 1 {
		t.Fatal("the answer applies only to the recordings of the question", how)
	}
}

// The profile decides whether a recording is usable, so the answer can bring a new question.
func TestProfileCanMakeRecordingUsable(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	src := zipped(native(t).BRC(), atRest(t, 5))
	if to := check(t, h, uploadAs(t, c, askFirst, src), http.StatusSeeOther).Header().Get("Location"); to != reviewPath {
		t.Fatal(to)
	}
	body := page(t, h, c, reviewPath)
	if strings.Contains(body, fieldWithout) {
		t.Fatal("nothing is known to be unusable yet")
	}
	id := importID.FindStringSubmatch(body)[1]
	contains(t, check(t, h, leave(c, id, defaultProfile), http.StatusUnprocessableEntity).Body.String(),
		restReason(t), `name="without" value="2"`)
	tags(t, page(t, h, c, listed(t, h, leave(c, id, unknownMapping, "2"))), 2, 0)
	if len(reports(t, db, testVIN)) != 2 {
		t.Fatal("a usable recording must not be left out")
	}
}

func TestHeldBatchEndsWithSession(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := a.routes()
	src := zipped(native(t).BRC(), atRest(t, 1))
	for name, end := range map[string]func(c *http.Cookie, id string) int{
		"cancel": func(c *http.Cookie, id string) int {
			check(t, h, answer(c, id, cancelAction, ""), http.StatusSeeOther)
			return http.StatusGone
		},
		"new password": func(*http.Cookie, string) int {
			enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
			return http.StatusUnauthorized
		},
	} {
		v, _ := store.VehicleFor(testVIN)
		if hash, err := db.Credential(t.Context(), v); err != nil || hash != "" {
			if _, err = db.SetPassword(t.Context(), v, hash, "", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		c, id, _ := asksBatch(t, h, src)
		status := end(c, id)
		if len(a.waiting.items) != 0 {
			t.Error(name, "kept the batch")
		}
		check(t, h, leave(c, id, "", "2"), status)
	}
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved without an answer")
	}
}

func TestBatchCountsWithExpandedSize(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	enroll(t, a.routes(), testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	trips := threeTrips(t)
	src := zipped(trips...)
	parked(t, a.routes(), src)
	want := len(trips[0]) + len(trips[1]) + len(trips[2])
	for _, p := range a.waiting.items {
		if p.size() != want || want < 2*len(src) {
			t.Fatal(p.size(), want, len(src))
		}
	}
	rest := []part{{files: []string{strings.Repeat("x", anonymousBytes-2*want)}}}
	a.waiting.hold("x", pending{anonymous: true, parts: rest}, time.Now().Add(time.Hour))
	check(t, a.routes(), dropped(t, src), http.StatusSeeOther)
	check(t, a.routes(), dropped(t, src), http.StatusServiceUnavailable)
}
