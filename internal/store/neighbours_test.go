package store

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestNeighboursOfAnEntry(t *testing.T) {
	db, own, former, _ := owners(t)
	ctx := t.Context()
	for i := range 4 {
		seed(t, db, own.v, time.Unix(int64(100+i), 0))
		enter(t, db, former.v, workshop(fmt.Sprintf("2026-05-0%d", i+1)))
	}
	for _, c := range []struct {
		h              history
		reports, tests int
	}{{own, 3, 1}, {former, 1, 3}} {
		report, err := db.ReportOf(ctx, c.h.report)
		test, failed := db.TestOf(ctx, c.h.entry)
		if err != nil || failed != nil {
			t.Fatal(err, failed)
		}
		for _, f := range []Filed{report, test} {
			reports, tests, total, err := db.Neighbours(ctx, f, 3)
			if err != nil || len(reports) != c.reports || len(tests) != c.tests || total != 6 {
				t.Fatal(len(reports), len(tests), total, err)
			}
			if reports[0].ID != f.ID && tests[0].ID != f.ID {
				t.Error("the entry itself is not the first one")
			}
			for _, e := range append(reports, tests...) {
				if e.Vehicle != f.Vehicle {
					t.Error("an entry of another place", e)
				}
			}
		}
	}
}

func TestNeighboursReadOnlyTheIndexOfTheReports(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	for which, args := range map[string][]any{newestThere: rowsOf(car, 1), itselfFirst: rowsOf(car, "x", 1)} {
		plan := strings.Join(planOf(t, db, filedQuery(reportTable, which), args...), "\n")
		if !strings.Contains(plan, "x USING COVERING INDEX vehicle_history") {
			t.Error(plan)
		}
	}
}
