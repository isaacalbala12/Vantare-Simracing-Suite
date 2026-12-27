// Package corpustest recorre el corpus de mensajes de hub-web/src/contract
// desde las pruebas de cada módulo del puente.
package corpustest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/jsonx"
)

// Message es un mensaje del corpus ya separado.
type Message struct {
	// Where es "request", "response", "event" o "failure".
	Where string
	// Name es el método, el tema o la clase de error.
	Name string
	// Body es el contenido sin method, topic ni kind.
	Body []byte
}

// Messages lee el corpus de un módulo.
func Messages(t testing.TB, module string) []Message {
	t.Helper()
	_, here, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(here), "../../../../hub-web/src/contract/generated/corpus", module+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Host, UI []map[string]json.RawMessage }
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	var out []Message
	for _, m := range append(file.Host, file.UI...) {
		where, tag, field := text(t, m["kind"]), "", ""
		switch where {
		case "request":
			tag, field = "method", "request"
		case "response":
			tag, field = "method", "result"
		case "event":
			tag, field = "topic", "event"
		case "failure":
			tag, field = "kind", "error"
		default:
			continue
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(m[field], &body); err != nil {
			t.Fatal(err)
		}
		name := text(t, body[tag])
		delete(body, tag)
		rest, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, Message{where, name, rest})
	}
	return out
}

func text(t testing.TB, raw json.RawMessage) (s string) {
	t.Helper()
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// Roundtrip lee body en v con las reglas de Rust, lo vuelve a escribir y exige
// el mismo JSON.
func Roundtrip(t testing.TB, label string, body []byte, v any) {
	t.Helper()
	if err := strict.Unmarshal(body, v); err != nil {
		t.Errorf("%s: %v\n%s", label, err, body)
		return
	}
	again, err := jsonx.Marshal(v)
	if err != nil {
		t.Errorf("%s: %v", label, err)
		return
	}
	Equal(t, label, body, again)
}

// Equal compara dos JSON sin mirar el orden de las claves; los números, por su texto.
func Equal(t testing.TB, label string, want, got []byte) {
	t.Helper()
	if a, b := decode(t, want), decode(t, got); !reflect.DeepEqual(a, b) {
		t.Errorf("%s: JSON distinto\nquiero %s\ntengo  %s", label, want, got)
	}
}

func decode(t testing.TB, data []byte) (v any) {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
