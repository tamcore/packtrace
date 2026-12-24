package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

const cutNote = "ends with an incomplete record"

var recorded = time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)

func native(t *testing.T) brctest.Recording {
	t.Helper()
	return nativeFor(t, testVIN)
}

func nativeFor(t *testing.T, vin string) brctest.Recording {
	t.Helper()
	rec := brctest.FromLong(fixture(t, "constant.csv"), recorded).WithLocation()
	rec.VIN = vin
	return rec
}

// noCanary also rejects the full VIN, which only the original file may contain.
func noCanary(t *testing.T, where, text string) {
	t.Helper()
	for _, c := range append(slices.Clone(brctest.Canaries), strings.ToLower(testVIN)) {
		if strings.Contains(strings.ToLower(text), c) {
			t.Errorf("%s contains the metadata %q", where, c)
		}
	}
}

// The upload helper gives every file the same .txt name, so the content alone selects the format.
func TestNativeUpload(t *testing.T) {
	h, db := app(t)
	var log bytes.Buffer
	h = AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), h)
	c, sibling := login(t, h, testVIN), login(t, h, siblingVIN)
	whole := native(t).BRC()
	for src, cut := range map[string]bool{whole: false, whole[:len(whole)-3]: true} {
		path := imported(t, h, c, src)
		for _, p := range []string{path, path + "/latest"} {
			body := page(t, h, c, p)
			contains(t, body, "72.00", "Start 2026-02-03 10:00:00; end 2026-02-03 11:48:00", "time zone unknown")
			if strings.Contains(body, cutNote) != cut {
				t.Error(p, "must tell an incomplete end only if there is one")
			}
			check(t, h, visit(p, sibling), http.StatusNotFound)
		}
		for _, p := range []string{"/", path, path + "/latest", path + "/pdf", path + "/latest/pdf",
			path + "/pdf?sanitized=1"} {
			noCanary(t, p, page(t, h, c, p))
		}
		e, raw := entry(t, db, path)
		if len(raw) != 1 || raw[0] != src {
			t.Fatal("the original bytes changed")
		}
		stored, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		noCanary(t, "stored report", string(stored))
	}
	if len(reports(t, db, siblingVIN)) != 0 {
		t.Fatal("the report belongs to another vehicle")
	}
	onlySessionVIN(t, &log)
}

func TestNativeReview(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	rec := native(t)
	rec.Model = "Canary other car"
	src := rec.BRC()
	id := asked(t, h, c, src)
	body := page(t, h, c, reviewPath)
	contains(t, body, "names another vehicle")
	noCanary(t, "review", body)
	path := check(t, h, answer(c, id, saveAction, unknownMapping), http.StatusSeeOther).Header().Get("Location")
	if _, raw := entry(t, db, path); raw[0] != src {
		t.Fatal("the original bytes changed")
	}
	noCanary(t, "unknown vehicle", page(t, h, c, path))
}

func TestNativeFailedImports(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	src := native(t).BRC()
	for name, files := range map[string][]string{
		"version 3":        {string(brctest.Header(3, "", recorded)) + src},
		"header only":      {string(brctest.Header(2, brctest.Model, recorded))},
		"damaged":          {src[:200] + src[210:]},
		"trailing bytes":   {src + "canary"},
		"with a snapshot":  {src, fixture(t, "end.txt")},
		"as end snapshot":  {fixture(t, startFile), src},
		"text before file": {"canary\n" + src},
	} {
		noCanary(t, name, check(t, h, upload(t, c, files...), http.StatusUnprocessableEntity).Body.String())
	}
	check(t, h, upload(t, c, src+strings.Repeat("\x00", limit)), http.StatusRequestEntityTooLarge)
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("a failed import left a report")
	}
}

func TestFormTellsWhatNativeFilesContain(t *testing.T) {
	h, _ := app(t)
	body := page(t, h, login(t, h, testVIN), "/")
	contains(t, body, `accept=".txt,.csv,.brc,.zip,application/octet-stream,application/zip" required`,
		`aria-describedby="brc-hint"`, `id="brc-hint"`, "VIN", "network address", "fault codes", "location", "original file",
		"A CSV export contains less", "one or two all-sensors snapshots", ".csv or .brc", "of this vehicle", "16 MiB",
		"access log", "Nothing is uploaded until", `data-limit="16777216"`, `role="status"`)
	if strings.Index(body, `id="brc-hint"`) > strings.Index(body, "<button>Generate report") {
		t.Error("the note must come before the upload button")
	}
}

// Bytes before the header must not turn a file into a recording after the VIN was checked.
func TestShiftedRecordingIsNeverSaved(t *testing.T) {
	h, db := app(t)
	c := login(t, h, siblingVIN)
	for _, vin := range []string{testVIN, "", siblingVIN} {
		src := nativeFor(t, vin).BRC()
		for _, prefix := range []string{"\n", " \t\r\n", "\ufeff", "\ufeff\n", "\n\ufeff", "\x00", "time;x\n"} {
			for _, file := range []string{prefix + src, prefix + src[1:]} {
				for i, req := range append(everyUpload(t, c, file), dropped(t, file)) {
					w := check(t, h, req, http.StatusUnprocessableEntity)
					contains(t, w.Body.String(), "as CSV")
					noCanary(t, "error", w.Body.String())
					if len(w.Result().Cookies()) != 0 {
						t.Errorf("%q, request %d changed the session", prefix, i)
					}
				}
			}
		}
	}
	nothingKept(t, h, db, c)
}

// The start page takes no CSV, so the advice must lead to the form of the vehicle.
func TestUnsupportedVersionAsksForCSV(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	for name, src := range map[string]string{
		"only the start": string(brctest.Raw(nil).Text(brctest.Magic).U32(3)),
		"version 1":      string(brctest.Header(1, brctest.Model, recorded)),
		"version 3":      string(brctest.Header(3, brctest.Model, recorded).Fault(recorded, brctest.Fault)),
	} {
		for _, req := range append(everyUpload(t, c, src), dropped(t, src)) {
			w := check(t, h, req, http.StatusUnprocessableEntity)
			contains(t, w.Body.String(), "Packtrace supports only format version 2",
				"Export the recording as CSV in Car Scanner, open the vehicle and upload the CSV there")
			noCanary(t, name, w.Body.String())
			if len(w.Result().Cookies()) != 0 {
				t.Error(name, "changed the session")
			}
		}
	}
	nothingKept(t, h, db, c)
}

func TestConflictingVINStoresNothing(t *testing.T) {
	h, db := app(t)
	c := login(t, h, siblingVIN)
	for i, req := range everyUpload(t, c, native(t).BRC()) {
		if w := check(t, h, req, http.StatusConflict); len(w.Result().Cookies()) != 0 {
			t.Error("the session changed", i)
		}
	}
	nothingKept(t, h, db, c)
}

// everyUpload sends a file through both paths of an open vehicle, also with a selected profile.
func everyUpload(t *testing.T, c *http.Cookie, src string) []*http.Request {
	t.Helper()
	return []*http.Request{dropped(t, src, c), upload(t, c, src), uploadAs(t, c, askFirst, src),
		uploadAs(t, c, unknown, src), uploadAs(t, c, battery.Shipped.Default.String(), src)}
}

func nothingKept(t *testing.T, h http.Handler, db *store.Store, c *http.Cookie) {
	t.Helper()
	check(t, h, visit(reviewPath, c), http.StatusGone)
	contains(t, page(t, h, c, "/"), "Vehicle history")
	ages, err := db.Stats(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range ages {
		if b.Reports != 0 || b.InputBytes != 0 {
			t.Fatalf("stored something: %+v", b)
		}
	}
}

func TestSimultaneousFirstDropsSaveOnce(t *testing.T) {
	h, db := app(t)
	src := native(t).BRC()
	paths := make([]string, 4)
	var wait sync.WaitGroup
	for i := range paths {
		req := dropped(t, src)
		wait.Go(func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			paths[i] = reportPath(w.Header().Get("Location"))
		})
	}
	wait.Wait()
	if len(slices.Compact(paths)) != 1 || paths[0] == "" || len(reports(t, db, testVIN)) != 1 {
		t.Fatal("saved more than once", paths)
	}
}

func TestDropShowsBatteryTestsOfItsVehicleOnly(t *testing.T) {
	h, db := app(t)
	const other = "Other Battery Test"
	own := entered(t, h, login(t, h, testVIN), matchingForm())
	form := minimal()
	form.Set(fieldProvider, other)
	foreign := entered(t, h, login(t, h, siblingVIN), form)

	path, c := saved(t, h, dropped(t, native(t).BRC()))
	history := page(t, h, c, "/")
	contains(t, history, `href="`+own+`"`, testCompany, "Independent battery tests <em>1</em>", path)
	if strings.Contains(history, foreign) || strings.Contains(history, other) {
		t.Error("shows a battery test of another vehicle")
	}
	check(t, h, visit(foreign, c), http.StatusNotFound)
	contains(t, page(t, h, c, own), path)

	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	browser, _ := parked(t, h, native(t).BRC())
	question := page(t, h, browser, dropPath)
	for _, private := range []string{own, testCompany, "Independent battery tests", foreign, other} {
		if strings.Contains(question, private) {
			t.Errorf("discloses %q before the password", private)
		}
	}
	if len(storedTests(t, db)) != 1 {
		t.Error("a drop changed the entered tests")
	}
}
