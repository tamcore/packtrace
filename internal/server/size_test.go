package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	resultLimit  = "larger than 1 MiB"
	archiveLimit = "larger than 16 MiB together"
	tooMany      = "511 intervals"
)

// zigzag is a recording of a known vehicle with sets-1 real intervals.
func zigzag(minute, sets int) string {
	return brctest.Zigzag(recorded.Add(time.Duration(minute)*time.Minute), testVIN, 96, 24, sets).BRC()
}

func zigzags(n, sets int) string {
	files := make([]string, n)
	for i := range files {
		files[i] = zigzag(i, sets)
	}
	return zipped(files...)
}

func TestRecordingWithTooManyIntervalsSavesNothing(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	long := zigzag(0, 512)
	everyChannel := brctest.Zigzag(recorded, testVIN, 999, 999, 512).BRC()
	for name, req := range map[string]*http.Request{
		publicUpload:                       public(t, long),
		"start page":                       dropped(t, long, c),
		"form of a vehicle":                upload(t, c, long),
		"zipped":                           dropped(t, zipped(long, zigzag(1, 512)), c),
		"unknown vehicle with all signals": uploadAs(t, c, unknown, everyChannel),
	} {
		body := check(t, h, req, http.StatusUnprocessableEntity).Body.String()
		for _, want := range []string{resultLimit, tooMany, "Nothing"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the message lacks %q", name, want)
			}
		}
	}
	nothingKept(t, h, db, c)
}

func TestLongRecordingInAnArchiveNeedsAnAnswer(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	check(t, h, dropped(t, zipped(zigzag(0, 512), zigzag(1, 11)), c), http.StatusSeeOther)
	contains(t, page(t, h, c, reviewPath), resultLimit, tooMany)
	if n := len(reports(t, db, testVIN)); n != 0 {
		t.Error("saved", n, "reports without an answer")
	}
}

func TestArchiveWithTooLargeResultsSavesNothing(t *testing.T) {
	t.Parallel()
	h, db := app(t)
	c := login(t, h, testVIN)
	src := zigzags(17, 218)
	contains(t, check(t, h, dropped(t, src, c), http.StatusUnprocessableEntity).Body.String(), archiveLimit,
		"Nothing was saved")
	nothingKept(t, h, db, c)
	check(t, h, uploadAs(t, c, askFirst, src), http.StatusSeeOther)
	id := importID.FindStringSubmatch(page(t, h, c, reviewPath))[1]
	late := check(t, h, answer(c, id, "save", defaultProfile), http.StatusUnprocessableEntity).Body.String()
	contains(t, late, archiveLimit, "Nothing was saved")
	if n := len(reports(t, db, testVIN)); n != 0 {
		t.Error(n, "reports after the answer")
	}
}

func TestArchiveWithHundredRecordingsIsImported(t *testing.T) {
	t.Parallel()
	h, db := app(t)
	c := login(t, h, testVIN)
	listed(t, h, dropped(t, zigzags(100, 11), c))
	list := reports(t, db, testVIN)
	for _, e := range list {
		if saved, _ := entry(t, db, "/reports/"+e.ID); len(saved.Intervals) != 10 {
			t.Error(len(saved.Intervals), "intervals")
		}
	}
	if len(list) != 100 {
		t.Error(len(list), "reports")
	}
}

// A report from before the limit keeps all its intervals and pages.
func TestLargerSavedReportStaysUsable(t *testing.T) {
	t.Parallel()
	const last = "?interval=510"
	h, db := app(t)
	c := login(t, h, testVIN)
	path := savedAs(t, db, zigzag(0, 512), func(*battery.Report) {})
	want := []string{"Interval 511 of 511", "96 of 96", "24 of 24"}
	for _, to := range []string{path, path + "/latest"} {
		contains(t, page(t, h, c, to+last), want...)
	}
	v := ownedCar(t, db, testVIN)
	if _, err := db.Remove(t.Context(), v, strings.TrimPrefix(path, "/reports/"), store.ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	contains(t, page(t, h, c, path+last), want...)
	check(t, h, visit(path+"/pdf"+last, c), http.StatusOK)
}
