package brctest

import (
	"archive/zip"
	"bytes"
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
