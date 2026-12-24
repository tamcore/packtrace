package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"syscall"
	"testing"
	"time"
)

const (
	noTable       = "SQLSTATE 42P01"
	plainError    = "*errors.errorString"
	classCanceled = "canceled"
)

func TestErrorClassRepeatsNoText(t *testing.T) {
	const canary = "canary"
	_, number := strconv.Atoi(canary)
	_, date := time.Parse(time.DateOnly, canary)
	var v struct{ Name int }
	syntax, kind := json.Unmarshal([]byte(canary), &v), json.Unmarshal([]byte(`{"Name":912345.5}`), &v)
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"text":     {errors.New("postgres://" + canary), plainError},
		"syntax":   {syntax, "*json.SyntaxError"},
		"joined":   {errors.Join(kind, errors.New(canary)), "*json.UnmarshalTypeError"},
		"date":     {date, "*time.ParseError"},
		"file":     {&fs.PathError{Op: "open", Path: canary, Err: syscall.ENOENT}, "syscall.Errno"},
		"ended":    {fmt.Errorf("%s: %w", canary, context.Canceled), classCanceled},
		"late":     {fmt.Errorf("%s: %w", canary, context.DeadlineExceeded), "timeout"},
		"postgres": {fmt.Errorf("%s: %w", canary, serverError{canary, noTable}), noTable},
		"address":  {serverError{text: canary}, "no connection"},
		"scanning": {fmt.Errorf("sql: converting %q: %w", canary, number), plainError},
	} {
		if got := ErrorClass(c.err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestOnlyALockOrAFullPoolIsBusy(t *testing.T) {
	for state, want := range map[string]bool{"SQLSTATE 55P03": true, "SQLSTATE 53300": true, noTable: false,
		"": false} {
		if IsBusy(fmt.Errorf("save: %w", serverError{state: state})) != want {
			t.Error(state)
		}
	}
	if IsBusy(context.Canceled) || IsBusy(nil) {
		t.Error("another error is busy")
	}
}

func TestErrorClassHasTheCodeOfSQLite(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	err = db.db.QueryRowContext(t.Context(), "SELECT 1 FROM missing WHERE x=?", "canary").Scan(&n)
	if got := ErrorClass(err); got != "sqlite 1" {
		t.Error(got)
	}
}
