package hubhost

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"
)

type chunks []struct {
	data []byte
	err  error
}

func (c *chunks) Read(out []byte) (int, error) {
	part := (*c)[0]
	*c = (*c)[1:]
	return copy(out, part.data), part.err
}

func TestPartialFramesSurviveTimeouts(t *testing.T) {
	var framed bytes.Buffer
	if err := WriteFrame(&framed, []byte(`"hello"`)); err != nil {
		t.Fatal(err)
	}
	b := framed.Bytes()
	input := &chunks{{b[:2], nil}, {nil, os.ErrDeadlineExceeded}, {b[2:], nil}}
	var reader Reader
	for i := range 3 {
		message, err := reader.Next(input)
		if err != nil || (i < 2) != (message == nil) || i == 2 && string(message) != `"hello"` {
			t.Fatalf("%d: %q %v", i, message, err)
		}
	}
	if _, err := reader.Next(&chunks{{nil, io.EOF}}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestRejectsOversizedAndEmptyFrames(t *testing.T) {
	for _, length := range []uint32{0, Limit + 1, 1<<32 - 1} {
		var reader Reader
		if _, err := reader.Next(bytes.NewReader(binary.LittleEndian.AppendUint32(nil, length))); err == nil {
			t.Error(length)
		}
	}
	if WriteFrame(io.Discard, make([]byte, Limit+1)) == nil || WriteFrame(io.Discard, nil) == nil {
		t.Error("write limit")
	}
}
