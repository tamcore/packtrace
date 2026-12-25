package server

import (
	"archive/zip"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

// neverSaved sends files to a new browser and to an open vehicle. Another vehicle with the same last characters
// keeps its only report.
func neverSaved(t *testing.T, want string, files map[string]string) {
	t.Helper()
	h, db := app(t)
	old := imported(t, h, login(t, h, siblingVIN), nativeFor(t, siblingVIN).BRC())
	sibling, _ := store.VehicleFor(siblingVIN)
	id := strings.TrimPrefix(old, "/reports/")
	before, raw, err := db.Get(t.Context(), sibling, id, true)
	if err != nil {
		t.Fatal(err)
	}
	c := login(t, h, testVIN)
	for name, src := range files {
		for i, req := range append(everyUpload(t, c, src), dropped(t, src)) {
			w := check(t, h, req, http.StatusUnprocessableEntity)
			contains(t, w.Body.String(), want, "Nothing was saved")
			noCanary(t, name, w.Body.String())
			if len(given(w)) != 0 {
				t.Errorf("%s, request %d changed the session", name, i)
			}
		}
	}
	check(t, h, visit(reviewPath, c), http.StatusGone)
	after, kept, err := db.Get(t.Context(), sibling, id, true)
	if err != nil || after.Created != before.Created || kept[0] != raw[0] || len(reports(t, db, siblingVIN)) != 1 {
		t.Error("changed another vehicle")
	}
	ages, err := db.Stats(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	n, bytes := 0, int64(0)
	for _, b := range ages {
		n, bytes = n+b.Reports, bytes+b.InputBytes
	}
	if n != 1 || bytes != int64(len(raw[0])) {
		t.Fatal("kept a report or an input", n, bytes)
	}
}

// Every recording of a batch must prove its vehicle, also one that would give no report.
func TestUnverifiedRecordingRejectsArchive(t *testing.T) {
	t.Parallel()
	good, rest := tripAt(t, testVIN, 0).BRC(), atRest(t, 1)
	other := tripAt(t, testVIN, 2).BRC()
	nameless := strings.Replace(rest, testVIN, "TESTI0000000O0001", 1)
	neverSaved(t, "one .brc file at a time", map[string]string{
		"no recording":       zipped(good, "canary", other),
		"shifted":            zipped(good, "\n"+other),
		"damaged VIN length": zipped(good, other[:20]+"\x7f"+other[22:]),
		"cut in the header":  zipped(good, other[:30]),
		"damaged records":    zipped(good, other[:300]+other[310:]),
		"other version":      zipped(good, string(brctest.Header(3, brctest.Model, recorded))),
		"only bad ones":      zipped("canary", "canary 2"),
	})
	neverSaved(t, "has no valid VIN", map[string]string{
		"unusable without VIN": zipped(good, nameless),
		"only one has a VIN":   zipped(nameless, tripAt(t, "", 3).BRC(), good),
	})
}

func TestContradictoryArchiveIsRejected(t *testing.T) {
	good := brctest.Entry{Name: "a.brc", Method: zip.Deflate, Data: tripAt(t, testVIN, 0).BRC()}
	second := brctest.Entry{Name: "canary.brc", Method: zip.Deflate, Data: tripAt(t, testVIN, 1).BRC()}
	with := func(change func(*brctest.Entry)) string {
		e := second
		change(&e)
		return brctest.Entries(good, e)
	}
	neverSaved(t, "damaged or incomplete", map[string]string{
		"unlisted recording": with(func(e *brctest.Entry) { e.Hidden = true }),
		"gap":                with(func(e *brctest.Entry) { e.Gap = "canary" }),
		"hidden payload":     with(func(e *brctest.Entry) { e.Junk = "canary" }),
		"no descriptor": with(func(e *brctest.Entry) {
			e.Streamed, e.Tail = true, func(uint32, uint64, uint64) string { return "" }
		}),
		"other disk":    with(func(e *brctest.Entry) { e.Disk = 1 }),
		"several disks": brctest.WideEnd(brctest.Entries(good, second), false, 2, ""),
		"other method":  with(func(e *brctest.Entry) { e.Local = func(h *brctest.Fields) { h.Method = zip.Store } }),
		"other flags":   with(func(e *brctest.Entry) { e.Local = func(h *brctest.Fields) { h.Flags = 1 } }),
		"recording as folder": with(func(e *brctest.Entry) {
			e.Name = "canary/"
			e.Local = func(h *brctest.Fields) { h.Size, h.Sum = 0, 0 }
			e.Listed = e.Local
		}),
	})
}

// Phones write archives without knowing the sizes first.
func TestStreamedArchiveOpensHistory(t *testing.T) {
	h, _ := app(t)
	entries := make([]brctest.Entry, 0, 4)
	for i, form := range [][2]bool{{true, false}, {false, false}, {true, true}, {false, true}} {
		entries = append(entries, brctest.Entry{Name: strings.Repeat("a", i+1), Method: zip.Deflate, Streamed: true,
			Data: tripAt(t, testVIN, i).BRC(), Tail: brctest.Tail(form[0], form[1])})
	}
	w := check(t, h, dropped(t, brctest.Entries(entries...)), http.StatusSeeOther)
	tags(t, page(t, h, cookieOf(t, w, cookieName), w.Header().Get("Location")), 4, 0)
}
