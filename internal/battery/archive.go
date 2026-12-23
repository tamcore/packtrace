package battery

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// Limits of a ZIP archive, see docs/brc.md. They count what is really there, never what the archive declares.
const (
	maxEntries  = 100      // files and folders
	maxUnpacked = 16 << 20 // bytes after unpacking, for one entry and for all entries together
	maxPath     = 1024     // bytes of the path of an entry
)

const (
	localHeader     = "PK\x03\x04"
	directoryHeader = "PK\x01\x02"
	directoryEnd    = "PK\x05\x06"
	archiveExtra    = "PK\x06\x08"

	localSize = 30 // bytes of a local header before the name
	endSize   = 22 // bytes of the end record before the comment
	encrypted = 1  // flag of an entry
)

var (
	errBroken = archiveError("it is damaged or incomplete")
	errTwice  = archiveError("two entries have the same path")
	errLarge  = archiveError(fmt.Sprintf("its content has more than %d MiB after unpacking", maxUnpacked>>20))
)

func archiveError(reason string) error {
	return fmt.Errorf("this ZIP archive cannot be imported: %s. Nothing was saved. Upload the .brc files one at a "+
		"time, or make a new archive that contains only .brc files", reason)
}

// Recording is one native recording of an archive. Place counts from 1. A recording with an error has no data.
type Recording struct {
	Place int
	Data  string
	Err   error
}

// Archive holds the different recordings of a ZIP archive. Total also counts the repeated ones.
type Archive struct {
	Recordings []Recording
	Total      int
	Extras
}

// Extras counts what an import leaves out. It has no names.
type Extras struct{ Repeats, Texts, Others, System int }

// Notes tells the user the number and the kind of the entries that were left out.
func (x Extras) Notes() []string {
	var out []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			out = append(out, "1 "+one)
		case n > 1:
			out = append(out, fmt.Sprintf("%d %s", n, many))
		}
	}
	const imported = " in the archive more than once. Packtrace uses equal recordings only once."
	add(x.Repeats, "recording is"+imported, "recordings are"+imported)
	const export = "for example a CSV or TXT export. Packtrace does not import it from an archive. " +
		"Open the vehicle and upload an export there."
	add(x.Texts, "text file, "+export, "text files, "+export)
	const other = " of an unsupported kind. Packtrace does not import or keep "
	add(x.Others, "other file"+other+"it.", "other files"+other+"them.")
	const system = " of the operating system. Packtrace ignored "
	add(x.System, "system file"+system+"it.", "system files"+system+"them.")
	return out
}

// IsArchive looks only at the content. An archive must start at the first byte.
func IsArchive(src string) bool {
	return strings.HasPrefix(src, localHeader) || strings.HasPrefix(src, directoryEnd)
}

// Unpack reads all entries in memory and returns the native recordings. It rejects the whole archive if any entry is
// unsafe, damaged or ambiguous. No error contains a name or content.
func Unpack(src string) (Archive, error) {
	var a Archive
	// Counted here, because the zip package reads every entry of the directory before it returns.
	if strings.Count(src, directoryHeader) > maxEntries {
		return a, archiveError(fmt.Sprintf("it has more than %d entries", maxEntries))
	}
	z, err := zip.NewReader(strings.NewReader(src), int64(len(src)))
	if err != nil {
		return a, errBroken
	}
	if err = inspect(z.File); err != nil {
		return a, err
	}
	if !complete(src, z) {
		return a, errBroken
	}
	left := int64(maxUnpacked)
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		data, err := unpack(f, left)
		if err == nil {
			err = a.add(f.Name, data)
		}
		if err != nil {
			return Archive{}, err
		}
		left -= int64(len(data))
	}
	if a.Total == 0 {
		reason := "it contains no native Car Scanner recording (.brc). " + strings.Join(a.Notes(), " ")
		return a, archiveError(strings.TrimRight(reason, ". "))
	}
	return a, nil
}

func unpack(f *zip.File, left int64) (string, error) {
	r, err := f.Open()
	if err != nil {
		return "", errBroken
	}
	defer func() { _ = r.Close() }()
	var b strings.Builder
	sum := crc32.NewIEEE()
	n, err := io.Copy(io.MultiWriter(&b, sum), io.LimitReader(r, left+1))
	switch {
	case n > left:
		return "", errLarge
	case err != nil || sum.Sum32() != f.CRC32:
		return "", errBroken
	}
	return b.String(), nil
}

// add sorts an entry by its content. The name only prevents that a damaged recording is counted as another file.
func (a *Archive) add(name, data string) error {
	base := strings.ToLower(path.Base(name))
	switch {
	case isBRC(data):
		a.Total++
		if slices.ContainsFunc(a.Recordings, func(r Recording) bool { return r.Data == data }) {
			a.Repeats++
			return nil
		}
		a.Recordings = append(a.Recordings, Recording{Place: a.Total, Data: data})
	case packed(data):
		return archiveError("it contains another archive")
	case packaging(name, base):
		a.System++
	case strings.HasSuffix(base, ".brc") || strings.Contains(data, brcMagic[1:]):
		a.Total++
		a.Recordings = append(a.Recordings, Recording{Place: a.Total,
			Err: brcError("its header is damaged, or it is not a recording")})
	case utf8.ValidString(data) && !strings.Contains(data, "\x00"):
		a.Texts++
	default:
		a.Others++
	}
	return nil
}

func packed(data string) bool {
	const tarMark = 257 // position of the format name
	return IsArchive(data) || len(data) > tarMark && strings.HasPrefix(data[tarMark:], "ustar") ||
		slices.ContainsFunc([]string{"\x1f\x8b", "BZh", "\xfd7zXZ\x00", "7z\xbc\xaf\x27\x1c", "Rar!\x1a\x07",
			"\x28\xb5\x2f\xfd"}, func(magic string) bool { return strings.HasPrefix(data, magic) })
}

// packaging recognizes files that macOS and Windows add to folders and archives.
func packaging(name, base string) bool {
	return strings.HasPrefix(path.Clean(name), "__MACOSX/") || strings.HasPrefix(base, "._") ||
		slices.Contains([]string{".ds_store", "thumbs.db", "desktop.ini"}, base)
}

// inspect checks the directory before any entry is read.
func inspect(files []*zip.File) error {
	folders := map[string]bool{} // by path. false marks a file
	for _, f := range files {
		name, folder := strings.CutSuffix(f.Name, "/")
		mode := f.Mode()
		switch {
		case !safe(name):
			return archiveError("an entry has an unsafe path")
		case f.Flags&encrypted != 0:
			return archiveError("it is encrypted. Make an archive without a password")
		case f.Method != zip.Store && f.Method != zip.Deflate:
			return archiveError("it uses an unsupported compression")
		case !mode.IsRegular() && mode.Type() != fs.ModeDir || mode.IsDir() != folder:
			return archiveError("it contains a link or a special file")
		case folder && f.UncompressedSize64 != 0:
			return errBroken
		}
		key := strings.ToLower(path.Clean(name))
		if _, twice := folders[key]; twice {
			return errTwice
		}
		folders[key] = folder
	}
	return clashes(folders)
}

// clashes rejects a path that is a file and a folder at the same time.
func clashes(folders map[string]bool) error {
	for key := range folders {
		for up := path.Dir(key); up != "."; up = path.Dir(up) {
			if folder, listed := folders[up]; listed && !folder {
				return errTwice
			}
		}
	}
	return nil
}

func safe(name string) bool {
	return name != "" && len(name) <= maxPath && !strings.ContainsAny(name, "\\\x00") && name[0] != '/' &&
		(len(name) < 2 || name[1] != ':') && !slices.Contains(strings.Split(name, "/"), "..")
}

// complete walks over the archive from the first byte. Every entry must be in the directory with the same name and
// place, so that no recording is hidden and all programs see the same entries.
func complete(src string, z *zip.Reader) bool {
	if strings.LastIndex(src, directoryEnd)+endSize+len(z.Comment) != len(src) {
		return false
	}
	listed := make(map[int]*zip.File, len(z.File))
	for _, f := range z.File {
		at, err := f.DataOffset()
		if err != nil {
			return false
		}
		listed[int(at)] = f
	}
	if len(listed) != len(z.File) {
		return false
	}
	pos := 0
	for len(src)-pos >= localSize && strings.HasPrefix(src[pos:], localHeader) {
		lengths := []byte(src[pos+localSize-4 : pos+localSize])
		name := pos + localSize
		data := name + int(binary.LittleEndian.Uint16(lengths))
		end := data + int(binary.LittleEndian.Uint16(lengths[2:]))
		f := listed[end]
		if f == nil || end > len(src) || src[name:data] != f.Name || f.CompressedSize64 > uint64(len(src)-end) {
			return false
		}
		delete(listed, end)
		pos = following(src, end+int(f.CompressedSize64))
	}
	return len(listed) == 0
}

// following skips the optional record with sizes and checksum behind an entry, which has one of four lengths.
func following(src string, end int) int {
	for _, n := range []int{0, 12, 16, 20, 24} {
		if n > len(src)-end {
			break
		}
		for _, magic := range []string{localHeader, directoryHeader, directoryEnd, archiveExtra} {
			if strings.HasPrefix(src[end+n:], magic) {
				return end + n
			}
		}
	}
	return len(src)
}

// Join compares several recordings of one vehicle, so that one answer can serve all of them.
func (g Registry) Join(ms []Match) (Match, error) {
	var found []evidence
	for _, m := range ms {
		found = append(found, m.found...)
	}
	m, err := g.Current().compare(found)
	if err != nil {
		return Match{}, errors.New("the recordings need different vehicle profiles. Import them one at a time")
	}
	m.Doubts = nil // they are about two snapshots
	return m, nil
}
