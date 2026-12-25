package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupKeepsALink(t *testing.T) {
	dir := t.TempDir()
	db := openLite(t, dir)
	r, raw := snapshot(t)
	link := NewLink()
	err := db.Publish(t.Context(), link, time.Now(), Upload{Report: r, Profile: assumed(t), Raw: raw})
	if err != nil {
		t.Fatal(err)
	}
	file, target := filepath.Join(dir, "backup.db"), t.TempDir()
	if _, err = db.Backup(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	if _, _, err = RestoreInto(t.Context(), target, file); err != nil {
		t.Fatal(err)
	}
	if _, err = openLite(t, target).Linked(t.Context(), link); err != nil {
		t.Error("the restored database does not know the link", err)
	}
}

func TestPublicReportHasOnlyItsLink(t *testing.T) {
	db := openDB(t, t.TempDir())
	ctx, now := t.Context(), time.Now()
	r, raw := snapshot(t)
	u := Upload{Report: r, Profile: assumed(t), Raw: raw, Attempt: NewAttempt()}
	first, second := NewLink(), NewLink()
	for _, link := range []string{first, first, second} { // the second save repeats the first one
		if err := db.Publish(ctx, link, now, u); err != nil {
			t.Fatal(err)
		}
	}
	id, err := db.Linked(ctx, first)
	other, failed := db.Linked(ctx, second)
	if err != nil || failed != nil || id == other {
		t.Fatal("each link needs its own report", id, other, err, failed)
	}
	for _, link := range []string{"", "x", id, LinkFor(first).Key, strings.ToUpper(first)} {
		if _, err = db.Linked(ctx, link); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%q opens a report: %v", link, err)
		}
	}
	f, err := db.ReportOf(ctx, id)
	if err != nil || !f.Vehicle.Public() || f.Vehicle.Owner != "" || strings.Contains(f.Place(), first[:8]) {
		t.Error("place of a public report", f.Place(), err)
	}
	if list, total, err := db.AllEntries(ctx, true, 1); err != nil || total != 2 || len(list) != 2 {
		t.Error("an admin must see both", total, err)
	}
}

func TestPublicReportsHaveTheirOwnCount(t *testing.T) {
	db := openDB(t, t.TempDir())
	r, raw := snapshot(t)
	for range 2 {
		u := Upload{Report: r, Profile: assumed(t), Raw: raw}
		if err := db.Publish(t.Context(), NewLink(), time.Now(), u); err != nil {
			t.Fatal(err)
		}
	}
	v, _ := vehicles(t)
	seed(t, db, v, time.Now())
	if n, err := db.Ownership(t.Context()); err != nil || n != (Ownership{PublicReports: 2, VINReports: 1}) {
		t.Errorf("counts %+v %v", n, err)
	}
}
