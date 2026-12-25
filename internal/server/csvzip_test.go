package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"testing"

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
func TestDroppedCSVArchiveAsksForTheVehicle(t *testing.T) {
	for name, src := range csvLayouts(native(t)) {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			dir := t.TempDir()
			db, err := openStore(t, dir)
			if err != nil {
				t.Fatal(err)
			}
			g := newGarage(t, db)
			session := login(t, g, siblingVIN)
			h := AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), g)
			id, body := unplaced(t, h, session, phoneZIP(src))
			contains(t, body, "contains no valid VIN", "Nothing is saved yet")
			noCanary(t, "question", body)
			if len(reports(t, db, siblingVIN))+len(reports(t, db, testVIN)) != 0 {
				t.Fatal("saved before the user named the vehicle")
			}
			mine := ownedCar(t, db, siblingVIN)
			to := check(t, h, choose(session, id, mine.Key, ""), http.StatusSeeOther).Header().Get("Location")
			path := reportPath(to)
			check(t, h, choose(session, id, mine.Key, ""), http.StatusGone)
			for _, p := range []string{to, path + "/latest", path + "/pdf", "/", trendPath} {
				noCanary(t, p, page(t, h, session, p))
				check(t, h, visit(path, login(t, g, testVIN)), http.StatusNotFound)
			}
			contains(t, page(t, h, session, to), "72.00", "2 system files")
			noVIN(t, log.String())
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			if db, err = openStore(t, dir); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			h = newGarage(t, db)
			contains(t, page(t, h, login(t, h, siblingVIN), "/"), path)
			if _, raw := entry(t, db, path); len(raw) != 1 || raw[0] != src || len(reports(t, db, testVIN)) != 0 {
				t.Fatal("the source is not the CSV")
			}
		})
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
			c = login(t, h, testVIN)
			id, _ := unplaced(t, h, c, phoneZIP(src))
			to := check(t, h, choose(c, id, ownedCar(t, db, testVIN).Key, ""), 303).Header().Get("Location")
			same("start page", h, db, c, reportPath(to))
		})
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
	contains(t, check(t, h, dropped(t, nameless, c), http.StatusUnprocessableEntity).Body.String(), "has no valid VIN",
		"Nothing was saved")
}
