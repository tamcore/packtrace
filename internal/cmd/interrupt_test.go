package cmd

import (
	"database/sql"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// interrupted runs the line and sends SIGTERM from the moment when a file matches the pattern.
func interrupted(t *testing.T, pattern, line string, more ...string) (int, string) {
	t.Helper()
	keep := make(chan os.Signal, 1)
	signal.Notify(keep, syscall.SIGTERM)
	defer signal.Stop(keep)
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
			if found, _ := filepath.Glob(pattern); len(found) != 0 {
				_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
				<-keep // a signal that arrives after Stop would end the test process
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	return ran(line, more...)
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	all := make([]string, 0, len(entries))
	for _, e := range entries {
		all = append(all, e.Name())
	}
	return strings.Join(all, " ")
}

func TestAnInterruptLeavesNoPrivateFiles(t *testing.T) {
	const attempts = 20 // a command can end before the signal arrives
	dir := t.TempDir()
	id, _ := seedData(t, dir)
	saved := backupOf(t, dir)
	folder := filepath.Dir(saved)
	fresh := filepath.Join(folder, "fresh.db")
	backupLine, restoreLine := "backup --out "+fresh, "restore --from "+saved
	const copies = "restore-*"
	for name, c := range map[string]struct{ pattern, line string }{
		"backup snapshot":     {fresh, backupLine},
		"backup verification": {filepath.Join(folder, copies), backupLine},
		"restore dry run":     {filepath.Join(dir, copies), restoreLine},
		"restore":             {filepath.Join(dir, copies), restoreLine + " --yes"},
	} {
		t.Run(name, func(t *testing.T) {
			for range attempts {
				_, _ = ran("delete --yes --scope sources", dataFlag, dir, "--vin", vinA, "--report", id)
				code, out := interrupted(t, c.pattern, c.line, dataFlag, dir)
				if code == 0 {
					_ = os.Remove(fresh)
					continue
				}
				if left := names(t, folder); left != "saved.db" {
					t.Error("the folder of the backup has", left)
				}
				if left := names(t, dir); strings.Contains(left, "restore-") {
					t.Error("the data directory has", left)
				}
				if inputsKept(t, dir, vinA, id) {
					t.Error("a failed command changed the database", out)
				}
				return
			}
			t.Error("the signal never stopped the command")
		})
	}
}

func TestABusyDatabaseIsNamed(t *testing.T) {
	dir := t.TempDir()
	seedData(t, dir)
	db, err := sql.Open("sqlite", filepath.Join(dir, "packtrace.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if code, out := ran(statsName, dataFlag, dir); code != 1 || !strings.Contains(out, "busy") {
		t.Error(code, out)
	}
}
