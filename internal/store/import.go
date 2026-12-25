package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
	"uuid"

	"github.com/tamcore/packtrace/internal/battery"
)

// Upload is the input of one report with its analysis.
type Upload struct {
	Report  battery.Report
	Profile battery.Profile
	Raw     []string
	Name    string
	// Attempt is empty, or the same ID in each attempt to save this upload. A commit can succeed although its answer is
	// lost.
	Attempt string
	// Once also finds an equal CSV in the history, not only an equal native recording.
	Once bool
}

// Saved is the report of an upload. Known means that the history already had it.
type Saved struct {
	ID    string
	Known bool
}

// Import saves all uploads or none, and only while token is a live session of v, checked in the same transaction. A
// password change ends all sessions, so an upload authorized before it is refused with ErrDenied. An equal import of
// a native recording, or of any recording with Once, returns the report that already exists, and so does an upload with
// the ID of an earlier attempt in v. ErrNoSpace refuses uploads that need the reserved space.
func (s *Store) Import(ctx context.Context, token string, v Vehicle, now time.Time, uploads []Upload) ([]Saved,
	error) {
	return s.save(ctx, v, now, uploads, func(write func(*sql.Tx) error) error {
		return s.inSession(ctx, token, v, now, write)
	})
}

// save runs one transaction for all uploads, and a second one if the first finds no space. The caller authorizes the
// write in run.
func (s *Store) save(ctx context.Context, v Vehicle, now time.Time, uploads []Upload,
	run func(func(*sql.Tx) error) error) (out []Saved, err error) {
	try := func() error {
		return run(func(tx *sql.Tx) error {
			free, err := s.space(ctx, tx)
			if err == nil {
				out, err = saveAll(ctx, tx, v, now, uploads, free)
			}
			return err
		})
	}
	if err = try(); errors.Is(err, ErrNoSpace) {
		// The log keeps the size of the largest write until it is emptied, which needs the end of the transaction.
		if failed := s.flush(ctx, s.db.pool, readyTimeout); failed != nil && !errors.Is(failed, ErrLogInUse) {
			return nil, errors.Join(err, failed)
		}
		err = try()
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func saveAll(ctx context.Context, tx *sql.Tx, v Vehicle, now time.Time, uploads []Upload, free space) ([]Saved, error) {
	out := make([]Saved, len(uploads))
	size := int64(0)
	for i, u := range uploads {
		var err error
		if out[i].ID, out[i].Known, err = existing(ctx, tx, v, u); err != nil {
			return nil, err
		}
		if out[i].Known {
			continue
		}
		n, err := u.size()
		if err != nil {
			return nil, err
		}
		if size += n; !free.holds(size) {
			return nil, ErrNoSpace
		}
		// The history is sorted by time, so each report of a batch needs its own.
		at := now.Add(time.Duration(i))
		if err = insert(ctx, tx, out[i].ID, v, at, u.Report, u.Profile, u.Raw, u.Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// size returns about the bytes that the upload needs in the database.
func (u Upload) size() (int64, error) {
	n, err := u.Report.Size()
	for _, raw := range u.Raw {
		n += len(raw)
	}
	return int64(n), err
}

// existing returns the report that v already has of the upload, or the ID for a new one.
func existing(ctx context.Context, tx *sql.Tx, v Vehicle, u Upload) (string, bool, error) {
	id, saved, err := attempted(ctx, tx, v, u.Attempt)
	if err != nil || saved || u.Report.Native == nil && !u.Once {
		return id, saved, err
	}
	old, err := imported(ctx, tx, v, u.Profile, u.Raw, u.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return id, false, nil
	}
	return old, err == nil, err
}

// attempted returns the ID for the report of u in v, and whether an earlier attempt has saved it.
func attempted(ctx context.Context, tx *sql.Tx, v Vehicle, attempt string) (string, bool, error) {
	if attempt == "" {
		return newReportID(), false, nil
	}
	id, err := attemptID(attempt, v)
	if err != nil {
		return "", false, err
	}
	const query = "SELECT id FROM reports WHERE vehicle=?1 AND owner IS NOT DISTINCT FROM ?2 AND id=?3"
	err = tx.QueryRowContext(ctx, query, rowsOf(v, id)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return id, false, nil
	}
	return id, err == nil, err
}

// attemptID returns the same ID for each attempt to save an upload in v, and another one for every other vehicle,
// because the user can select another vehicle after a failure. It keeps the time of the attempt.
func attemptID(attempt string, v Vehicle) (string, error) {
	id, err := uuid.Parse(attempt)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(attempt + " " + v.Owner + " " + v.Key))
	const version, variant = 6, 8 // these bytes begin with fixed bits
	copy(id[version+1:variant], sum[:])
	copy(id[variant+1:], sum[1:])
	return id.String(), nil
}

// imported finds the report of v that holds the same recording with the same profile, or returns
// sql.ErrNoRows. It compares with the stored original, so there is no second value to keep or to delete. Without a
// name every report of the recording counts, first an unnamed one.
func imported(ctx context.Context, tx *sql.Tx, v Vehicle, p battery.Profile, raw []string, name string) (string,
	error) {
	profile, err := encodeProfile(p)
	if err != nil {
		return "", err
	}
	const query = `SELECT id FROM reports WHERE vehicle=?1 AND owner IS NOT DISTINCT FROM ?2
AND inputs_expired IS NULL AND second_export IS NULL
AND length(first_export)=?6 AND first_export=?3 AND profile=?4 AND (?5='' OR name=?5)
ORDER BY name IS NOT NULL,created DESC,id LIMIT 1`
	var id string
	err = tx.QueryRowContext(ctx, query, rowsOf(v, []byte(raw[0]), profile, name, len(raw[0]))...).Scan(&id)
	return id, err
}
