package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/tamcore/packtrace/internal/battery"
)

const (
	// summarySchema adds the summaries of the reports.
	summarySchema = 12
	summaryTable  = "summaries"

	// summaryFields has the columns of entryFields. SQLite must follow the whole result and all sources to read a
	// column behind them, so the query takes only columns of the index vehicle_history from the reports.
	summaryFields = "r.id,r.created,s.data,s.engine,r.name,r.inputs_expired IS NOT NULL,s.profile," +
		"(SELECT captured FROM captures c WHERE c.report=r.id AND c.owner IS NOT DISTINCT FROM r.owner)"
	// A report without a summary must fail and not disappear.
	fromSummaries = " FROM reports r LEFT JOIN summaries s ON s.report=r.id"
	listed        = fromSummaries + " WHERE r.vehicle=? AND r.owner IS NOT DISTINCT FROM ? ORDER BY r.created DESC,r.id"
)

// summarize saves what the histories need of the report id beside its result.
func summarize(ctx context.Context, tx *sql.Tx, id string, r battery.Report) error {
	data, intervals, err := encodeSummary(r)
	if err != nil {
		return err
	}
	const query = `INSERT INTO summaries(report,engine,profile,data,intervals)
SELECT id,engine,profile,?,? FROM reports WHERE id=?`
	return found(tx.ExecContext(ctx, query, data, intervals, id))
}

func encodeSummary(r battery.Report) (data, intervals []byte, err error) {
	short := r.Reduced()
	if intervals, err = json.Marshal(short.Intervals); err != nil {
		return nil, nil, err
	}
	short.Intervals = nil
	data, err = json.Marshal(short)
	return data, intervals, err
}

func decodeSummary(data, intervals []byte) (battery.Report, error) {
	var r battery.Report
	return r, errors.Join(json.Unmarshal(data, &r), json.Unmarshal(intervals, &r.Intervals))
}

// addSummaries must run after the script for version. It has one result at a time in memory.
func addSummaries(ctx context.Context, tx *sql.Tx, version int) error {
	if version != summarySchema {
		return nil
	}
	ids, err := reportIDs(ctx, tx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		var data []byte
		if err = tx.QueryRowContext(ctx, "SELECT result FROM reports WHERE id=?", id).Scan(&data); err != nil {
			return err
		}
		var r battery.Report
		if json.Unmarshal(data, &r) != nil { // the error can contain a stored value
			return fmt.Errorf("the stored result of report %s is malformed", id)
		}
		if err = summarize(ctx, tx, id, r); err != nil {
			return err
		}
	}
	return nil
}

func reportIDs(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM reports")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// summary is a row of summaries, or empty without one.
type summary struct{ engine, profile, data, intervals []byte }

// errSummary has no stored value.
var errSummary = errors.New("the summary of a report is missing or does not match the report")

// matches compares the summary with the report that it belongs to. It compares the decoded values, because another
// version can encode the same values in another way.
func (s summary) matches(r battery.Report, engine, profile []byte) error {
	data, intervals, err := encodeSummary(r)
	if err != nil {
		return err
	}
	want, err := decodeSummary(data, intervals)
	if err != nil {
		return err
	}
	got, err := decodeSummary(s.data, s.intervals)
	if err != nil || !bytes.Equal(s.engine, engine) || !bytes.Equal(s.profile, profile) || !reflect.DeepEqual(got, want) {
		return errSummary
	}
	return nil
}

// List returns the reports of v without their intervals, the newest import first. Get has the complete result.
func (s *Store) List(ctx context.Context, v Vehicle) ([]Entry, error) {
	var all []saved
	err := s.each(ctx, "SELECT "+summaryFields+listed, v, func(row scanner) error {
		e, err := scan(row, v)
		all = append(all, e)
		return err
	})
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range all {
		decoded, err := e.decode()
		if err != nil {
			return nil, err
		}
		out = append(out, decoded)
	}
	return out, nil
}
