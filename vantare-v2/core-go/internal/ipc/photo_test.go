package ipc

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

// goldenPhotos lee cada n-ésima foto de una captura de Rust.
func goldenPhotos(tb testing.TB, name string, every int) []domain.Snapshot {
	tb.Helper()
	file, err := os.Open(filepath.Join(rustNative, "runtime", "tests", "golden", name+".jsonl.gz"))
	if err != nil {
		tb.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		tb.Fatal(err)
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), MaxMessage)
	var photos []domain.Snapshot
	for n := 0; scanner.Scan(); n++ {
		if n%every != 0 {
			continue
		}
		s, err := SnapshotFromSavedJSON(scanner.Bytes())
		if err != nil {
			tb.Fatal(err)
		}
		photos = append(photos, s)
	}
	if scanner.Err() != nil || len(photos) == 0 {
		tb.Fatal("captura ilegible")
	}
	return photos
}

// scramble rellena cualquier valor del dominio con calidades y datos al azar.
func scramble(r *rand.Rand, v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			scramble(r, v.Field(i))
		}
	case reflect.Pointer:
		if r.IntN(4) > 0 {
			v.Set(reflect.New(v.Type().Elem()))
			scramble(r, v.Elem())
		} else {
			v.SetZero()
		}
	case reflect.Slice:
		n := r.IntN(4)
		v.Set(reflect.MakeSlice(v.Type(), n, n))
		for i := range n {
			scramble(r, v.Index(i))
		}
	case reflect.Array:
		for i := range v.Len() {
			scramble(r, v.Index(i))
		}
	case reflect.Bool:
		v.SetBool(r.IntN(2) == 0)
	case reflect.Uint8:
		limit := 9 // las etiquetas fuera de rango caen en el valor por defecto
		if v.Type() == reflect.TypeFor[domain.QualityLevel]() {
			limit = int(domain.QualityStale) + 1
		}
		v.SetUint(uint64(r.IntN(limit)))
	case reflect.Uint, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(r.IntN(5)))
	case reflect.Int8, reflect.Int32, reflect.Int64:
		v.SetInt(int64(r.IntN(9)))
	case reflect.Float64:
		v.SetFloat([]float64{0, math.Copysign(0, -1), 1, -3, 1.5, 1e-7, 1e-5, 1e16, 1e300, math.NaN(), math.Inf(1), r.Float64() * 1000}[r.IntN(12)])
	case reflect.String:
		v.SetString([]string{"", "a", "Łódź «7»", "\"\\\n\x01\u2028<>", "\ufffd"}[r.IntN(5)])
	}
}

// El codificador directo escribe byte a byte lo mismo que el del DTO, con la
// foto entera, con cada señal suelta y con mezclas.
func TestPhotoMatchesDTOEncoder(t *testing.T) {
	photos := append(goldenPhotos(t, "lmu47", 500), goldenPhotos(t, "lmu", 1)...)
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		var s domain.Snapshot
		scramble(r, reflect.ValueOf(&s).Elem())
		s.Origin.Source.Simulator = "lmu"
		s.Origin.ReceivedAt, s.Origin.SourceTime = time.Duration(r.Int64N(1e12)), time.Duration(r.Int64N(1e12))
		photos = append(photos, s)
	}
	var dst []byte
	for i := range photos {
		demands := []Demand{All(), {}, DemandFromMask(r.Uint64())}
		if i < 40 {
			for signal := range signalCount {
				demands = append(demands, DemandFromMask(signal.bit()))
			}
		}
		for _, delivered := range demands {
			dto := SnapshotToDTO(&photos[i], delivered)
			want, err := jsonx.Marshal(dto)
			if err != nil {
				t.Fatal(err)
			}
			dst = AppendSnapshot(dst[:0], &photos[i], delivered)
			if !bytes.Equal(dst, want) {
				at := firstMismatch(dst, want)
				t.Fatalf("foto %d, señales %x, byte %d:\n%s\n%s", i, delivered.Mask(), at,
					want[max(0, at-80):min(len(want), at+80)], dst[max(0, at-80):min(len(dst), at+80)])
			}
		}
	}
}

func TestPhotoFloatMatchesJsonx(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	check := func(f float64) {
		if got, want := photoFloat(nil, f), jsonx.AppendFloat(nil, f, 64); !bytes.Equal(got, want) {
			t.Fatalf("%x: %s, se esperaba %s", math.Float64bits(f), got, want)
		}
	}
	for _, edge := range []float64{0, 1e-5, 1e16, 1 << 53, 1<<53 + 2, 1e15, math.NaN(), math.Inf(-1)} {
		for _, f := range []float64{edge, -edge, math.Nextafter(edge, 0), math.Nextafter(edge, math.Inf(1))} {
			check(f)
		}
	}
	for range 200000 {
		check(math.Float64frombits(r.Uint64()))
		check((r.Float64() - 0.5) * math.Pow(10, float64(r.IntN(30)-10)))
		check(math.Trunc((r.Float64() - 0.5) * 1e17))
	}
}

func TestPhotoMessages(t *testing.T) {
	photo := goldenPhotos(t, "lmu47", 5000)[0]
	event := &RecordingEvent{StartedAtMs: 7, State: RecordingEventStateDegraded}
	var requested Demand
	requested.Request(Gaps, 100)
	requested.Request(Weather, 500)
	var scratch []byte
	var got, want bytes.Buffer
	dto := SnapshotToDTO(&photo, All())
	if err := WriteSnapshot(&got, &photo, &scratch); err != nil {
		t.Fatal(err)
	}
	if err := WriteMessage(&want, sentMessage{Snapshot: &dto}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Error("snapshot")
	}
	got.Reset()
	want.Reset()
	dto = SnapshotToDTO(&photo, requested)
	if err := WriteDemandSnapshot(&got, &photo, requested, requested, event, &scratch); err != nil {
		t.Fatal(err)
	}
	if err := WriteMessage(&want, sentMessage{DemandSnapshot: &sentDemand{dto, requested, requested, event}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Errorf("demand_snapshot:\n%.300s\n%.300s", want.Bytes(), got.Bytes())
	}
}

func TestPhotoDoesNotAllocate(t *testing.T) {
	photo := goldenPhotos(t, "lmu47", 5000)[0]
	var scratch []byte
	send := func() {
		if err := WriteDemandSnapshot(io.Discard, &photo, All(), All(), nil, &scratch); err != nil {
			t.Fatal(err)
		}
	}
	send()
	if n := testing.AllocsPerRun(100, send); n != 0 {
		t.Fatalf("%v reservas por foto", n)
	}
}

func BenchmarkPhoto47(b *testing.B) {
	photo := goldenPhotos(b, "lmu47", 5000)[0]
	if len(photo.State.Cars) != 47 {
		b.Fatalf("coches: %d", len(photo.State.Cars))
	}
	var scratch []byte
	b.Run("WriteSnapshot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := WriteSnapshot(io.Discard, &photo, &scratch); err != nil {
				b.Fatal(err)
			}
		}
		b.SetBytes(int64(len(scratch)))
	})
}

func BenchmarkRead47(b *testing.B) {
	photo := goldenPhotos(b, "lmu47", 5000)[0]
	var frame []byte
	var message bytes.Buffer
	if err := WriteSnapshot(&message, &photo, &frame); err != nil {
		b.Fatal(err)
	}
	var scratch []byte
	b.ReportAllocs()
	b.SetBytes(int64(message.Len()))
	for b.Loop() {
		m, err := ReadBuffered(bytes.NewReader(message.Bytes()), &scratch)
		if err != nil {
			b.Fatal(err)
		}
		if err := restore(&m.Snapshot.Snapshot, nil, All(), All()); err != nil {
			b.Fatal(err)
		}
	}
}
