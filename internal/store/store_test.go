package store

import (
	"os"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func TestHistory(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	when := time.Unix(42, 0)
	id, err := db.Save("Blue", when, battery.Report{Kind: "Snapshot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Save("Red", when.Add(time.Hour), battery.Report{}); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	items := db.List("")
	if len(items) != 2 || items[0].Alias != "Red" || len(db.List("Blue")) != 1 {
		t.Fatal(items)
	}
	if item, ok := db.Get(id); !ok || item.Kind != "Snapshot" || item.Date() == "" {
		t.Error("missing")
	}
	if db.Delete("../secret") == nil || db.Delete(id) != nil || len(db.List("")) != 1 {
		t.Error("delete")
	}
}
func TestInvalid(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	when := time.Now()
	for _, bad := range []string{"", "!", "../test", "<script>"} {
		if _, err := db.Save(bad, when, battery.Report{}); err == nil {
			t.Error("accepted invalid alias")
		}
	}
	if err := os.WriteFile(dir+"/invalid.json", []byte("xxx"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir + "/invalid.json"); err == nil {
		t.Error("allowed file as dir")
	}
	if _, err := Open(dir); err == nil {
		t.Error("corrupt state accepted")
	}
}
