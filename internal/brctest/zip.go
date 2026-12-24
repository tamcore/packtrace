package brctest

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"hash/crc32"
	"io"
)

// File is one entry of a synthetic archive.
type File struct {
	zip.FileHeader
	Data string
}

// Named returns a compressed file.
func Named(name, data string) File {
	return File{zip.FileHeader{Name: name, Method: zip.Deflate}, data}
}

// ZIP writes the files in their order.
func ZIP(files ...File) string {
	return pack(func(w *zip.Writer) error {
		for _, f := range files {
			p, err := w.CreateHeader(&f.FileHeader)
			if err == nil {
				_, err = io.WriteString(p, f.Data)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// Raw writes an archive with one entry. Its header says exactly what f says, also when the data does not fit it.
func (f File) Raw() string {
	return pack(func(w *zip.Writer) error {
		p, err := w.CreateRaw(&f.FileHeader)
		if err == nil {
			_, err = io.WriteString(p, f.Data)
		}
		return err
	})
}

func pack(fill func(*zip.Writer) error) string {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	if err := fill(w); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.String()
}

// Fields holds the fields that an entry states twice, before its data and in the directory.
type Fields struct {
	Version, Flags, Method uint16
	Sum, Packed, Size      uint32
	Name, Extra            string
}

// Entry is written field by field, so that a test can contradict the directory. The zero options give a plain entry.
type Entry struct {
	File
	// Junk follows the compressed data and counts as its part. Gap follows the entry.
	Junk, Gap string
	// Tail replaces the fields after streamed data. Without a stream it is not written.
	Streamed      bool
	Tail          func(sum uint32, packed, size uint64) string
	Local, Listed func(*Fields)
	// Hidden leaves the entry out of the directory.
	Hidden bool
	Disk   uint16 // where the entry starts
}

// Tail returns the fields after streamed data in one of the four usual forms.
func Tail(signed, wide bool) func(sum uint32, packed, size uint64) string {
	return func(sum uint32, packed, size uint64) string {
		var w Raw
		if signed {
			w = w.U32(0x08074b50)
		}
		if w = w.U32(sum); wide {
			return string(w.U64(packed).U64(size))
		}
		return string(w.U32(uint32(packed)).U32(uint32(size)))
	}
}

func (w Raw) u16(values ...uint16) Raw {
	for _, v := range values {
		w = binary.LittleEndian.AppendUint16(w, v)
	}
	return w
}

func (h Fields) bytes() Raw {
	return Raw(nil).u16(h.Version, h.Flags, h.Method, 0, 0).U32(h.Sum).U32(h.Packed).U32(h.Size).
		u16(uint16(len(h.Name)), uint16(len(h.Extra)))
}

func adjusted(h Fields, change func(*Fields)) Fields {
	if change != nil {
		change(&h)
	}
	return h
}

// Entries writes an archive with exactly these fields and a matching end record.
func Entries(entries ...Entry) string {
	var out, list Raw
	n := uint16(0)
	for _, e := range entries {
		data := deflated(e.File) + e.Junk
		h := Fields{Version: 20, Method: e.Method, Sum: crc32.ChecksumIEEE([]byte(e.Data)), Packed: uint32(len(data)),
			Size: uint32(len(e.Data)), Name: e.Name}
		first := h
		tail := ""
		if e.Streamed {
			h.Flags |= 8
			first.Flags, first.Sum, first.Packed, first.Size = h.Flags, 0, 0, 0
			if tail = Tail(true, false)(h.Sum, uint64(h.Packed), uint64(h.Size)); e.Tail != nil {
				tail = e.Tail(h.Sum, uint64(h.Packed), uint64(h.Size))
			}
		}
		at := uint32(len(out))
		local := adjusted(first, e.Local)
		out = append(append(out.U32(0x04034b50), local.bytes()...), local.Name+local.Extra+data+tail+e.Gap...)
		if e.Hidden {
			continue
		}
		listed := adjusted(h, e.Listed)
		list = append(list.U32(0x02014b50).u16(20), listed.bytes()...).u16(0, e.Disk, 0).U32(0).U32(at)
		list = append(list, listed.Name+listed.Extra...)
		n++
	}
	start := uint32(len(out))
	return string(append(out, list...).U32(0x06054b50).u16(0, 0, n, n).U32(uint32(len(list))).U32(start).u16(0))
}

// WideEnd adds the 64-bit end records with a disk count and more data in the first one. If refer is set, the ordinary
// end record states no own numbers.
func WideEnd(src string, refer bool, disks uint32, more string) string {
	at := bytes.LastIndex([]byte(src), []byte("PK\x05\x06"))
	le, old := binary.LittleEndian, []byte(src[at:])
	count := uint64(le.Uint16(old[8:]))
	w := Raw(src[:at]).U32(0x06064b50).U64(uint64(44+len(more))).u16(45, 45).U64(0).U64(count).U64(count)
	w = w.U64(uint64(le.Uint32(old[12:]))).U64(uint64(le.Uint32(old[16:])))
	w = append(w, more...).U32(0x07064b50).U32(0).U64(uint64(at)).U32(disks)
	if refer {
		copy(old[8:], bytes.Repeat([]byte{0xff}, 12))
	}
	return string(append(w, old...))
}

func deflated(f File) string {
	if f.Method != zip.Deflate {
		return f.Data
	}
	var b bytes.Buffer
	w, err := flate.NewWriter(&b, flate.DefaultCompression)
	if err == nil {
		_, err = io.WriteString(w, f.Data)
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		panic(err)
	}
	return b.String()
}
