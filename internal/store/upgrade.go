package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"uuid"
)

// accountSchema creates the tables of reports and vehicles again, with an owner and other report IDs.
const accountSchema = 11

// ErrOldData refuses a database whose reports or entries are from before accountSchema. The text is for the operator.
var ErrOldData = errors.New("this database has reports or entries from before schema 11, and this version does not " +
	"convert them. Nothing was changed. Make a backup with the previous release, keep the old database for it, and " +
	"start this version with a new data directory or a new PostgreSQL schema. " +
	"See docs/operations.md, section \"Start with a new database\"")

const reportTable = "reports"

// entryTables hold what a user adds to a report.
var entryTables = []string{"confirmations", "dashboards", "captures"}

// replacedTables are created again by accountSchema. The tables for the access by VIN stay as they are.
var replacedTables = append([]string{reportTable, "profile_preferences", "independent_tests"}, entryTables...)

// refuseOldData must run before the script for version. The rollback of tx then also undoes earlier scripts.
func refuseOldData(ctx context.Context, tx *sql.Tx, version int) error {
	if version != accountSchema {
		return nil
	}
	checks := slices.Clone(replacedTables)
	for i, table := range checks {
		checks[i] = "EXISTS(SELECT 1 FROM " + table + ")"
	}
	var filled bool
	if err := tx.QueryRowContext(ctx, "SELECT "+strings.Join(checks, " OR ")).Scan(&filled); err != nil {
		return err
	}
	if filled {
		return ErrOldData
	}
	return nil
}

// NewAttempt returns an ID for an upload whose save can be repeated.
func NewAttempt() string { return newReportID() }

func newReportID() string { return uuid.NewV7().String() }

// checkUUID checks the ID of a report or an account. It returns sql.ErrNoRows, as for an unknown one, if id is not a
// UUID in its canonical form.
func checkUUID(id string) error {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return sql.ErrNoRows
	}
	return nil
}
