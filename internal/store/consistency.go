package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// sameOwners finds a row with another owner than its report or vehicle, on both databases. The foreign keys accept a
// row without an owner beside a report with one, because they ignore NULL. A VIN history has no vehicle row, so its
// rows must have no owner.
func sameOwners(ctx context.Context, db *sql.DB) error {
	checks := slices.Clone(replacedTables)
	for i, table := range checks {
		parent, key := "vehicles", "vehicle"
		if slices.Contains(entryTables, table) {
			parent, key = reportTable, "report"
		}
		checks[i] = "SELECT '" + table + "' FROM " + table + " c LEFT JOIN " + parent + " p ON p.id=c." + key +
			" WHERE c.owner IS DISTINCT FROM p.owner"
	}
	return none(ctx, db, strings.Join(checks, " UNION ALL "), "has a row with another owner than its report or vehicle")
}

// complete finds rows that refer to nothing. Only the connections of the store enforce the references in SQLite.
func complete(ctx context.Context, db *sql.DB) error {
	return none(ctx, db, `SELECT "table" FROM pragma_foreign_key_check`,
		"has a row whose report, vehicle or account is missing")
}

// none expects no result. Otherwise the error names the table in the first one.
func none(ctx context.Context, db *sql.DB, query, problem string) error {
	var table string
	err := db.QueryRowContext(ctx, query+" LIMIT 1").Scan(&table)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("table %s %s", table, problem)
}

// consistent checks the references and the owners of a database copy, and counts its accounts.
func consistent(ctx context.Context, db *sql.DB, sum *Summary) error {
	if err := cmp.Or(complete(ctx, db), sameOwners(ctx, db)); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM accounts")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		if checkUUID(id) != nil {
			return errors.New("the database has an account with an unreadable ID")
		}
		sum.Accounts++
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	return db.QueryRowContext(ctx, "SELECT count(*) FROM reports WHERE owner IS NULL").Scan(&sum.Unowned)
}

// endAccountSessions prepares a copy for a restore. Its account sessions and codes could belong to an account that was
// deleted or changed after the backup.
func endAccountSessions(ctx context.Context, file string) error {
	dsn, err := fileDSN(file, "_pragma=secure_delete(on)")
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "DELETE FROM account_sessions; DELETE FROM account_codes")
	return errors.Join(err, db.Close())
}
