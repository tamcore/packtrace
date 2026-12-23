package battery

import (
	"archive/zip"
	"encoding/binary"
	"math"
	"strings"
)

// The records of a ZIP archive as in the APPNOTE of PKWARE.
const (
	localHeader     = "PK\x03\x04"
	directoryHeader = "PK\x01\x02"
	directoryEnd    = "PK\x05\x06"
	wideEnd         = "PK\x06\x06"
	wideLocator     = "PK\x06\x07"
	tailMark        = "PK\x07\x08"

	wideField   = 1              // extra field with 64-bit sizes
	elsewhere   = math.MaxUint32 // marks a number that is in a 64-bit field
	wideEndSize = 44             // bytes of the 64-bit end record after its size

	flagEncrypted = 1 << 0
	flagLevel     = 3 << 1 // compression level, only informative
	flagStreamed  = 1 << 3 // checksum and sizes follow the data
	flagUTF8      = 1 << 11
)

// payloads walks over the archive from the first to the last byte and returns the packed bytes of every entry. Each
// record must follow the one before and agree with the directory, so that nothing is hidden and all programs see the
// same entries. It reports false for a gap, unlisted data or a contradiction.
func payloads(src string, z *zip.Reader) (map[*zip.File]string, bool) {
	listed := make(map[int]*zip.File, len(z.File))
	for _, f := range z.File {
		at, err := f.DataOffset()
		if err != nil {
			return nil, false
		}
		listed[int(at)] = f
	}
	out := make(map[*zip.File]string, len(z.File))
	c := &cursor{src: src}
	for range z.File {
		f, packed := c.entry(listed)
		if f == nil {
			return nil, false
		}
		out[f] = packed
	}
	return out, c.directory(z)
}

// entry reads one entry with its data. It returns no file if the entry is not in the directory with the same fields.
func (c *cursor) entry(listed map[int]*zip.File) (*zip.File, string) {
	mark := c.take(len(localHeader))
	c.take(2) // version
	flags, method := c.u16(), c.u16()
	c.take(4) // time
	sum, packed, size := c.u32(), uint64(c.u32()), uint64(c.u32())
	names, extras := int(c.u16()), int(c.u16())
	name, extra := c.take(names), c.take(extras)
	f := listed[c.pos]
	if c.err != nil || mark != localHeader || f == nil || name != f.Name || method != f.Method ||
		(flags^f.Flags)&^informative(name) != 0 {
		return nil, ""
	}
	size, packed = widened(extra, size, packed)
	streamed := flags&flagStreamed != 0
	if !agrees(f, streamed, sum, packed, size) || f.CompressedSize64 > uint64(len(c.src)-c.pos) {
		return nil, ""
	}
	data := c.take(int(f.CompressedSize64))
	if streamed && !c.tail(f) {
		return nil, ""
	}
	return f, data
}

// agrees compares the checksum and sizes before the data with the directory. Before streamed data they can be missing.
func agrees(f *zip.File, streamed bool, sum uint32, packed, size uint64) bool {
	same := func(stated, listed uint64) bool {
		return stated == listed || streamed && (stated == 0 || stated == elsewhere)
	}
	return same(uint64(sum), uint64(f.CRC32)) && same(size, f.UncompressedSize64) && same(packed, f.CompressedSize64)
}

// informative returns the flags that can differ without a change of the meaning.
func informative(name string) uint16 {
	if strings.ContainsFunc(name, func(r rune) bool { return r > 127 }) {
		return flagLevel
	}
	return flagLevel | flagUTF8
}

// widened replaces the sizes that are in the 64-bit extra field.
func widened(extra string, size, packed uint64) (uint64, uint64) {
	c := cursor{src: extra}
	for c.err == nil && c.pos < len(extra) {
		id, length := c.u16(), int(c.u16())
		field := cursor{src: c.take(length)}
		if id != wideField {
			continue
		}
		for _, n := range []*uint64{&size, &packed} {
			if *n != elsewhere {
				continue
			}
			if v := field.u64(); field.err == nil {
				*n = v
			}
		}
	}
	return size, packed
}

// tail reads the checksum and sizes behind streamed data. Programs write them with or without a mark and with 32 or
// 64 bits, so the values and the next record decide.
func (c *cursor) tail(f *zip.File) bool {
	le := binary.LittleEndian
	sum := string(le.AppendUint32(nil, f.CRC32))
	narrow := le.AppendUint32(le.AppendUint32(nil, uint32(f.CompressedSize64)), uint32(f.UncompressedSize64))
	wide := le.AppendUint64(le.AppendUint64(nil, f.CompressedSize64), f.UncompressedSize64)
	for _, mark := range []string{tailMark, ""} {
		for _, sizes := range []string{string(narrow), string(wide)} {
			rest, ok := strings.CutPrefix(c.src[c.pos:], mark+sum+sizes)
			if ok && (strings.HasPrefix(rest, localHeader) || strings.HasPrefix(rest, directoryHeader)) {
				c.pos = len(c.src) - len(rest)
				return true
			}
		}
	}
	return false
}

// directory reads the directory, which starts at the cursor, and the end of the archive.
func (c *cursor) directory(z *zip.Reader) bool {
	start := uint64(c.pos)
	for _, f := range z.File {
		mark := c.take(len(directoryHeader))
		c.take(24) // compared with every entry
		names, extras, comments := int(c.u16()), int(c.u16()), int(c.u16())
		c.take(12)
		name := c.take(names)
		c.take(extras + comments)
		if c.err != nil || mark != directoryHeader || name != f.Name {
			return false
		}
	}
	size, count := uint64(c.pos)-start, uint64(len(z.File))
	wide := strings.HasPrefix(c.src[c.pos:], wideEnd)
	if wide && !c.wideEnd(start, size, count) {
		return false
	}
	return c.end(start, size, count, wide)
}

func (c *cursor) wideEnd(start, size, count uint64) bool {
	at := uint64(c.pos)
	c.take(len(wideEnd))
	length := c.u64()
	if length < wideEndSize || length > uint64(len(c.src)-c.pos) {
		return false
	}
	record := cursor{src: c.take(int(length))}
	record.take(4) // versions
	disks := record.u64()
	here, all, bytes, offset := record.u64(), record.u64(), record.u64(), record.u64()
	mark := c.take(len(wideLocator))
	disk, end := c.u32(), c.u64()
	c.take(4) // number of disks, which some programs write as 0
	return c.err == nil && mark == wideLocator && disk == 0 && end == at && disks == 0 && here == count &&
		all == count && bytes == size && offset == start
}

func (c *cursor) end(start, size, count uint64, wide bool) bool {
	at := c.pos
	mark := c.take(len(directoryEnd))
	disks := c.u32()
	here, all := c.u16(), c.u16()
	bytes, offset, comment := c.u32(), c.u32(), int(c.u16())
	short := func(n uint16) bool { return uint64(n) == count || wide && n == math.MaxUint16 }
	long := func(n uint32, want uint64) bool { return uint64(n) == want || wide && n == elsewhere }
	return c.err == nil && mark == directoryEnd && disks == 0 && short(here) && short(all) && long(bytes, size) &&
		long(offset, start) && c.pos+comment == len(c.src) && strings.LastIndex(c.src, directoryEnd) == at
}
