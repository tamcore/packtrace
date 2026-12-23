package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/store"
)

func TestExpiredInputsDisableRecalculation(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "snapshot.txt")), 303).Header().Get("Location")
	page := check(t, h, visit(path, c), 200).Body.String()
	if !strings.Contains(page, path+"/latest\"") || !strings.Contains(page, "sanitized=1") {
		t.Fatal("report lacks recalculation or sanitized PDF link")
	}
	sanitized := check(t, h, visit(path+"/pdf?sanitized=1", c), 200)
	if sanitized.Header().Get("Content-Type") != "application/pdf" {
		t.Fatal("sanitized PDF not served")
	}
	v, _ := store.VehicleFor(testVIN)
	if _, err := db.Remove(t.Context(), v, strings.TrimPrefix(path, "/reports/"), store.ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	page = check(t, h, visit(path, c), 200).Body.String()
	if strings.Contains(page, path+"/latest\"") || !strings.Contains(page, "Recalculation is disabled") {
		t.Fatal("expired report still offers recalculation")
	}
	if !strings.Contains(check(t, h, visit("/", c), 200).Body.String(), "inputs removed") {
		t.Fatal("history does not flag the expired report")
	}
	check(t, h, visit(path+"/latest", c), http.StatusGone)
	check(t, h, visit(path+"/latest/pdf", c), http.StatusGone)
	check(t, h, visit(path+"/pdf", c), 200)
	check(t, h, confirmReq(c, path+"/intervals", "0", "true"), http.StatusGone)
}
