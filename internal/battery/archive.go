package battery

import (
	"archive/zip"
	"compress/flate"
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

var (
	errBroken = archiveError("it is damaged or incomplete")
	errTwice  = archiveError("two entries have the same path")
	errLarge  = archiveError(fmt.Sprintf("its content has more than %d MiB after unpacking", maxUnpacked>>20))

	errUnnamed = errors.New("a CSV recording does not say which vehicle it comes from. Import it on its own")
)

func archiveError(reason string) error {
	return fmt.Errorf("this ZIP archive cannot be imported: %s. Nothing was saved. Upload the recordings one "+
		"at a time, or make a new archive that contains only .brc files of one vehicle or only one CSV file", reason)
}

// Recording is a native recording or a CSV export in an archive. Place counts from 1. A damaged recording has no data.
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
	const export = "for example a TXT snapshot. Packtrace does not import it from an archive. " +
		"Open the vehicle and upload a snapshot there."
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

// Unpack reads all entries in memory and returns the recordings. It rejects the whole archive if any entry is unsafe,
// damaged or ambiguous. No error contains a name or content.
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
	packed, ok := payloads(src, z)
	if !ok {
		return a, errBroken
	}
	left := uint64(maxUnpacked)
	for _, f := range z.File {
		data, err := unpack(f, packed[f], left)
		if err == nil && !strings.HasSuffix(f.Name, "/") {
			err = a.add(f.Name, data)
		}
		if err != nil {
			return Archive{}, err
		}
		left -= uint64(len(data))
	}
	return a, a.settle()
}

// settle refuses an archive without a recording. A CSV proves no vehicle, so it can only be the only recording.
func (a *Archive) settle() error {
	exports := 0
	for _, r := range a.Recordings {
		if isExport(r.Data) {
			exports++
		}
	}
	switch {
	case a.Total == 0:
		reason := "it contains no Car Scanner recording (.brc or .csv). " + strings.Join(a.Notes(), " ")
		return archiveError(strings.TrimRight(reason, ". "))
	case exports < 2 && exports == len(a.Recordings):
		return nil
	case exports == len(a.Recordings):
		return archiveError(fmt.Sprintf("it contains %d different CSV recordings, and a CSV does not say which vehicle "+
			"it comes from", exports))
	}
	for i := range a.Recordings {
		if isExport(a.Recordings[i].Data) {
			a.Recordings[i].Err = errUnnamed
		}
	}
	return nil
}

// isExport recognizes both CSV layouts by the header, like an upload without an archive.
func isExport(data string) bool {
	text, err := prepare(data)
	header, _, _ := strings.Cut(text, "\n")
	if err != nil || isBRC(text) || !isRecording(header) {
		return false
	}
	_, _, _, err = table(text, header)
	return err == nil
}

// unpack reads at most one byte more than allowed. All packed bytes must belong to the data, also in a folder.
func unpack(f *zip.File, packed string, left uint64) (string, error) {
	src := strings.NewReader(packed)
	r := io.Reader(src)
	if f.Method == zip.Deflate {
		r = flate.NewReader(src)
	}
	var b strings.Builder
	sum := crc32.NewIEEE()
	most := min(left, f.UncompressedSize64)
	n, err := io.Copy(io.MultiWriter(&b, sum), io.LimitReader(r, int64(most)+1))
	switch size := uint64(n); {
	case err != nil:
		return "", errBroken
	case size > left:
		return "", errLarge
	case size != f.UncompressedSize64 || sum.Sum32() != f.CRC32 || src.Len() != 0:
		return "", errBroken
	}
	return b.String(), nil
}

// add sorts an entry by its content. The name only prevents that a damaged recording is counted as another file.
func (a *Archive) add(name, data string) error {
	base := strings.ToLower(path.Base(name))
	switch {
	case isBRC(data):
		a.keep(data)
	case packed(data):
		return archiveError("it contains another archive")
	case packaging(name, base):
		a.System++
	case isExport(data):
		a.keep(data)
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

func (a *Archive) keep(data string) {
	a.Total++
	if slices.ContainsFunc(a.Recordings, func(r Recording) bool { return r.Data == data }) {
		a.Repeats++
		return
	}
	a.Recordings = append(a.Recordings, Recording{Place: a.Total, Data: data})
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
		case f.Flags&flagEncrypted != 0:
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
