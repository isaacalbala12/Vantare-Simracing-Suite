package planreserve

import (
	"testing"
	"unicode/utf16"
)

// Nada raro llega a ser una reserva.
func TestR14ArchivosRaros(t *testing.T) {
	good := `{"version":1,"plans":[{"track":"Spa","class":"GT3","fuelLaps":2,"energyLaps":0,"acceptedAt":""}]}`
	wide := []byte{0xff, 0xfe}
	for _, c := range utf16.Encode([]rune(good)) {
		wide = append(wide, byte(c), byte(c>>8))
	}
	for name, data := range map[string][]byte{
		"UTF-16": wide, "BOM": []byte("\xef\xbb\xbf" + good), "vacío": nil, "ceros": make([]byte, 100), "a medias": []byte(good[:60]), "dos seguidos": []byte(good + good),
		"negativa": []byte(`{"version":1,"plans":[{"fuelLaps":-1}]}`), "NaN": []byte(`{"version":1,"plans":[{"fuelLaps":NaN}]}`),
		"infinita": []byte(`{"version":1,"plans":[{"fuelLaps":1e999}]}`), "energía 1001": []byte(`{"version":1,"plans":[{"energyLaps":1001}]}`),
		"texto": []byte(`{"version":1,"plans":[{"fuelLaps":"2"}]}`),
	} {
		if plans, err := Parse(data); err == nil {
			t.Errorf("%s: se acepta %+v", name, plans)
		}
	}
}
