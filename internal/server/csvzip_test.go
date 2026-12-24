package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

// phoneZIP packs an export as phones do: in a folder and with files of the operating system.
func phoneZIP(export string) string {
	return brctest.ZIP(brctest.File{Name: "canary/"}, brctest.Named("canary/"+testVIN+".csv", export),
		brctest.Named("__MACOSX/canary/._"+testVIN+".csv", "\x00"), brctest.Named("canary/.DS_Store", "\x00"))
}

// csvLayouts are the two exports of the app.
func csvLayouts(r brctest.Recording) map[string]string {
	return map[string]string{"rows": r.Long(), "columns": r.Wide(";")}
}

func named17(vin string) url.Values { return url.Values{fieldVIN: {vin}, fieldConfirm: {confirmed}} }

// The name of the entry has the VIN of another vehicle, which must never decide anything.
func TestCSVArchiveOnStartPageAsksForTheVehicle(t *testing.T) {
	for name, src := range csvLayouts(native(t)) {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			dir := t.TempDir()
			db, err := openStore(t, dir)
			if err != nil {
				t.Fatal(err)
			}
			h := AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), New(db, false))
			c, id := parked(t, h, phoneZIP(src))
			body := page(t, h, c, dropPath)
			contains(t, body, "A CSV export contains no VIN", `name="vin"`, `name="confirm"`, "Nothing is saved yet")
			noCanary(t, "question", body)
			check(t, h, claim(c, id, url.Values{fieldVIN: {siblingVIN}}), http.StatusBadRequest)
			if len(reports(t, db, siblingVIN))+len(reports(t, db, testVIN)) != 0 || strings.Contains(log.String(), "TEST0") {
				t.Fatal("saved or logged before the user named the vehicle")
			}
			to, session := saved(t, h, claim(c, id, named17(siblingVIN)))
			path := reportPath(to)
			check(t, h, claim(c, id, named17(siblingVIN)), http.StatusGone)
			for _, p := range []string{to, path + "/latest", path + "/pdf", "/", trendPath} {
				noCanary(t, p, page(t, h, session, p))
				check(t, h, visit(path, login(t, h, testVIN)), http.StatusNotFound)
			}
			contains(t, page(t, h, session, to), "72.00", "2 system files")
			noCanary(t, "log", strings.ReplaceAll(log.String(), testVIN, ""))
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			if db, err = openStore(t, dir); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			h = New(db, false)
			contains(t, page(t, h, login(t, h, siblingVIN), "/"), path)
			owner, _ := store.VehicleFor(siblingVIN)
			_, raw, err := db.Get(t.Context(), owner, strings.TrimPrefix(path, "/reports/"), true)
			if err != nil || len(raw) != 1 || raw[0] != src || len(reports(t, db, testVIN)) != 0 {
				t.Fatal("the source is not the CSV", err)
			}
		})
	}
}

func TestCSVArchiveForProtectedVehicle(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	src := phoneZIP(native(t).Long())
	c, id := parked(t, h, src)
	for _, pw := range []string{"", wrong} {
		form := named17(testVIN)
		form.Set(fieldPassword, pw)
		body := check(t, h, claim(c, id, form), http.StatusUnauthorized).Body.String()
		noCanary(t, "refusal", body)
	}
	check(t, h, claim(c, id, url.Values{fieldAction: {cancelAction}}), http.StatusSeeOther)
	form := named17(testVIN)
	form.Set(fieldPassword, password)
	check(t, h, claim(c, id, form), http.StatusGone)
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved without authorization")
	}
	c, id = parked(t, h, src)
	saved(t, h, claim(c, id, form))
	if len(reports(t, db, testVIN)) != 1 {
		t.Fatal("not saved")
	}
}

func TestCSVArchiveInOpenVehicleEqualsTheCSV(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	src := native(t).Long()
	alone, _ := entry(t, db, imported(t, h, c, src))
	again := imported(t, h, c, zipped(src))
	contains(t, page(t, h, c, again), "1 report was already in the history")
	if len(reports(t, db, testVIN)) != 1 {
		t.Fatal("the archive saved the recording again")
	}
	wide := native(t).Wide(";")
	first := imported(t, h, c, zipped(wide, wide))
	contains(t, page(t, h, c, first), "1 new report", "more than once")
	packed, raw := entry(t, db, reportPath(first))
	if len(raw) != 1 || raw[0] != wide || packed.Energy != alone.Energy ||
		!reflect.DeepEqual(packed.Profile, alone.Profile) {
		t.Error("the archive changes the source, the analysis or the profile")
	}
	check(t, h, uploadAs(t, c, askFirst, zipped(tripAt(t, testVIN, 9).Wide(";"))), http.StatusSeeOther)
	contains(t, page(t, h, c, reviewPath), "Choose the vehicle profile")
	other := upload(t, login(t, h, siblingVIN), zipped(src))
	other.Header.Del("Cookie")
	other.AddCookie(c)
	check(t, h, other, http.StatusConflict)
	if len(reports(t, db, siblingVIN)) != 0 {
		t.Fatal("saved for another vehicle")
	}
}

func TestCSVArchiveAboveFullEqualsTheCSV(t *testing.T) {
	rec := brctest.FromLong(overFull(t), recorded).WithLocation()
	for name, src := range csvLayouts(rec) {
		t.Run(name, func(t *testing.T) {
			h, db := app(t)
			c := login(t, h, testVIN)
			path := imported(t, h, c, src)
			wantOverFull(t, h, db, c, path, src)
			alone, _ := entry(t, db, path)
			same := func(where string, h http.Handler, db *store.Store, c *http.Cookie, path string) {
				t.Helper()
				wantOverFull(t, h, db, c, path, src)
				if e, _ := entry(t, db, path); !reflect.DeepEqual(e.Report, alone.Report) ||
					!reflect.DeepEqual(e.Profile, alone.Profile) {
					t.Errorf("%s: another report than for the CSV alone\n%+v\n%+v", where, e.Report, alone.Report)
				}
			}
			h, db = app(t)
			c = login(t, h, testVIN)
			same("open vehicle", h, db, c, reportPath(imported(t, h, c, phoneZIP(src))))
			h, db = app(t)
			question, id := parked(t, h, phoneZIP(src))
			to, session := saved(t, h, claim(question, id, named17(testVIN)))
			same("start page", h, db, session, reportPath(to))
		})
	}
}

// The start page can be older than the session, so the open vehicle must not get the CSV without a question.
func TestCSVArchiveDroppedIntoOpenVehicleAsks(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	check(t, h, dropped(t, phoneZIP(native(t).Long()), c), http.StatusSeeOther)
	body := page(t, h, c, reviewPath)
	contains(t, body, "Check the vehicle", "A CSV export contains no VIN")
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved without a question")
	}
	id := importID.FindStringSubmatch(body)[1]
	check(t, h, answer(c, id, saveAction, battery.Shipped.Default.String()), http.StatusSeeOther)
	if len(reports(t, db, testVIN)) != 1 {
		t.Fatal("not saved")
	}
}

func TestMixedArchiveNeedsAnAnswer(t *testing.T) {
	h, db := app(t)
	src := zipped(tripAt(t, testVIN, 0).BRC(), tripAt(t, testVIN, 1).Long(), tripAt(t, testVIN, 2).BRC())
	c, id, body := asksBatch(t, h, src)
	contains(t, body, "Recording 2 of 3", "does not say which vehicle", "Import the other 2 recordings",
		`name="without" value="2"`, "Nothing is saved yet")
	noCanary(t, "question", body)
	check(t, h, leave(c, id, ""), http.StatusUnprocessableEntity)
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("left out a recording without an answer")
	}
	result := page(t, h, c, listed(t, h, leave(c, id, "", "2")))
	tags(t, result, 2, 0)
	contains(t, result, "Left out", "Recording 2 of 3")
	nameless := zipped(tripAt(t, "", 0).BRC(), tripAt(t, testVIN, 1).Long())
	contains(t, check(t, h, dropped(t, nameless), http.StatusUnprocessableEntity).Body.String(), "has no valid VIN",
		"Nothing was saved")
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	c, _ = parked(t, h, src)
	contains(t, page(t, h, c, dropPath), "The 2 recordings belong")
}
