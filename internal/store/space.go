package store

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"os"
	"syscall"
)

// reserve is the space that every import leaves free. The write-ahead log needs up to 34 MiB of it for the largest
// import and 18 MiB for the deletion of the largest report, and the rest is for small writes.
const reserve = 64 << 20

// ErrNoSpace refuses an import that would use the reserve.
var ErrNoSpace = errors.New("not enough free space for the import")

// FreeSpace returns the bytes that this process can still write to the file system of file. Only tests replace it.
var FreeSpace = func(file string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(file, &st); err != nil {
		return 0, err
	}
	if st.Blocks == 0 {
		return 0, errors.New("the file system does not tell its size")
	}
	return int64(st.Bavail * uint64(st.Bsize)), nil
}

// space is what an import can use: the free bytes of the file system that no logged page needs, and the bytes of the
// pages that deletions left in the database file.
type space struct{ file, pages int64 }

var unlimited = space{file: math.MaxInt64}

// holds reports whether an import of size bytes leaves the reserve free. Until its checkpoint, it is also in the log,
// which cannot use the free pages but may use most of the reserve.
func (s space) holds(size int64) bool {
	logged := s.file - size - max(0, size-s.pages)
	return s.file+s.pages-size >= reserve && logged >= reserve/4
}

func (b sqliteBackend) space(ctx context.Context, tx *sql.Tx) (space, error) {
	size, err := fileSize(b.file) // before the free space, so that a checkpoint in between makes the result smaller
	free := int64(0)
	if err == nil {
		free, err = FreeSpace(b.file)
	}
	if err != nil {
		b.unmeasured.Do(func() {
			slog.WarnContext(ctx, "cannot read the free space, so imports have no limit", "error", err)
		})
		return unlimited, nil
	}
	const query = "SELECT freelist_count*page_size,page_count*page_size " +
		"FROM pragma_freelist_count,pragma_page_count,pragma_page_size"
	var pages, full int64
	err = tx.QueryRowContext(ctx, query).Scan(&pages, &full)
	// A reader can keep the pages of many imports in the log. The database file grows by them at the next checkpoint.
	return space{file: free - max(0, full-size), pages: pages}, err
}

func fileSize(name string) (int64, error) {
	info, err := os.Stat(name)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}
