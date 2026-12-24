// Package updatemanifest verifica y firma el contenido exacto del manifiesto de
// actualización. Ninguna clave del feed es autoridad.
package updatemanifest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"os"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

// Clave PÚBLICA Ed25519 del actualizador; la privada la custodia Isaac fuera del repo.
const publicKeyBase64 = "QcYuRiCPzjsM7JrNs1e/6DoGm+aCVmKItd6Y4nVofSs="

const limit = 65536

// WithoutInitialBOM quita el BOM que PowerShell 5.1 antepone en stdin: es
// transporte, no parte del JSON firmado.
func WithoutInitialBOM(input []byte) []byte { return bytes.TrimPrefix(input, []byte("\xEF\xBB\xBF")) }

type signed struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func decode(text string) ([]byte, error) {
	out, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil {
		return nil, services.ErrProtocol
	}
	return out, nil
}

func verifyWith(data []byte, key ed25519.PublicKey) ([]byte, error) {
	if len(data) > limit {
		return nil, services.ErrTooLarge
	}
	var envelope signed
	if strict.Unmarshal(data, &envelope) != nil {
		return nil, services.ErrProtocol
	}
	payload, err1 := decode(envelope.Payload)
	signature, err2 := decode(envelope.Signature)
	if err1 != nil || err2 != nil || !ed25519.Verify(key, payload, signature) {
		return nil, services.ErrProtocol
	}
	return payload, nil
}

// Verify usa solo la clave pública compilada y devuelve el contenido firmado.
func Verify(data []byte) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(publicKeyBase64)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, services.ErrUnconfigured
	}
	return verifyWith(data, key)
}

func sign(payload []byte, key ed25519.PrivateKey) ([]byte, error) {
	// El sobre y su firma deben caber en el límite del arranque.
	if len(payload) > 32768 {
		return nil, services.ErrTooLarge
	}
	out, err := jsonx.Marshal(signed{
		base64.StdEncoding.EncodeToString(payload),
		base64.StdEncoding.EncodeToString(ed25519.Sign(key, payload)),
	})
	if err != nil {
		return nil, services.ErrProtocol
	}
	return out, nil
}

// SignFile firma con una semilla de 32 bytes de un archivo elegido por Isaac.
// Nunca genera ni imprime una clave privada.
func SignFile(payload []byte, path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, services.ErrStorage
	}
	defer file.Close()
	var buffer [33]byte
	defer clear(buffer[:])
	n, err := io.ReadFull(file, buffer[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, services.ErrStorage
	}
	if n != ed25519.SeedSize {
		return nil, services.ErrProtocol
	}
	key := ed25519.NewKeyFromSeed(buffer[:ed25519.SeedSize])
	defer clear(key)
	return sign(payload, key)
}
