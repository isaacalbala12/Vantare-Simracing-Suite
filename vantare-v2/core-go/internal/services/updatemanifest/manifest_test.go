package updatemanifest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

var seed = bytes.Repeat([]byte{42}, 32)

func keys() (ed25519.PrivateKey, ed25519.PublicKey) {
	key := ed25519.NewKeyFromSeed(seed)
	return key, key.Public().(ed25519.PublicKey)
}

func TestSignatureRejectsEverythingElse(t *testing.T) {
	key, public := keys()
	payload := []byte(`{"version":"0.1.1","sha256":"test"}`)
	out, err := sign(payload, key)
	if err != nil {
		t.Fatal(err)
	}
	bom := append([]byte("\xEF\xBB\xBF"), out...)
	if got, err := verifyWith(WithoutInitialBOM(bom), public); err != nil || !bytes.Equal(got, payload) {
		t.Fatal(err)
	}
	if got := WithoutInitialBOM([]byte("\xEF\xBB\xBF\xEF\xBB\xBF{}")); string(got) != "\xEF\xBB\xBF{}" {
		t.Fatal("solo un BOM")
	}
	edit := func(field, value string) []byte {
		var m map[string]string
		json.Unmarshal(out, &m)
		m[field] = value
		data, _ := json.Marshal(m)
		return data
	}
	var envelope signed
	json.Unmarshal(out, &envelope)
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)).Public().(ed25519.PublicKey)
	for name, bad := range map[string][]byte{
		"sin firma":       payload,
		"modificado":      edit("payload", base64.StdEncoding.EncodeToString([]byte(`{"version":"0.1.2"}`))),
		"campo de más":    edit("public_key", "x"),
		"firma truncada":  edit("signature", envelope.Signature[:84]),
		"demasiado largo": bytes.Repeat([]byte(" "), limit+1),
	} {
		if _, err := verifyWith(bad, public); err == nil {
			t.Error(name)
		}
	}
	if _, err := verifyWith(out, other); err == nil {
		t.Error("otra clave")
	}
	if _, err := Verify(out); err == nil {
		t.Error("la autoridad compilada no es la de prueba")
	}
}

func TestSigningReadsOnlyAWholeSeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seed")
	_, public := keys()
	os.WriteFile(path, seed, 0600)
	out, err := SignFile([]byte(`{}`), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyWith(out, public); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{[]byte("corta"), append(seed, 0), nil} {
		os.WriteFile(path, bad, 0600)
		if _, err := SignFile([]byte(`{}`), path); err == nil {
			t.Error(len(bad))
		}
	}
}
