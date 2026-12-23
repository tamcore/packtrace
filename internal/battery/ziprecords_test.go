package battery

import (
	"archive/zip"
	"encoding/binary"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/brctest"
)

const (
	foreign    = "canary"
	folderName = foreign + "/"
	big        = math.MaxUint32
	endSize    = 22 // bytes of the end record without a comment
)

func listing(name string, minute int) brctest.Entry {
	return brctest.Entry{Name: name, Method: zip.Deflate, Data: smallBRC(minute)}
}

func streamed(name string, tail func(uint32, uint64, uint64) string) brctest.Entry {
	e := listing(name, 0)
	e.Streamed, e.Tail = true, tail
	return e
}

// changed returns an entry with another field before its data or in the directory.
func changed(e brctest.Entry, local, listed func(*brctest.Fields)) brctest.Entry {
	e.Local, e.Listed = local, listed
	return e
}

func extra(id uint16, values ...uint64) string {
	b := binary.LittleEndian.AppendUint16(nil, id)
	b = binary.LittleEndian.AppendUint16(b, uint16(8*len(values)))
	for _, v := range values {
		b = binary.LittleEndian.AppendUint64(b, v)
	}
	return string(b)
}

// Phone apps write all of these forms.
func TestUnpackAcceptsHarmlessVariants(t *testing.T) {
	times := strings.Repeat("UT\x05\x00\x01\x00\x00\x00\x00", 2)
	next := listing("next.brc", 1)
	both := func(change func(*brctest.Fields)) brctest.Entry { return changed(listing("a.brc", 0), change, change) }
	local := func(change func(*brctest.Fields)) brctest.Entry { return changed(listing("a.brc", 0), change, nil) }
	stream := func(change func(*brctest.Fields)) brctest.Entry {
		return changed(streamed("a.brc", nil), change, nil)
	}
	size := uint64(len(smallBRC(0)))
	for name, e := range map[string]brctest.Entry{
		"plain":                   listing("a.brc", 0),
		"signed descriptor":       streamed("a.brc", brctest.Tail(true, false)),
		"descriptor":              streamed("a.brc", brctest.Tail(false, false)),
		"signed wide descriptor":  streamed("a.brc", brctest.Tail(true, true)),
		"wide descriptor":         streamed("a.brc", brctest.Tail(false, true)),
		"stream with known sizes": stream(func(h *brctest.Fields) { h.Size = uint32(size) }),
		"stream with ZIP64":       stream(func(h *brctest.Fields) { h.Packed, h.Size, h.Extra = big, big, extra(1, 0, 0) }),
		"stream without ZIP64":    stream(func(h *brctest.Fields) { h.Packed, h.Size = big, big }),
		"level":                   local(func(h *brctest.Fields) { h.Flags = 6 }),
		"version":                 local(func(h *brctest.Fields) { h.Version = 45 }),
		"times":                   local(func(h *brctest.Fields) { h.Extra = times }),
		"other extra field":       both(func(h *brctest.Fields) { h.Extra = extra(0x7875, 1) }),
		"padding":                 local(func(h *brctest.Fields) { h.Extra = "\x00\x00\x00" }),
		"UTF-8 with ASCII name":   local(func(h *brctest.Fields) { h.Flags = 0x800 }),
		"ZIP64 sizes": both(func(h *brctest.Fields) {
			h.Packed, h.Size, h.Extra = big, big, extra(1, uint64(h.Size), uint64(h.Packed))
		}),
	} {
		a, err := Unpack(brctest.Entries(e, next))
		if err != nil || a.Total != 2 || a.Recordings[0].Data != smallBRC(0) || a.Recordings[1].Data != smallBRC(1) {
			t.Errorf("%s: %d %v", name, a.Total, err)
		}
		if last, err := Unpack(brctest.Entries(next, e)); err != nil || last.Total != 2 {
			t.Errorf("%s at the end: %d %v", name, last.Total, err)
		}
	}
	for name, folder := range map[string]brctest.Entry{
		"stored":   {Name: "a/"},
		"deflated": {Name: "a/", Method: zip.Deflate},
		"empty":    {Name: "a/", Junk: "", Method: zip.Deflate, Streamed: true},
	} {
		if a, err := Unpack(brctest.Entries(folder, next)); err != nil || a.Total != 1 || a.Extras != (Extras{}) {
			t.Errorf("%s folder: %+v %v", name, a.Extras, err)
		}
	}
}

func TestUnpackRejectsContradictions(t *testing.T) {
	next := listing("next.brc", 1)
	local := func(change func(*brctest.Fields)) brctest.Entry { return changed(listing(foreign, 0), change, nil) }
	listed := func(change func(*brctest.Fields)) brctest.Entry { return changed(listing(foreign, 0), nil, change) }
	umlaut := changed(listing("canary-ä", 0), func(h *brctest.Fields) { h.Flags = 0x800 }, nil)
	tail := func(tail string) brctest.Entry {
		return streamed(foreign, func(uint32, uint64, uint64) string { return tail })
	}
	wrong := func(sum uint32, packed, size uint64) brctest.Entry {
		return streamed(foreign, func(s uint32, p, n uint64) string {
			return brctest.Tail(true, false)(s+sum, p+packed, n+size)
		})
	}
	cases := map[string]brctest.Entry{
		"method":              local(func(h *brctest.Fields) { h.Method = zip.Store }),
		"listed method":       listed(func(h *brctest.Fields) { h.Method = zip.Store }),
		"encryption flag":     local(func(h *brctest.Fields) { h.Flags = 1 }),
		"strong encryption":   local(func(h *brctest.Fields) { h.Flags = 0x40 }),
		"hidden header flag":  listed(func(h *brctest.Fields) { h.Flags = 0x2000 }),
		"stream flag":         local(func(h *brctest.Fields) { h.Flags = 8 }),
		"listed stream flag":  listed(func(h *brctest.Fields) { h.Flags = 8 }),
		"name encoding":       umlaut,
		"name":                local(func(h *brctest.Fields) { h.Name = "Canary" }),
		"checksum":            local(func(h *brctest.Fields) { h.Sum++ }),
		"no checksum":         local(func(h *brctest.Fields) { h.Sum = 0 }),
		"packed size":         local(func(h *brctest.Fields) { h.Packed-- }),
		"size":                local(func(h *brctest.Fields) { h.Size++ }),
		"ZIP64 size":          local(func(h *brctest.Fields) { h.Size, h.Extra = big, extra(1, 5) }),
		"no ZIP64 size":       local(func(h *brctest.Fields) { h.Size = big }),
		"listed packed size":  listed(func(h *brctest.Fields) { h.Packed-- }),
		"no descriptor":       tail(""),
		"cut descriptor":      tail("PK\x07\x08"),
		"foreign descriptor":  tail("PK\x07\x08canarycanary"),
		"descriptor checksum": wrong(1, 0, 0),
		"descriptor packed":   wrong(0, 1, 0),
		"descriptor size":     wrong(0, 0, 1),
	}
	with := func(name string, change func(*brctest.Entry)) {
		for _, e := range []brctest.Entry{listing(foreign, 0), streamed(foreign, nil)} {
			change(&e)
			cases[name+map[bool]string{true: " after a stream"}[e.Streamed]] = e
		}
	}
	with("gap", func(e *brctest.Entry) { e.Gap = "\x00\x00\x00\x00" })
	with("gap like a descriptor", func(e *brctest.Entry) { e.Gap = strings.Repeat("c", 16) })
	with("archive data", func(e *brctest.Entry) { e.Gap = "PK\x06\x08\x00\x00\x00\x00" })
	with("junk", func(e *brctest.Entry) { e.Junk = foreign })
	with("hidden", func(e *brctest.Entry) { e.Hidden = true })
	maps.Copy(cases, map[string]brctest.Entry{
		"stored folder":     {Name: folderName, Junk: foreign},
		"deflated folder":   {Name: folderName, Method: zip.Deflate, Junk: foreign},
		"folder with data":  {Name: folderName, Method: zip.Deflate, Data: foreign},
		"folder checksum":   changed(brctest.Entry{Name: folderName}, sumOne, sumOne),
		"folder size":       changed(brctest.Entry{Name: folderName}, sizeOne, nil),
		"recording as path": {Name: folderName, Method: zip.Deflate, Data: smallBRC(0), Listed: noSize, Local: noSize},
	})
	both := make(map[string]rejection, 2*len(cases))
	for name, e := range cases {
		both[name] = rejection{brctest.Entries(e, next), "ZIP archive cannot be imported"}
		both[name+", last"] = rejection{brctest.Entries(next, e), "ZIP archive cannot be imported"}
	}
	refused(t, both)
}

func sumOne(h *brctest.Fields)  { h.Sum = 1 }
func sizeOne(h *brctest.Fields) { h.Size = 1 }
func noSize(h *brctest.Fields)  { h.Size, h.Sum = 0, 0 }

// Each number in the end record must be true, because other programs can use any of them.
func TestUnpackRejectsWrongEndRecord(t *testing.T) {
	src := brctest.Entries(listing("a.brc", 0), listing("b.brc", 1))
	end := strings.LastIndex(src, directoryEnd)
	for at := 4; at < endSize; at += 2 {
		b := []byte(src)
		b[end+at]++
		if _, err := Unpack(string(b)); err == nil {
			t.Error("accepted a wrong number at", at)
		}
	}
	if _, err := Unpack(src[:end] + foreign + src[end:]); err == nil {
		t.Error("accepted data behind the directory")
	}
	comment := []byte(src + directoryEnd)
	comment[end+endSize-2] = 4
	if _, err := Unpack(string(comment)); err == nil {
		t.Error("accepted a comment with a second end")
	}
}

// wideEnding adds the 64-bit end records. The old record then can refer to them.
func wideEnding(src string, refer bool) string {
	at := strings.LastIndex(src, directoryEnd)
	le, old := binary.LittleEndian, []byte(src[at:])
	count, size, start := uint64(le.Uint16(old[8:])), uint64(le.Uint32(old[12:])), uint64(le.Uint32(old[16:]))
	b := le.AppendUint64([]byte(src[:at]+wideEnd), wideEndSize)
	b = append(b, 45, 0, 45, 0)
	for _, n := range []uint64{0, count, count, size, start} {
		b = le.AppendUint64(b, n)
	}
	b = le.AppendUint64(append(b, wideLocator+"\x00\x00\x00\x00"...), uint64(at))
	b = le.AppendUint32(b, 1)
	if refer {
		copy(old[8:], strings.Repeat("\xff", 12))
	}
	return string(append(b, old...))
}

func TestUnpackReadsWideEnd(t *testing.T) {
	src := brctest.Entries(listing("a.brc", 0), listing("b.brc", 1))
	at := strings.LastIndex(src, directoryEnd)
	for _, refer := range []bool{true, false} {
		wide := wideEnding(src, refer)
		if a, err := Unpack(wide); err != nil || a.Total != 2 {
			t.Fatal(refer, err)
		}
		for i := at + 4; i < strings.LastIndex(wide, directoryEnd)-4; i++ {
			if i >= at+12 && i < at+16 {
				continue // versions
			}
			b := []byte(wide)
			b[i]++
			if _, err := Unpack(string(b)); err == nil {
				t.Error("accepted a wrong byte at", i-at)
			}
		}
	}
}

func TestUnpackKeepsDirectoryOrder(t *testing.T) {
	src := brctest.Entries(listing("a.brc", 0), listing("b.brc", 1))
	begin := strings.Index(src, directoryHeader)
	next := begin + 4 + strings.Index(src[begin+4:], directoryHeader)
	end := strings.LastIndex(src, directoryEnd)
	a, err := Unpack(src[:begin] + src[next:end] + src[begin:next] + src[end:])
	if err != nil || !slices.Equal([]string{a.Recordings[0].Data, a.Recordings[1].Data},
		[]string{smallBRC(1), smallBRC(0)}) {
		t.Fatal(err)
	}
}
