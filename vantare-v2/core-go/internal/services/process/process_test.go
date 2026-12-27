package process

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"testing"

	"vantare/core/internal/ipc"
)

type wire struct {
	in   io.Reader
	sent bytes.Buffer
}

func (w *wire) Read(p []byte) (int, error)  { return w.in.Read(p) }
func (w *wire) Write(p []byte) (int, error) { return w.sent.Write(p) }

type broken struct{ err error }

func (b broken) Read([]byte) (int, error) { return 0, b.err }

func frame(body string) io.Reader {
	out := binary.LittleEndian.AppendUint32(nil, uint32(len(body)))
	return bytes.NewReader(append(out, body...))
}

// reply es la respuesta que escribiría el proceso.
func reply(sequence uint64) io.Reader {
	var out bytes.Buffer
	_ = ipc.ServicesWrite(&out, ipc.ServicesResponse{Version: ipc.ServicesVersion, Sequence: sequence,
		Reply: ipc.ServicesReply{Result: ipc.ServicesReplyClosed}})
	return &out
}

// Cada fallo de la respuesta es cerrado y con su etiqueta de registro.
func TestExchangeClassifiesTheReply(t *testing.T) {
	for name, c := range map[string]struct {
		in   io.Reader
		want string
	}{
		"buena":          {reply(3), ""},
		"otra secuencia": {reply(2), "services-sequence-invalid"},
		"otra versión":   {frame(`{"version":999,"sequence":3,"reply":{"result":"closed"}}`), "services-version-incompatible"},
		"basura":         {frame(`{`), "services-protocol-invalid"},
		"vacía":          {frame(``), "services-protocol-invalid"},
		"cortada":        {bytes.NewReader([]byte{9, 0}), "services-disconnected"},
		"plazo":          {broken{os.ErrDeadlineExceeded}, "services-transport-timeout"},
	} {
		w := &wire{in: c.in}
		answer, err := exchange(w, "nonce", 3, ipc.ServicesCommand{Command: ipc.ServicesCommandStatus})
		got := ""
		if failure, ok := err.(ConnectionError); ok {
			got = failure.Diagnostic()
		}
		if got != c.want || c.want == "" && (err != nil || answer.Result != ipc.ServicesReplyClosed) {
			t.Error(name, got, err)
		}
		if !bytes.Contains(w.sent.Bytes(), []byte(`"nonce":"nonce"`)) || !bytes.Contains(w.sent.Bytes(), []byte(`"sequence":3`)) {
			t.Error(name, w.sent.String())
		}
	}
}

func TestStartRefusesABadCoreLinkOrMissingBinary(t *testing.T) {
	if _, err := Start("x", "", &ipc.CoreLink{Pipe: "sin-sufijo"}); err == nil || err.Error() != "IPC inválido" {
		t.Error(err)
	}
	if _, err := Start(t.TempDir()+"/no-existe.exe", "", nil); err == nil || err.Error() != "proceso de servicios no instalado" {
		t.Error(err)
	}
}
