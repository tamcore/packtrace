package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"
)

// RestoreInto replaces the database in dir with the backup. It opens or creates this database only after a private copy
// of the backup has passed every check and the upgrade, so a rejected backup changes nothing. The copy is in dir, or in
// the nearest directory above it that exists. If this version cannot read the former database, it moves the files aside
// and returns their new name.
func RestoreInto(ctx context.Context, dir, backup string) (sum Summary, aside string, err error) {
	stage := dir
	for !there(stage) {
		stage = filepath.Dir(stage)
	}
	sum, err = rehearse(ctx, backup, stage, func(copied string) error {
		s, former, err := openToReplace(dir)
		aside = former
		if err != nil {
			return err
		}
		return errors.Join(s.swap(ctx, copied), s.Close())
	})
	return sum, aside, err
}

func there(dir string) bool {
	_, err := os.Stat(dir)
	return !errors.Is(err, os.ErrNotExist)
}

func openToReplace(dir string) (*Store, string, error) {
	s, err := Open(dir)
	if !cannotRead(err) {
		return s, "", err
	}
	aside, err := setAside(dir)
	if err != nil {
		return nil, aside, err
	}
	s, err = Open(dir)
	return s, aside, err
}

// setAside moves the database and its log into a new directory, so that it replaces none from an earlier restore.
func setAside(dir string) (string, error) {
	kept, err := os.MkdirTemp(dir, "unreadable-"+time.Now().UTC().Format("20060102T150405Z")+"-*")
	if err != nil {
		return "", err
	}
	if err = os.Rename(filepath.Join(dir, databaseFile), filepath.Join(kept, databaseFile)); err != nil {
		return "", errors.Join(err, os.Remove(kept))
	}
	aside := filepath.Join(kept, databaseFile)
	for _, name := range []string{databaseFile + "-wal", databaseFile + "-shm"} {
		err = os.Rename(filepath.Join(dir, name), filepath.Join(kept, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return aside, err
		}
	}
	return aside, nil
}

type restorer interface {
	NewRestore(string) (*sqlite.Backup, error)
}

// Restore replaces the live database with a copy of the backup that was verified and upgraded beforehand.
func (s *Store) Restore(ctx context.Context, path string) (Summary, error) {
	var live string
	const file = "SELECT file FROM pragma_database_list WHERE name='main'"
	if err := s.db.QueryRowContext(ctx, file).Scan(&live); err != nil {
		return Summary{}, err
	}
	return rehearse(ctx, path, filepath.Dir(live), func(copied string) error { return s.swap(ctx, copied) })
}

// swap replaces the live database with a verified copy.
func (s *Store) swap(ctx context.Context, copied string) error {
	if err := endAccountSessions(ctx, copied); err != nil {
		return err
	}
	if err := s.replace(ctx, copied); err != nil {
		return err
	}
	// After the replacement, an interrupt must not report a failure.
	_, err := inspect(context.WithoutCancel(ctx), s.db.pool)
	return err
}

func (s *Store) replace(ctx context.Context, path string) error {
	dsn, err := fileDSN(path, "mode=ro")
	if err != nil {
		return err
	}
	conn, err := s.db.pool.Conn(ctx)
	if err != nil {
		return err
	}
	err = conn.Raw(func(dc any) error {
		r, ok := dc.(restorer)
		if !ok {
			return errors.New("driver cannot restore")
		}
		b, err := r.NewRestore(dsn)
		if err != nil {
			return err
		}
		_, err = b.Step(-1)
		return errors.Join(err, b.Finish())
	})
	return errors.Join(err, conn.Close())
}
