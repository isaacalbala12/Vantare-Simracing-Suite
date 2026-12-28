package acc

// broadcasting.json y mensajes salientes; la contraseña nunca se imprime.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// maxConfigBytes: la configuración de ACC es diminuta.
const maxConfigBytes = 1 << 20

type config struct {
	port     uint16
	password string
}

// readConfig lee como mucho maxConfigBytes.
func readConfig(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxConfigBytes+1))
	if err == nil && len(b) > maxConfigBytes {
		err = invalid("configuración de ACC demasiado grande")
	}
	return b, err
}

// decodeText admite UTF-16 LE, como lo escribe ACC, con o sin marca, y UTF-8.
func decodeText(b []byte) ([]byte, error) {
	if !bytes.HasPrefix(b, []byte{0xff, 0xfe}) && !(len(b) > 1 && b[1] == 0) {
		if !utf8.Valid(b) {
			return nil, invalid("configuración UTF-8 inválida")
		}
		return b, nil
	}
	if len(b)%2 != 0 {
		return nil, invalid("configuración UTF-16 truncada")
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	var out []byte
	for i := 0; i < len(units); i++ {
		r := rune(units[i])
		if utf16.IsSurrogate(r) {
			if i+1 == len(units) {
				return nil, invalid("configuración UTF-16 inválida")
			}
			if r = utf16.DecodeRune(r, rune(units[i+1])); r == utf8.RuneError {
				return nil, invalid("configuración UTF-16 inválida")
			}
			i++
		}
		out = utf8.AppendRune(out, r)
	}
	return out, nil
}

func parseConfig(b []byte) (config, error) {
	text, err := decodeText(b)
	if err != nil {
		return config{}, err
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimLeft(text, "\ufeff"), &values) != nil {
		return config{}, invalid("broadcasting.json inválido")
	}
	var c config
	// ACC escribe «updListenerPort», con la errata.
	for _, key := range []string{"udpListenerPort", "updListenerPort"} {
		if port, err := strconv.ParseUint(string(values[key]), 10, 64); err == nil {
			if port > 0 && port <= 65535 {
				c.port = uint16(port)
			}
			break
		}
	}
	if c.port == 0 {
		return config{}, invalid("puerto broadcasting ausente")
	}
	_ = json.Unmarshal(values["connectionPassword"], &c.password) // otro tipo: sin contraseña
	return c, nil
}

func registrationMessage(c config) ([]byte, error) {
	out := []byte{1, 4}
	for _, text := range []string{"vantare-core", c.password} {
		if len(text) > 65535 {
			return nil, invalid("cadena de registro demasiado larga")
		}
		out = binary.LittleEndian.AppendUint16(out, uint16(len(text)))
		out = append(out, text...)
	}
	out = binary.LittleEndian.AppendUint32(out, 100)     // intervalo en ms
	return binary.LittleEndian.AppendUint16(out, 0), nil // sin commandPassword: solo lectura
}

func request(kind byte, id int32) []byte {
	return binary.LittleEndian.AppendUint32([]byte{kind}, uint32(id))
}
