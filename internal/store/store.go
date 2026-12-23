// Package store keeps one normalized JSON record per report in a private directory.
package store

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

type Entry struct {
	ID, Alias string
	Created   time.Time
	battery.Report
}

func (e Entry) Date() string { return e.Created.UTC().Format("02 Jan 2006 15:04 UTC") }

type Store struct {
	mu      sync.RWMutex
	dir     string
	records map[string]Entry
}

func Valid(alias string) bool {
	ok, _ := regexp.MatchString(`^[a-zA-Z0-9][a-zA-Z0-9 ._-]{0,31}$`, alias)
	return ok
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	probe, err := os.CreateTemp(dir, ".probe-")
	if err != nil {
		return nil, err
	}
	if err = probe.Close(); err != nil {
		return nil, err
	}
	if err = os.Remove(probe.Name()); err != nil {
		return nil, err
	}
	db := &Store{dir: dir, records: map[string]Entry{}}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range items {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		var e Entry
		if !f.Type().IsRegular() {
			return nil, errors.New("unexpected state file type")
		}
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &e) != nil || e.ID+".json" != f.Name() || !Valid(e.Alias) || len(e.ID) != 32 {
			return nil, errors.New("invalid report in state directory")
		}
		db.records[e.ID] = e
	}
	return db, nil
}

func (s *Store) Save(alias string, now time.Time, r battery.Report) (string, error) {
	if !Valid(alias) {
		return "", errors.New("invalid vehicle alias")
	}
	var buf [16]byte
	rand.Read(buf[:])
	id := hex.EncodeToString(buf[:])
	e := Entry{ID: id, Alias: alias, Created: now.UTC(), Report: r}
	b, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp := filepath.Join(s.dir, "."+id+".tmp")
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, id+".json")); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	s.records[id] = e
	return id, nil
}

func (s *Store) Get(id string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, found := s.records[id]
	return e, found
}

func (s *Store) List(alias string) []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Entry, 0, len(s.records))
	for _, e := range s.records {
		if alias == "" || e.Alias == alias {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Entry) int {
		return cmp.Or(b.Created.Compare(a.Created), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return os.ErrNotExist
	}
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil {
		return err
	}
	delete(s.records, id)
	return nil
}
