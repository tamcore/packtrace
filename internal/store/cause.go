package store

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"

	"modernc.org/sqlite"
)

// serverError replaces an error of PostgreSQL. It has the SQLSTATE, or a fixed text if no server answered.
type serverError struct{ text, state string }

func (e serverError) Error() string { return e.text }

// Primary result codes of SQLite.
const (
	sqliteBusy    = 5
	sqliteLocked  = 6
	sqliteCorrupt = 11
	sqliteNotADB  = 26
)

// cannotRead reports that this version cannot read a SQLite database at all.
func cannotRead(err error) bool {
	e, ok := errors.AsType[*sqlite.Error](err)
	return errors.Is(err, errVersion) || ok && (e.Code()&0xff == sqliteCorrupt || e.Code()&0xff == sqliteNotADB)
}

// IsBusy reports that another write holds the lock or that no connection is free, so a new attempt can work.
func IsBusy(err error) bool {
	if e, ok := errors.AsType[serverError](err); ok {
		return e.state == "SQLSTATE 55P03" || e.state == "SQLSTATE 53300"
	}
	e, ok := errors.AsType[*sqlite.Error](err)
	return ok && (e.Code()&0xff == sqliteBusy || e.Code()&0xff == sqliteLocked)
}

// ErrorClass names the kind of an error for the log: a fixed word, a code of the database or the Go type. It never
// repeats the text of the error, which can quote stored values, file names or addresses.
func ErrorClass(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, sql.ErrConnDone):
		return "connection lost"
	case errors.Is(err, ErrNoSpace):
		return "volume full"
	}
	if e, ok := errors.AsType[serverError](err); ok {
		return cmp.Or(e.state, "no connection")
	}
	if e, ok := errors.AsType[*sqlite.Error](err); ok {
		return "sqlite " + strconv.Itoa(e.Code())
	}
	return fmt.Sprintf("%T", root(err))
}

func root(err error) error {
	for {
		next := errors.Unwrap(err)
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			next = joined.Unwrap()[0]
		}
		if next == nil {
			return err
		}
		err = next
	}
}
