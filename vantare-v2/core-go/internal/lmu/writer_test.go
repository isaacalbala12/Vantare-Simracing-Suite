package lmu

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"vantare/core/internal/jsonx"
)

type Writer struct {
	gzip     *gzip.Writer
	previous map[string][]byte
}

func NewWriter(output io.Writer) *Writer {
	gzipWriter, _ := gzip.NewWriterLevel(output, gzip.BestSpeed)
	return &Writer{gzipWriter, make(map[string][]byte)}
}

func (w *Writer) Record(record Record) error {
	if len(record.Body) > maxBody {
		return errors.New("cuerpo supera 16 MiB")
	}
	record.SHA256 = bodyHash(record.Body)
	meta, err := jsonx.Marshal(record)
	if err != nil {
		return err
	}
	if len(meta) > maxMeta {
		return errors.New("metadatos demasiado grandes")
	}
	old, exists := w.previous[record.Key]
	if !exists && len(w.previous) >= maxKeys {
		return errors.New("demasiadas fuentes")
	}
	var lengths [8]byte
	binary.LittleEndian.PutUint32(lengths[:4], uint32(len(meta)))
	binary.LittleEndian.PutUint32(lengths[4:], uint32(len(record.Body)))
	delta := bytes.Clone(record.Body)
	xorBody(delta, old)
	for _, part := range [][]byte{lengths[:], meta, delta} {
		if _, err := w.gzip.Write(part); err != nil {
			return err
		}
	}
	w.previous[record.Key] = bytes.Clone(record.Body)
	return nil
}

func (w *Writer) Flush() error { return w.gzip.Flush() }

func (w *Writer) Finish() error { return w.gzip.Close() }
