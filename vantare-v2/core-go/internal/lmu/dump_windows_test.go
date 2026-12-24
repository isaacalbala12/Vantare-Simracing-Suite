package lmu

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// Una fila por coche y refresco, con los números crudos y sin un solo nombre.
func TestDumpHasRawNumbersAndNoNames(t *testing.T) {
	frame := fixture(t, fixtureRoot+track1420)
	setText(frame, scoringBase+4, 32, "Nombre Apellido")
	setText(frame, scoringBase+36, 64, "Equipo Secreto")
	put64(frame, scoringBase+256, 12.5)
	binary.LittleEndian.PutUint32(frame[scoringBase+528:], math.Float32bits(31.5))
	binary.LittleEndian.PutUint32(frame[scoringBase+532:], math.Float32bits(70.25))
	var out strings.Builder
	d := dumper{out: &out}
	for range 2 { // la misma imagen no se repite
		if err := d.add(frame); err != nil {
			t.Fatal(err)
		}
	}
	rows := strings.Split(strings.TrimSpace(out.String()), "\n")
	if d.written != 1 || len(rows) != 43 {
		t.Fatalf("%d refrescos, %d filas", d.written, len(rows))
	}
	if fields := strings.Split(rows[0], ","); len(fields) != strings.Count(dumpHeader, ",")+1 || fields[10] != "12.5" || fields[0] != "114" || fields[1] != "0" || !strings.HasSuffix(rows[0], ",31.5,70.25") {
		t.Fatalf("fila %q", rows[0])
	}
	for _, name := range []string{"Nombre", "Apellido", "Equipo", "Secreto"} {
		if strings.Contains(out.String(), name) {
			t.Fatalf("sale %q", name)
		}
	}
}
