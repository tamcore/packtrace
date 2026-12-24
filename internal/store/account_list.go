package store

import (
	"context"
	"time"
)

// AccountEntry is an account in the list for an admin.
type AccountEntry struct {
	Account
	HasPassword    bool
	CodeEnd        time.Time // zero without a code that is still valid
	Reports, Tests int
}

// Accounts lists all accounts by their login. It is only for an admin or the operator.
func (s *Store) Accounts(ctx context.Context, now time.Time) ([]AccountEntry, error) {
	const query = `SELECT a.id,a.login,a.role,a.hash<>'',coalesce(c.expires,0),
(SELECT count(*) FROM reports WHERE owner=a.id),(SELECT count(*) FROM independent_tests WHERE owner=a.id)
FROM accounts a LEFT JOIN account_codes c ON c.account=a.id AND c.expires>? ORDER BY a.login`
	rows, err := s.db.QueryContext(ctx, query, now.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AccountEntry
	for rows.Next() {
		var e AccountEntry
		var end int64
		if err = rows.Scan(&e.ID, &e.Login, &e.Role, &e.HasPassword, &end, &e.Reports, &e.Tests); err != nil {
			return nil, err
		}
		if end != 0 {
			e.CodeEnd = time.Unix(end, 0).UTC()
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
