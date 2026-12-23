package lmu

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"vantare/core/internal/jsonx"
)

const (
	Schema           = "vantare.lmu-full.v1"
	maxBody          = 16 << 20
	maxMeta          = 256 << 10
	maxKeys          = 512
	maxPreviousBytes = 64 << 20
)

type Record struct {
	Kind      string          `json:"kind"`
	Key       string          `json:"key"`
	AtNS      uint64          `json:"at_ns"`
	StartedNS uint64          `json:"started_ns"`
	Status    *uint16         `json:"status"`
	Error     *string         `json:"error"`
	SHA256    string          `json:"sha256"`
	Details   json.RawMessage `json:"details"`
	Body      []byte          `json:"-"`
}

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

func (w *Writer) Flush() error  { return w.gzip.Flush() }
func (w *Writer) Finish() error { return w.gzip.Close() }

type Reader struct {
	gzip          *gzip.Reader
	previous      map[string][]byte
	previousBytes int
	ended, failed bool
}

func NewReader(input io.Reader) (*Reader, error) {
	gzipReader, err := gzip.NewReader(bufio.NewReader(input))
	if err != nil {
		return nil, err
	}
	gzipReader.Multistream(false)
	return &Reader{gzip: gzipReader, previous: make(map[string][]byte)}, nil
}

func (r *Reader) Close() error { return r.gzip.Close() }

func (r *Reader) Next() (Record, error) {
	if r.failed {
		return Record{}, io.EOF
	}
	record, err := r.readRecord()
	r.failed = err != nil
	return record, err
}

func (r *Reader) readRecord() (Record, error) {
	var lengths [8]byte
	_, err := io.ReadFull(r.gzip, lengths[:1])
	switch {
	case err == io.EOF && !r.ended:
		return Record{}, errors.New("grabación incompleta: falta footer")
	case err != nil:
		return Record{}, err
	case r.ended:
		return Record{}, errors.New("datos después del footer")
	}
	if err := r.fill(lengths[1:]); err != nil {
		return Record{}, err
	}
	metaLen, bodyLen := binary.LittleEndian.Uint32(lengths[:4]), binary.LittleEndian.Uint32(lengths[4:])
	if metaLen > maxMeta || bodyLen > maxBody {
		return Record{}, errors.New("registro supera límites")
	}
	meta := make([]byte, metaLen)
	if err := r.fill(meta); err != nil {
		return Record{}, err
	}
	var record Record
	var required struct {
		Kind *string `json:"kind"`
	}
	if err := json.Unmarshal(meta, &required); err != nil {
		return Record{}, err
	}
	if required.Kind == nil {
		return Record{}, errors.New("falta kind")
	}
	if err := json.Unmarshal(meta, &record); err != nil {
		return Record{}, err
	}
	old, exists := r.previous[record.Key]
	total := r.previousBytes - len(old) + int(bodyLen)
	if !exists {
		if len(r.previous) >= maxKeys {
			return Record{}, errors.New("demasiadas fuentes")
		}
		total += len(record.Key)
	}
	if total > maxPreviousBytes {
		return Record{}, errors.New("historial XOR supera el límite agregado de memoria")
	}
	record.Body = make([]byte, bodyLen)
	if err := r.fill(record.Body); err != nil {
		return Record{}, err
	}
	xorBody(record.Body, old)
	if bodyHash(record.Body) != record.SHA256 {
		return Record{}, errors.New("hash de cuerpo incorrecto")
	}
	if len(old) != len(record.Body) {
		old = make([]byte, len(record.Body))
	}
	copy(old, record.Body)
	r.previous[record.Key] = old
	r.previousBytes, r.ended = total, record.Kind == "footer"
	return record, nil
}

// fill lee dentro de un registro ya empezado: quedarse sin datos ahí nunca es
// el final limpio del archivo.
func (r *Reader) fill(dst []byte) error {
	_, err := io.ReadFull(r.gzip, dst)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func xorBody(body, old []byte) {
	for i := range body[:min(len(body), len(old))] {
		body[i] ^= old[i]
	}
}

func bodyHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
