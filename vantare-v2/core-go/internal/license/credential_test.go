package license

import "testing"

// El texto que encoding/json cambiaría por U+FFFD se rechaza, como en serde.
func TestDecodeStrictRejectsBrokenUnicode(t *testing.T) {
	var value string
	if err := DecodeStrict([]byte(`"\ud83c\udfc1"`), &value); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"alta suelta":    `"\ud83c"`,
		"alta sin baja":  `"\ud83c\u0041"`,
		"baja suelta":    `"\udfc1"`,
		"escape cortado": `"\ud8"`,
		"UTF-8 roto":     "\"\xff\"",
	} {
		if DecodeStrict([]byte(text), &value) == nil {
			t.Error(name)
		}
	}
}
