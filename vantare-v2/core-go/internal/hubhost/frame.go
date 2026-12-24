package hubhost

import (
	"encoding/binary"
	"errors"
	"io"
)

// Limit es el mayor mensaje de la tubería del Hub.
const Limit = 1 << 20

var errFrame = errors.New("hub: invalid frame")

// Reader trocea la tubería en mensajes: longitud u32 LE y JSON. Lo leído a
// medias sobrevive a los plazos vencidos.
type Reader struct {
	pending []byte
	chunk   [16 * 1024]byte
}

// Next devuelve un mensaje, o nil si aún no ha llegado entero. El trozo solo
// vale hasta la siguiente llamada.
func (r *Reader) Next(input io.Reader) ([]byte, error) {
	if message, err := r.take(); message != nil || err != nil {
		return message, err
	}
	n, err := input.Read(r.chunk[:])
	r.pending = append(r.pending, r.chunk[:n]...)
	if err != nil {
		var timeout interface{ Timeout() bool }
		if n == 0 && errors.As(err, &timeout) && timeout.Timeout() {
			return nil, nil
		}
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	if n == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return r.take()
}

func (r *Reader) take() ([]byte, error) {
	if len(r.pending) < 4 {
		return nil, nil
	}
	length := int(binary.LittleEndian.Uint32(r.pending))
	if length <= 0 || length > Limit {
		return nil, errFrame
	}
	if len(r.pending) < length+4 {
		return nil, nil
	}
	message := r.pending[4 : length+4]
	r.pending = r.pending[length+4:]
	return message, nil
}

// WriteFrame manda un mensaje en una sola escritura.
func WriteFrame(output io.Writer, message []byte) error {
	if len(message) == 0 || len(message) > Limit {
		return errFrame
	}
	framed := make([]byte, 4+len(message))
	binary.LittleEndian.PutUint32(framed, uint32(len(message)))
	copy(framed[4:], message)
	_, err := output.Write(framed)
	return err
}
