package tiled

import (
	"errors"
	"os"

	"github.com/icefed/tiled/pkg/bitset"
)

type stateWriter struct {
	piecesize int64
	size      int64
	state     *bitset.BitSet
	file      *os.File

	// offset in bytes, used by Write method
	offset int64
}

func (w *stateWriter) Write(p []byte) (n int, err error) {
	n, err = w.file.Write(p)
	off := w.offset
	w.offset += int64(n)

	setStart := off / w.piecesize
	setEnd := w.offset / w.piecesize
	for i := setStart; i < setEnd; i++ {
		w.state.Set(i)
	}
	if w.size > 0 && w.offset >= w.size {
		w.state.Set(w.size / w.piecesize)
	}
	return
}

// WriteAt implements io.WriterAt, data must be a multiple of piecesize
func (w *stateWriter) WriteAt(data []byte, off int64) (n int, err error) {
	if off%w.piecesize != 0 {
		return 0, errors.New("data must be a multiple of piecesize")
	}
	n, err = w.file.WriteAt(data, off)

	setStart := off / w.piecesize
	setEnd := (off + int64(n)) / w.piecesize
	for i := setStart; i < setEnd; i++ {
		w.state.Set(i)
	}
	if w.size > 0 && off+int64(n) >= w.size {
		w.state.Set(w.size / w.piecesize)
		return
	}
	n = int((setEnd - setStart) * w.piecesize)
	return
}
