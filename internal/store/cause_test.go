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
		"text":     {errors.New("postgres://" + canary), "*errors.errorString"},
		"syntax":   {syntax, "*json.SyntaxError"},
		"joined":   {errors.Join(kind, errors.New(canary)), "*json.UnmarshalTypeError"},
		"date":     {date, "*time.ParseError"},
		"file":     {&fs.PathError{Op: "open", Path: canary, Err: syscall.ENOENT}, "syscall.Errno"},
		"ended":    {fmt.Errorf("%s: %w", canary, context.Canceled), "canceled"},
		"late":     {fmt.Errorf("%s: %w", canary, context.DeadlineExceeded), "timeout"},
		"postgres": {fmt.Errorf("%s: %w", canary, serverError{canary, "SQLSTATE 42P01"}), "SQLSTATE 42P01"},
		"address":  {serverError{text: canary}, "no connection"},
		"scanning": {fmt.Errorf("sql: converting %q: %w", canary, number), "*errors.errorString"},
	} {
		if got := ErrorClass(c.err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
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
