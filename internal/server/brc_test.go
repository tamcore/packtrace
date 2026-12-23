package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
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
	noCanary(t, "log", strings.ReplaceAll(log.String(), `"vin":"`+testVIN+`"`, ""))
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
	contains(t, body, `accept=".txt,.csv,.brc,application/octet-stream" required aria-describedby="brc-hint"`,
		`id="brc-hint"`, "VIN", "network address", "fault codes", "location", "original file",
		"A CSV export contains less")
	if strings.Index(body, `id="brc-hint"`) > strings.Index(body, "Generate report") {
		t.Error("the note must come before the upload button")
	}
}
