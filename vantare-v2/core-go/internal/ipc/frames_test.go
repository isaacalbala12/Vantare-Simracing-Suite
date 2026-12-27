package ipc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func framed(body string) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(body))), body...)
}

func announced(size uint32) []byte { return binary.LittleEndian.AppendUint32(nil, size) }

// Tramas cortadas, largas, de otra versión o con basura en los cuatro lectores.
func TestBadFrames(t *testing.T) {
	readers := map[string]func([]byte) error{
		"foto":   func(b []byte) error { _, err := ReadMessage(bytes.NewReader(b)); return err },
		"orden":  func(b []byte) error { _, err := ReadRequest(bytes.NewReader(b)); return err },
		"mando":  func(b []byte) error { _, err := ControlRead[ControlResponse](bytes.NewReader(b)); return err },
		"server": func(b []byte) error { _, err := ServicesRead[ServicesResponse](bytes.NewReader(b)); return err },
	}
	limits := map[string]uint32{"foto": MaxMessage, "orden": 64 << 10, "mando": 64 << 10, "server": MaxTriageFrame}
	for name, read := range readers {
		for label, data := range map[string][]byte{
			"cabecera cortada": {1, 0},
			"cuerpo cortado":   framed(`{"version":7}`)[:8],
			"vacía":            announced(0),
			"basura":           framed("hola"),
			"objeto ajeno":     framed(`{"x":1}`),
			"utf-8 roto":       framed("\"\xff\""),
			"cola":             framed(`{}{}`),
			"demasiado larga":  announced(limits[name] + 1),
			"enorme":           announced(^uint32(0)),
		} {
			if err := read(data); err == nil {
				t.Errorf("%s, %s: aceptada", name, label)
			}
		}
		if err := read(nil); !errors.Is(err, io.EOF) {
			t.Errorf("%s, cerrada: %v", name, err)
		}
	}
	var large TooLargeError
	if err := readers["foto"](announced(MaxMessage + 1)); !errors.As(err, &large) || large.Len != MaxMessage+1 {
		t.Errorf("foto larga: %v", err)
	}
	foreign := framed(`{"version":6,"sequence":1,"nonce":"","command":{"command":"Read"}}`)
	if err := readers["orden"](foreign); !errors.As(err, new(VersionMismatch)) {
		t.Errorf("versión ajena: %v", err)
	}
	var huge bytes.Buffer
	if err := WriteMessage(&huge, Message{Reject: &RejectMessage{string(make([]byte, MaxMessage))}}); !errors.As(err, &large) || huge.Len() != 0 {
		t.Errorf("escritura larga: %v", err)
	}
	if err := ControlWrite(&huge, ControlRequest{Version: ControlVersion, Nonce: string(make([]byte, 64<<10)), Command: ControlCommand{Command: ControlCommandRead}}); err == nil || huge.Len() != 0 {
		t.Errorf("mando largo: %v", err)
	}
}
