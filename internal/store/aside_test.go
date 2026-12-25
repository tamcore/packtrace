package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetAsideKeepsEarlierDatabases(t *testing.T) {
	dir := t.TempDir()
	files := []string{databaseFile, databaseFile + "-wal", databaseFile + "-shm"}
	kept := map[string]string{} // the content by the path
	for _, round := range []string{"first ", "second ", "third "} {
		for _, name := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(round+name), 0600); err != nil {
				t.Fatal(err)
			}
		}
		aside, err := setAside(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			kept[filepath.Join(filepath.Dir(aside), name)] = round + name
		}
	}
	if len(kept) != 9 {
		t.Error("a name was used twice", len(kept))
	}
	for path, want := range kept {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	if _, err := setAside(dir); err == nil {
		t.Error("nothing to move")
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 3 {
		t.Error("an empty directory stays", len(left), err)
	}
}
