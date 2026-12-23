package cmd

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	deleteUsage = "delete --vin VIN [--report ID [--scope report|sources] [--yes] | --scope preference|tests [--yes]]" +
		" [--data DIR]"
	// These scopes belong to the vehicle, not to a report.
	scopePreference = "preference"
	scopeTests      = "tests"
)

type vehicleAction func(ctx context.Context, db *store.Store, v store.Vehicle, yes bool, out, errw io.Writer) int

var vehicleScopes = map[string]vehicleAction{scopePreference: forget, scopeTests: dropTests}

func remove(args []string, out, errw io.Writer) int {
	var vin, id, scope string
	var yes bool
	dir, ok := parse("delete", args, errw, func(fs *flag.FlagSet) {
		fs.StringVar(&vin, "vin", "", "vehicle identification number")
		fs.StringVar(&id, "report", "", "report ID; omit to list the vehicle's reports")
		fs.StringVar(&scope, "scope", string(store.ScopeReport), "report, sources, preference or tests")
		fs.BoolVar(&yes, "yes", false, "delete instead of a dry run")
	})
	v, valid := store.VehicleFor(vin)
	sc := store.Scope(scope)
	if act := vehicleScopes[scope]; ok && valid && act != nil && id == "" {
		return withStore(dir, errw, func(ctx context.Context, db *store.Store) int {
			return act(ctx, db, v, yes, out, errw)
		})
	}
	if !ok || !valid || (sc != store.ScopeReport && sc != store.ScopeSources) {
		return usageError(errw, deleteUsage)
	}
	return withStore(dir, errw, func(ctx context.Context, db *store.Store) int {
		if id == "" {
			return list(ctx, db, v, out, errw)
		}
		size, err := db.Remove(ctx, v, id, sc, yes)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, _ = fmt.Fprintln(errw, "report not found for this vehicle")
			return 1
		case err != nil:
			return fail(errw, "deletion failed", err)
		case !yes:
			_, _ = fmt.Fprintf(out, "Dry run: scope %s would remove report %s data (%d input bytes). "+
				"Repeat with --yes to apply.\n", sc, id, size)
		case sc == store.ScopeSources:
			_, _ = fmt.Fprintf(out, "Removed the original inputs of report %s (%d bytes). "+
				"The report stays. Recalculation is disabled.\n", id, size)
		default:
			_, _ = fmt.Fprintf(out, "Deleted report %s with its inputs, profile, confirmations and dashboard "+
				"readings (%d input bytes). A remembered profile goes with the last report. "+
				"Entered battery tests stay.\n", id, size)
		}
		return 0
	})
}

func forget(ctx context.Context, db *store.Store, v store.Vehicle, yes bool, out, errw io.Writer) int {
	ref, err := db.Preference(ctx, v)
	if err != nil {
		return fail(errw, "cannot read the remembered profile", err)
	}
	if ref == nil {
		_, _ = fmt.Fprintln(errw, "this vehicle has no remembered profile")
		return 1
	}
	if !yes {
		_, _ = fmt.Fprintf(out, "Dry run: would forget the remembered profile %s. Reports stay. "+
			"Repeat with --yes to apply.\n", ref)
		return 0
	}
	if _, err = db.RemovePreference(ctx, v); err != nil {
		return fail(errw, "cannot forget the remembered profile", err)
	}
	_, _ = fmt.Fprintf(out, "Forgot the remembered profile %s. Reports stay.\n", ref)
	return 0
}

func dropTests(ctx context.Context, db *store.Store, v store.Vehicle, yes bool, out, errw io.Writer) int {
	n, err := db.RemoveTests(ctx, v, yes)
	switch {
	case err != nil:
		return fail(errw, "cannot delete the battery tests", err)
	case n == 0:
		_, _ = fmt.Fprintln(errw, "this vehicle has no entered battery tests")
		return 1
	case !yes:
		_, _ = fmt.Fprintf(out, "Dry run: would delete %d entered battery tests. Reports stay. "+
			"Repeat with --yes to apply.\n", n)
	default:
		_, _ = fmt.Fprintf(out, "Deleted %d entered battery tests. Reports stay.\n", n)
	}
	return 0
}

func list(ctx context.Context, db *store.Store, v store.Vehicle, out, errw io.Writer) int {
	entries, err := db.List(ctx, v)
	if err != nil {
		return fail(errw, "cannot list reports", err)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "Report\tImported\tKind\tInputs")
	for _, e := range entries {
		inputs := "kept"
		if e.Expired {
			inputs = "removed"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.ID, e.Date(), e.Kind, inputs)
	}
	if err = tw.Flush(); err != nil {
		return 1
	}
	n, err := db.RemoveTests(ctx, v, false)
	if err != nil {
		return fail(errw, "cannot count battery tests", err)
	}
	_, _ = fmt.Fprintf(out, "Entered battery tests: %d\n", n)
	return 0
}
