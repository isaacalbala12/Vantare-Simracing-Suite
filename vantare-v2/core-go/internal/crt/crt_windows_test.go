package crt

import (
	"math"
	"testing"
)

var sink float64

func TestCRT(t *testing.T) {
	for _, test := range []struct {
		name      string
		got, want float64
	}{
		// Coche 14 de lmu-fixture: math.Atan2 da -0.5667854482412824.
		{"atan2 de la captura", Atan2(-0.5369070172309875, 0.8436062932014465), -0.5667854482412825},
		{"atan2 eje", Atan2(1, 0), math.Pi / 2},
		{"atan2 cero con signo", Atan2(math.Copysign(0, -1), -1), -math.Pi},
		{"sin", Sin(1), 0.8414709848078965},
		{"cos", Cos(1), 0.5403023058681398},
		{"hypot", Hypot(3, 4), 5},
	} {
		if math.Float64bits(test.got) != math.Float64bits(test.want) {
			t.Errorf("%s: %v, esperado %v", test.name, test.got, test.want)
		}
	}
	if allocations := testing.AllocsPerRun(1000, func() {
		sink = Atan2(1, 2) + Hypot(1, 2) + Sin(1) + Cos(1)
	}); allocations != 0 {
		t.Errorf("reservas por llamada: %v", allocations)
	}
}

func BenchmarkAtan2(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sink = Atan2(0.3, -0.8)
	}
}

func BenchmarkMathAtan2(b *testing.B) {
	b.ReportAllocs()
	x := 0.3
	for b.Loop() {
		sink = math.Atan2(x, -0.8)
	}
}
