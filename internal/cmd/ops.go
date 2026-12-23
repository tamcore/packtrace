package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

// command output never contains VINs, input bytes, coordinates or session tokens.
type command func(args []string, out, errw io.Writer) int

var commands = map[string]command{
	"stats": stats, "retention": retention, "backup": backup, "restore": restore, "delete": remove,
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

func withStore(dir string, errw io.Writer, fn func(context.Context, *store.Store) int) int {
	db, err := store.Open(dir)
	if err != nil {
		_, _ = fmt.Fprintln(errw, "cannot open state directory")
		return 1
	}
	defer func() { _ = db.Close() }()
	return fn(context.Background(), db)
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
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "Imported\tReports\tWith inputs\tInput bytes\tResult bytes")
		for _, b := range buckets {
			_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\n", b.Label, b.Reports, b.WithInputs, b.InputBytes,
				b.ResultBytes)
		}
		if err = tw.Flush(); err != nil {
			return 1
		}
		return 0
	})
}

func parseAge(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int
		n, err = strconv.Atoi(days)
		d = time.Duration(n) * 24 * time.Hour
	}
	if err == nil && d <= 0 {
		err = errors.New("age must be positive")
	}
	return d, err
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
	text := fmt.Sprintf("schema %d, %d reports, %d recalculated from stored inputs", s.Version, s.Reports,
		s.Recalculated)
	if s.Changed > 0 {
		text += fmt.Sprintf(", %d from another version analyzed differently", s.Changed)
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
	if !yes {
		sum, err := store.Verify(context.Background(), file)
		if err != nil {
			return fail(errw, "backup verification failed", err)
		}
		_, _ = fmt.Fprintf(out, "Dry run: backup verified (%s). Stop the server, then repeat with --yes "+
			"to replace the database.\n", summary(sum))
		return 0
	}
	return withStore(dir, errw, func(ctx context.Context, db *store.Store) int {
		sum, err := db.Restore(ctx, file)
		if err != nil {
			return fail(errw, "restore failed", err)
		}
		_, _ = fmt.Fprintf(out, "Restored and verified: %s.\n", summary(sum))
		return 0
	})
}
