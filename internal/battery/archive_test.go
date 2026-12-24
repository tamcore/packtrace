package battery

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
)

const (
	tripFile = "canary-trip.brc"
	unsafeIn = "unsafe path"
	twiceIn  = "same path"
	brokenIn = "damaged or incomplete"
	largeIn  = "more than 16 MiB"
	nestedIn = "another archive"
)

func smallBRC(minute int) string {
	return brctest.FromLong(longHeader+"0;"+display+";80;%\n0;"+charged+";2000;kWh\n0;"+discharged+";-3000;kWh\n"+
		"60;"+display+";70;%\n60;"+charged+";2000;kWh\n60;"+discharged+";-3008;kWh\n",
		midnight.Add(time.Duration(minute)*time.Minute)).BRC()
}

func special(name string, mode fs.FileMode) brctest.File {
	f := brctest.Named(name, "target")
	f.SetMode(mode)
	return f
}

func unpacked(name, data string) brctest.File {
	return brctest.File{Name: name, Data: data}
}

func TestUnpackFindsRecordingsByContent(t *testing.T) {
	a, b, c := smallBRC(0), smallBRC(1), smallBRC(2)
	export := brctest.FromLong(sample(t, constantFile), midnight).Long()
	src := brctest.ZIP(
		unpacked("trips/", ""),
		brctest.Named("trips/one.brc", a),
		brctest.Named("trips/renamed.dat", b),
		brctest.Named("trips/copy.brc", a),
		brctest.Named("trips/broken.brc", "canary"),
		brctest.Named("trips/shifted.txt", "\n"+a),
		brctest.Named("trips/export.csv", export),
		brctest.Named("trips/notes.csv", "a;b\n1;2\n"),
		brctest.Named("photo.jpg", "\xff\xd8\x00"),
		brctest.Named("__MACOSX/trips/._one.brc", "\x00\x05\x16\x07"),
		brctest.Named("trips/.DS_Store", "\x00\x00\x00\x01Bud1"),
		unpacked("stored.brc", c),
	)
	if !IsArchive(src) || IsArchive(a) || IsArchive("") {
		t.Fatal("format")
	}
	got, err := Unpack(src)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 7 || got.Extras != (Extras{Repeats: 1, Texts: 1, Others: 1, System: 2}) {
		t.Fatalf("%d %+v", got.Total, got.Extras)
	}
	want := []Recording{{Place: 1, Data: a}, {Place: 2, Data: b}, {Place: 4}, {Place: 5}, {Place: 6, Data: export},
		{Place: 7, Data: c}}
	if len(got.Recordings) != len(want) {
		t.Fatal(len(got.Recordings))
	}
	for i, r := range got.Recordings {
		if r.Place != want[i].Place || r.Data != want[i].Data || (r.Err == nil) != isBRC(r.Data) {
			t.Errorf("%d: %d %v", i, r.Place, r.Err)
		}
	}
	notes := strings.Join(got.Notes(), " ")
	for _, part := range []string{"more than once", "1 text file", "1 other file", "2 system files"} {
		if !strings.Contains(notes, part) {
			t.Errorf("notes miss %q: %s", part, notes)
		}
	}
	if len(Extras{}.Notes()) != 0 {
		t.Error("notes about nothing")
	}
}

func TestUnpackFindsOneExport(t *testing.T) {
	rec := brctest.FromLong(sample(t, constantFile), midnight).WithLocation()
	for name, export := range map[string]string{"rows": rec.Long(), "wide": rec.Wide(";"), "commas": rec.Wide(","),
		"mark": "\ufeff" + rec.Long()} {
		got, err := Unpack(brctest.ZIP(unpacked("canary/", ""), brctest.Named("canary/any name", export),
			brctest.Named("canary/copy.brc", export), brctest.Named("canary/notes.txt", "canary"),
			brctest.Named("__MACOSX/canary/._any", export)))
		if err != nil || got.Total != 2 || got.Extras != (Extras{Repeats: 1, Texts: 1, System: 1}) ||
			len(got.Recordings) != 1 || got.Recordings[0] != (Recording{Place: 1, Data: export}) {
			t.Errorf("%s: %v %d %+v", name, err, got.Total, got.Extras)
		}
	}
}

type rejection struct{ src, want string }

func refused(t *testing.T, cases map[string]rejection) {
	t.Helper()
	for name, c := range cases {
		_, err := Unpack(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if s := err.Error(); !strings.Contains(s, "Nothing was saved") || strings.Contains(s, "canary") {
			t.Errorf("%s: wrong text %s", name, s)
		}
	}
}

func beside(more ...brctest.File) string {
	return brctest.ZIP(append([]brctest.File{brctest.Named(tripFile, smallBRC(0))}, more...)...)
}

func TestUnpackRejectsPaths(t *testing.T) {
	many := make([]brctest.File, maxEntries)
	for i := range many {
		many[i] = brctest.Named(strings.Repeat("f", i+1), "x")
	}
	refused(t, map[string]rejection{
		"traversal":       {beside(brctest.Named("a/../../canary", "x")), unsafeIn},
		"absolute":        {beside(brctest.Named("/canary", "x")), unsafeIn},
		"volume":          {beside(brctest.Named("C:canary", "x")), unsafeIn},
		"backslash":       {beside(brctest.Named(`..\canary`, "x")), unsafeIn},
		"zero byte":       {beside(brctest.Named("canary\x00.brc", "x")), unsafeIn},
		"no name":         {beside(brctest.Named("", "x")), unsafeIn},
		"long name":       {beside(brctest.Named(strings.Repeat("a/", maxPath)+"b", "")), unsafeIn},
		"folder escape":   {beside(unpacked("../canary/", "")), unsafeIn},
		"duplicate":       {beside(brctest.Named(tripFile, smallBRC(0))), twiceIn},
		"same path":       {beside(brctest.Named("./"+tripFile, "x")), twiceIn},
		"case":            {beside(brctest.Named(strings.ToUpper(tripFile), "x")), twiceIn},
		"file and folder": {beside(brctest.Named(tripFile+"/canary", "x")), twiceIn},
		"symbolic link":   {beside(special("canary", fs.ModeSymlink|0o777)), "link"},
		"device":          {beside(special("canary", fs.ModeDevice)), "link"},
		"entries":         {beside(many...), "more than 100 entries"},
	})
}

func TestUnpackRejectsContent(t *testing.T) {
	secret := brctest.Named("x.brc", smallBRC(1))
	secret.Flags = 1
	odd := brctest.Named("x.brc", "x")
	odd.Method = 12
	folder := unpacked("canary/", "")
	folder.UncompressedSize64 = 6
	whole := beside(brctest.Named("b.brc", smallBRC(1)))
	half := strings.Repeat("x", maxUnpacked/2)
	refused(t, map[string]rejection{
		"encrypted":   {beside(secret), "encrypted"},
		"method":      {odd.Raw(), "compression"},
		"folder data": {folder.Raw(), brokenIn},
		"nested zip":  {beside(brctest.Named("canary.brc", whole)), nestedIn},
		"nested gzip": {beside(brctest.Named("canary", "\x1f\x8b\x08")), nestedIn},
		"nested tar":  {beside(brctest.Named("canary", strings.Repeat("c", 257)+"ustar")), nestedIn},
		"large entry": {beside(brctest.Named("canary", half+half+"x")), largeIn},
		"large total": {beside(brctest.Named("a", half), brctest.Named("b", half)), largeIn},
		"empty":       {brctest.ZIP(), "no Car Scanner recording"},
		"texts only":  {brctest.ZIP(brctest.Named("canary.csv", "a;b")), "1 text file"},
		"two exports": {brctest.ZIP(brctest.Named("canary.csv", longHeader), brctest.Named("b.csv", longHeader+"\n")),
			"2 different CSV recordings"},
		"cut":          {whole[:len(whole)-1], brokenIn},
		"half":         {whole[:len(whole)/2], brokenIn},
		"trailing":     {whole + "x", brokenIn},
		"two archives": {whole + beside(), brokenIn},
		"hidden entry": {hidden(whole), brokenIn},
		"checksum": {strings.Replace(brctest.ZIP(unpacked("a.brc", smallBRC(0))), brctest.Vehicle, "canary-bicycle",
			1), brokenIn},
	})
}

// hidden removes the first entry from the directory at the end, but not from the archive.
func hidden(src string) string {
	begin, last := strings.Index(src, directoryHeader), strings.LastIndex(src, directoryEnd)
	next := begin + 4 + strings.Index(src[begin+4:], directoryHeader)
	end := []byte(src[last:])
	binary.LittleEndian.PutUint16(end[8:], 1)
	binary.LittleEndian.PutUint16(end[10:], 1)
	binary.LittleEndian.PutUint32(end[12:], uint32(last-next))
	return src[:begin] + src[next:last] + string(end)
}

// bomb holds blocks of 1000 zero bytes and declares another size.
func bomb(t testing.TB, blocks int, declared uint64) string {
	t.Helper()
	var b bytes.Buffer
	zeros := make([]byte, 1000)
	w, err := flate.NewWriter(&b, flate.BestCompression)
	if err == nil {
		_, err = w.Write(zeros)
	}
	if err = errors.Join(err, w.Flush()); err != nil {
		t.Fatal(err)
	}
	sum := crc32.NewIEEE()
	for range blocks {
		sum.Write(zeros)
	}
	const lastBlock = "\x01\x00\x00\xff\xff"
	data := strings.Repeat(b.String(), blocks) + lastBlock
	return brctest.File{Name: "a.brc", Method: zip.Deflate, CRC32: sum.Sum32(),
		CompressedSize64: uint64(len(data)), UncompressedSize64: declared, Data: data}.Raw()
}

// The declared size must select neither the memory nor the work.
func TestUnpackIgnoresDeclaredSizes(t *testing.T) {
	const blocks = 500_000
	for _, c := range []struct {
		blocks   int
		declared uint64
		want     string
	}{{blocks, 1000, brokenIn}, {blocks, blocks * 1000, largeIn}, {1, 1 << 60, brokenIn}, {1, 0, brokenIn},
		{1, 1000, ""}} {
		src := bomb(t, c.blocks, c.declared)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Unpack(src)
		runtime.ReadMemStats(&after)
		if c.want == "" != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d blocks declared as %d: %v", c.blocks, c.declared, err)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 8*maxUnpacked {
			t.Errorf("%d declared as %d: %d bytes allocated", c.blocks, c.declared, used)
		}
	}
}

func TestJoinAsksOnce(t *testing.T) {
	match := func(src string) Match {
		t.Helper()
		m, err := Shipped.Match([]string{src})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	short := match(smallBRC(0))
	full := match(brctest.FromLong(sample(t, constantFile), midnight).BRC())
	m, err := Shipped.Join([]Match{full, short})
	if err != nil || len(m.Fits) != 1 || len(m.Mappings) != 1 || len(m.Doubts) != 0 {
		t.Fatal(m, err)
	}
	if !slices.Contains(m.Fits[0].For, "Reads 3 battery signals of the export in supported units.") {
		t.Error("must show the weakest evidence", m.Fits[0].For)
	}
	if one, err := Shipped.Join([]Match{short}); err != nil || !slices.Equal(one.Fits[0].For, short.Fits[0].For) {
		t.Error(err)
	}
}

func FuzzUnpack(f *testing.F) {
	whole := brctest.ZIP(brctest.Named("a.brc", smallBRC(0)), brctest.Named("b/c.txt", "x"))
	f.Add([]byte(whole))
	f.Add([]byte(hidden(whole)))
	f.Add([]byte(brctest.ZIP(brctest.Named("a.csv", longHeader))))
	f.Add([]byte(brctest.ZIP(unpacked("a.brc", smallBRC(0)))))
	f.Add([]byte(bomb(f, 1000, 5)))
	for _, wide := range []bool{true, false} {
		src := brctest.Entries(streamed("a.brc", brctest.Tail(!wide, wide)), brctest.Entry{Name: folderName})
		f.Add([]byte(src))
		f.Add([]byte(brctest.WideEnd(src, wide, 1, "")))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		a, err := Unpack(string(in))
		if err != nil {
			return
		}
		size := 0
		for _, r := range a.Recordings {
			size += len(r.Data)
			if r.Err == nil && !isBRC(r.Data) && !isExport(r.Data) || r.Place < 1 || r.Place > a.Total {
				t.Fatal("not a recording", r.Place)
			}
		}
		if size > maxUnpacked || len(a.Recordings) == 0 || len(a.Recordings)+a.Repeats != a.Total {
			t.Fatal(size, a.Total, a.Extras)
		}
	})
}
