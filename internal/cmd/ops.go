package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

// command output never contains VINs, input bytes, coordinates or session tokens.
type command func(args []string, out, errw io.Writer) int

var commands = map[string]command{
	"stats": stats, "retention": retention, "backup": backup, "restore": restore, "delete": remove,
	"copy-to-postgres": copyToPostgres, "admin-code": adminCode,
}

func parse(name string, args []string, errw io.Writer, define func(*flag.FlagSet)) (string, bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(errw)
	dir := fs.String("data", "data", "private report directory")
	if define != nil {
		define(fs)
	}
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return "", false
	}
	return *dir, true
}

// untilStopped returns a context that ends at Ctrl-C or SIGTERM. The command then rolls back and removes its files.
func untilStopped() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// withStore runs fn on an existing database.
func withStore(dir string, errw io.Writer, fn func(context.Context, *store.Store) int) int {
	db, err := openExisting(dir)
	if err != nil {
		_, _ = fmt.Fprintln(errw, err)
		return 1
	}
	defer func() { _ = db.Close() }()
	ctx, stop := untilStopped()
	defer stop()
	return fn(ctx, db)
}

func fail(errw io.Writer, msg string, err error) int {
	_, _ = fmt.Fprintf(errw, "%s: %v\n", msg, err)
	return 1
}

func usageError(errw io.Writer, text string) int {
	_, _ = fmt.Fprintln(errw, "usage: packtrace "+text)
	return 2
}

func stats(args []string, out, errw io.Writer) int {
	dir, ok := parse("stats", args, errw, nil)
	if !ok {
		return usageError(errw, "stats [--data DIR]")
	}
	return withStore(dir, errw, func(ctx context.Context, db *store.Store) int {
		buckets, err := db.Stats(ctx, time.Now())
		if err != nil {
			return fail(errw, "cannot read statistics", err)
		}
		owned, err := db.Ownership(ctx)
		if err != nil {
			return fail(errw, "cannot read statistics", err)
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "Imported\tReports\tWith inputs\tInput bytes\tResult bytes")
		for _, b := range buckets {
			_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\n", b.Label, b.Reports, b.WithInputs, b.InputBytes,
				b.ResultBytes)
		}
		_, _ = fmt.Fprintf(tw, "\nWithout an account\tReports\tBattery tests\nPublic reports\t%d\t0\n"+
			"VIN histories\t%d\t%d\n", owned.PublicReports, owned.VINReports, owned.VINTests)
		_, _ = fmt.Fprintf(tw, "Deleted accounts\t%d\t%d\n\nAccounts: %d\n", owned.FormerReports, owned.FormerTests,
			owned.Accounts)
		if err = tw.Flush(); err != nil {
			return 1
		}
		return 0
	})
}

func parseAge(s string) (time.Duration, error) {
	const day = 24 * time.Hour
	d, err := time.ParseDuration(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int64
		n, err = strconv.ParseInt(days, 10, 64)
		if err == nil && (n < 1 || n > math.MaxInt64/int64(day)) {
			err = errors.New("days out of range")
		}
		if err == nil {
			d = time.Duration(n) * day
		}
	}
	if err == nil && d <= 0 {
		err = errors.New("age must be positive")
	}
	if err != nil {
		return 0, err
	}
	return d, nil
}

func retention(args []string, out, errw io.Writer) int {
	var age string
	var yes bool
	dir, ok := parse("retention", args, errw, func(fs *flag.FlagSet) {
		fs.StringVar(&age, "older-than", "", "import age such as 180d or 4320h")
		fs.BoolVar(&yes, "yes", false, "apply instead of a dry run")
	})
	d, err := parseAge(age)
	if !ok || err != nil {
		return usageError(errw, "retention --older-than AGE [--data DIR] [--yes]")
	}
	cutoff := time.Now().Add(-d)
	return withStore(dir, errw, func(ctx context.Context, db *store.Store) int {
		n, size, err := db.Expire(ctx, cutoff, yes)
		if err != nil && n > 0 {
			_, _ = fmt.Fprintf(errw, "Removed the original inputs of %d reports (%d bytes) before the error. "+
				"Repeat the command to continue.\n", n, size)
		}
		if err != nil {
			return fail(errw, "retention failed", err)
		}
		if !yes {
			_, _ = fmt.Fprintf(out, "Dry run: %d reports imported before %s would lose their original inputs "+
				"(%d bytes). Reports stay. Repeat with --yes to apply.\n", n, cutoff.UTC().Format(time.RFC3339), size)
			return 0
		}
		_, _ = fmt.Fprintf(out, "Removed the original inputs of %d reports (%d bytes). "+
			"Recalculation is disabled for them.\n", n, size)
		return 0
	})
}

func summary(s store.Summary) string {
	text := fmt.Sprintf("schema %d, %d reports, %d entered battery tests, %d recalculated from stored inputs",
		s.Version, s.Reports, s.Tests, s.Recalculated)
	if s.Accounts > 0 {
		text += fmt.Sprintf(", %d accounts, %d reports without an owner", s.Accounts, s.Unowned)
	}
	if s.Changed > 0 {
		text += fmt.Sprintf(", %d from another version analyzed differently", s.Changed)
	}
	if s.Unknown > 0 {
		text += fmt.Sprintf(", %d with a profile unknown to this version", s.Unknown)
	}
	return text
}

func backup(args []string, out, errw io.Writer) int {
	var file string
	dir, ok := parse("backup", args, errw, func(fs *flag.FlagSet) {
		fs.StringVar(&file, "out", "", "new backup file")
	})
	if !ok || file == "" {
		return usageError(errw, "backup --out FILE [--data DIR]")
	}
	if !onSQLite("backup", errw) {
		return 1
	}
	return withStore(dir, errw, func(ctx context.Context, db *store.Store) int {
		sum, err := db.Backup(ctx, file)
		if err != nil {
			return fail(errw, "backup failed", err)
		}
		_, _ = fmt.Fprintf(out, "Backup written and verified: %s. It contains original inputs. Encrypt it.\n",
			summary(sum))
		return 0
	})
}

func restore(args []string, out, errw io.Writer) int {
	var file string
	var yes bool
	dir, ok := parse("restore", args, errw, func(fs *flag.FlagSet) {
		fs.StringVar(&file, "from", "", "backup file")
		fs.BoolVar(&yes, "yes", false, "replace the database instead of a dry run")
	})
	if !ok || file == "" {
		return usageError(errw, "restore --from FILE [--data DIR] [--yes]")
	}
	if !onSQLite("restore", errw) {
		return 1
	}
	ctx, stop := untilStopped()
	defer stop()
	if !yes {
		// A verification on another machine has no data directory. Use the directory of the backup then.
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			dir = filepath.Dir(file)
		}
		sum, err := store.Verify(ctx, file, dir)
		if err != nil {
			return fail(errw, "backup verification failed", err)
		}
		_, _ = fmt.Fprintf(out, "Dry run: backup verified (%s). Stop the server, then repeat with --yes "+
			"to replace the database.\n", summary(sum))
		return 0
	}
	return replace(ctx, dir, file, out, errw)
}

func replace(ctx context.Context, dir, file string, out, errw io.Writer) int {
	sum, aside, err := store.RestoreInto(ctx, dir, file)
	if aside != "" {
		_, _ = fmt.Fprintf(out, "This version cannot read the former database. It is now %s. It contains private data. "+
			"Delete it when you no longer need it.\n", aside)
	}
	if err != nil {
		return fail(errw, "restore failed", err)
	}
	_, _ = fmt.Fprintf(out, "Restored and verified: %s.\n", summary(sum))
	return 0
}
