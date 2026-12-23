package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func openDB(t *testing.T, dir string) *Store {
	t.Helper()
	db, err := openBackend(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestVIN(t *testing.T) {
	for _, s := range []string{"", "!", "../test", "<script>",
		"TEST000000000000I", "1234567890123456Q", "1234567890123456O"} {
		if _, ok := VehicleFor(s); ok {
			t.Errorf("accepted %q", s)
		}
	}
	a, ok := VehicleFor(" test0000000000001 ")
	b, _ := VehicleFor("TEST0000000000001")
	if !ok || a != b || a.Suffix != "0001" {
		t.Fatal(a, b)
	}
}

func TestHistory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db := openDB(t, dir)
	a, _ := VehicleFor("TEST0000000000001")
	b, _ := VehicleFor("TEST0000000000002")
	src := []string{"\ufeffa\r\n", "b\n\x00"}
	id, err := db.Save(ctx, a, time.Unix(42, 0), battery.Report{Kind: "Snapshot"}, assumed(t), src, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openDB(t, dir)
	list, err := db.List(ctx, a)
	if err != nil || len(list) != 1 || list[0].Date() == "" {
		t.Fatal(list, err)
	}
	if got, err := db.List(ctx, b); err != nil || len(got) != 0 {
		t.Error("wrong VIN history")
	}
	for _, q := range []bool{true, false} {
		if _, _, err := db.Get(ctx, b, id, q); err == nil {
			t.Error("cross-VIN read")
		}
	}
	e, raw, err := db.Get(ctx, a, id, true)
	if err != nil || e.Kind != "Snapshot" || len(raw) != 2 || raw[0] != src[0] || raw[1] != src[1] {
		t.Fatal(e, raw, err)
	}
}

func TestSession(t *testing.T) {
	db := openDB(t, t.TempDir())
	ctx := context.Background()
	a, _ := VehicleFor("TEST0000000000001")
	now := time.Now()
	token, err := db.Unlock(ctx, a, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := db.Lookup(ctx, token, now); err != nil || got != a {
		t.Fatal(got, err)
	}
	if _, err := db.Lookup(ctx, token, now.Add(time.Hour)); err == nil {
		t.Error("expired session accepted")
	}
	if end, err := db.SessionEnd(ctx, token, now); err != nil || end.Unix() != now.Add(TTL).Unix() {
		t.Error(end, err)
	}
	if _, err := db.SessionEnd(ctx, token, now.Add(TTL)); err == nil {
		t.Error("expired session has an end")
	}
	if err = db.Lock(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Lookup(ctx, token, now); err == nil {
		t.Error("session still usable")
	}
	if _, err := Open(os.DevNull + "/dir"); err == nil {
		t.Error("invalid path")
	}
}
