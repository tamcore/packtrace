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

const deleteUsage = "delete --vin VIN [--report ID [--scope report|sources] [--yes]] [--data DIR]"

func remove(args []string, out, errw io.Writer) int {
	var vin, id, scope string
	var yes bool
	dir, ok := parse("delete", args, errw, func(fs *flag.FlagSet) {
		fs.StringVar(&vin, "vin", "", "vehicle identification number")
		fs.StringVar(&id, "report", "", "report ID; omit to list the vehicle's reports")
		fs.StringVar(&scope, "scope", string(store.ScopeReport), "report or sources")
		fs.BoolVar(&yes, "yes", false, "delete instead of a dry run")
	})
	v, valid := store.VehicleFor(vin)
	sc := store.Scope(scope)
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
			_, _ = fmt.Fprintf(out, "Deleted report %s with its inputs, confirmations and dashboard readings"+
				" (%d input bytes).\n", id, size)
		}
		return 0
	})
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
	return 0
}
