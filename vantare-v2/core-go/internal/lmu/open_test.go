package lmu

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/jsonx"
)

type member struct {
	name string
	body []byte
}

func corpusFile(t testing.TB, raw []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "corpus.tar.gz")
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func tarBytes(t testing.TB, members ...member) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, m := range members {
		if err := w.WriteHeader(&tar.Header{Name: m.name, Size: int64(len(m.body)), Mode: 0o600, Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(m.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func manifestOf(instants ...string) member {
	events := ""
	for i, at := range instants {
		if i > 0 {
			events += ","
		}
		events += `{"kind":"shm","atUtc":"` + at + `"}`
	}
	return member{"manifest.json", []byte(`{"schema":"` + corpusSchema + `","build":"1.3.0.0","events":[` + events + `]}`)}
}

func TestCorpusClockCrossesMidnight(t *testing.T) {
	for _, pair := range [][2]string{
		{"2026-10-13T23:59:59.5Z", "2026-10-14T00:00:00.5Z"},
		{"2026-12-31T23:59:59.5Z", "2027-01-01T00:00:00.5Z"},
		{"2028-02-28T23:59:59.5Z", "2028-02-29T00:00:00.5Z"},
	} {
		frame := real44(t)
		r, err := OpenReplay(corpusFile(t, tarBytes(t, manifestOf(pair[0], pair[1]), member{"shm-0.bin", frame}, member{"shm-1.bin", frame})))
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range []time.Duration{time.Second, 2 * time.Second} {
			recorded, _ := r.NextRecordedAt()
			same(t, pair[0], recorded, at)
			if _, ok, err := r.Poll(at); !ok || err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestCorpusInstantsOutOfRangeAreRejected(t *testing.T) {
	const first = "2026-10-10T10:00:00.0Z"
	for _, bad := range []string{
		"2026-10-10T25:00:00.0Z", "2026-10-10T24:00:00.0Z", "2026-10-10T10:60:00.0Z", "2026-10-10T10:00:60.0Z",
		"2026-10-10T-1:00:00.0Z", "2026-10-10T10:00:00:99.0Z", "2026-02-30T10:00:00.0Z", "2026-10-10T09:00:00.0Z",
		"2026-10-10T11:00:00Z", "2026-10-10T11:00:00.0+01:00", "mañana",
	} {
		r, err := OpenReplay(corpusFile(t, tarBytes(t, manifestOf(first, bad), member{"shm-0.bin", real44(t)}, member{"shm-1.bin", real44(t)})))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := r.Poll(time.Hour); !ok || err != nil {
			t.Fatal(err)
		}
		var rejected adapter.RejectedError
		if _, ok, err := r.Poll(time.Hour); ok || !errors.As(err, &rejected) {
			t.Errorf("aceptado %s: %v", bad, err)
		}
		_ = r.Close()
	}
}

func TestLateCorpusErrorIsNotACleanEnd(t *testing.T) {
	members := []member{manifestOf("2026-10-02T10:00:00.0Z", "2026-10-02T10:00:01.0Z"), {"shm-000.bin", real44(t)}}
	r, err := OpenReplay(corpusFile(t, tarBytes(t, members...)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, ok, err := r.Poll(time.Second); !ok || err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{2 * time.Second, 3 * time.Second} {
		var rejected adapter.RejectedError
		if _, ok, err := r.Poll(at); ok || !errors.As(err, &rejected) {
			t.Errorf("a %v: %v", at, err)
		}
	}
}

func TestOversizedAndForeignTarMembersAreRejectedBeforeTheirBody(t *testing.T) {
	for _, test := range []struct {
		name string
		kind byte
		size int64
	}{
		{"shm-000.bin", tar.TypeReg, 2 << 20}, {"rest-000.json", tar.TypeReg, 10 << 20},
		{"manifest.json", tar.TypeReg, 32 << 20}, {"otro", tar.TypeReg, 5 << 20}, {"enlace", tar.TypeSymlink, 0},
	} {
		var out bytes.Buffer
		w := tar.NewWriter(&out)
		if err := w.WriteHeader(&tar.Header{Name: test.name, Typeflag: test.kind, Size: test.size, Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		// Solo la cabecera: rechazar por tamaño no puede necesitar el cuerpo.
		_, _, err := readMember(tar.NewReader(bytes.NewReader(out.Bytes())))
		if err == nil || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}

func TestOpenReplayRefusesWhatItCannotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "frame.bin")
	for _, test := range []struct {
		size int
		ok   bool
	}{{maxFrameBytes + 1, false}, {objectOutSize + 512, true}} {
		body := append(real44(t), make([]byte, test.size-objectOutSize)...)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := OpenReplay(path, build13)
		if (err == nil) != test.ok {
			t.Fatalf("%d bytes: %v", test.size, err)
		}
		if test.ok {
			if o, ok, err := r.Poll(0); !ok || err != nil || len(o.State.Cars) != 44 {
				t.Errorf("extensión de layout: %v", err)
			}
		}
	}
	for _, args := range [][]string{
		{fixtureRoot + "lmu-fixture.bin"}, {fixtureRoot + "no-existe.bin", build13}, {fixtureRoot + "README.md"},
		{corpusFile(t, tarBytes(t, manifestOf("2026-10-02T10:00:00.0Z")))},
		{corpusFile(t, tarBytes(t, member{"shm-0.bin", nil}))},
	} {
		if r, err := OpenReplay(args[0], args[1:]...); err == nil {
			_ = r.Close()
			t.Errorf("abierto %v", args)
		}
	}
}

func written(t testing.TB, records ...Record) []byte {
	t.Helper()
	var out bytes.Buffer
	w := NewWriter(&out)
	for _, record := range records {
		if err := w.Record(record); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// readAll devuelve los cuerpos leídos y el error que detuvo la lectura.
func readAll(t testing.TB, data []byte) ([][]byte, error) {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var bodies [][]byte
	for {
		record, err := r.Next()
		if err != nil {
			if _, again := r.Next(); err != io.EOF && again != io.EOF {
				t.Errorf("sigue leyendo tras el error: %v", again)
			}
			return bodies, err
		}
		bodies = append(bodies, record.Body)
	}
}

func TestRecordingKeepsShrinkingAndGrowingSources(t *testing.T) {
	frame := fixture(t, runtimeFixtures+"lmu-rest-2026-10-14/frame.bin")
	bodies := [][]byte{frame, frame[:100], frame, {}}
	records := []Record{}
	for _, body := range bodies[:3] {
		records = append(records, Record{Kind: "shm", Key: "LMU_Data", Body: body})
	}
	data := written(t, append(records, Record{Kind: "footer"})...)
	got, err := readAll(t, data)
	if err != io.EOF || !slices.EqualFunc(got, bodies, bytes.Equal) {
		t.Fatalf("%d cuerpos, %v", len(got), err)
	}
	if _, err := readAll(t, written(t, records...)); err == nil || err == io.EOF {
		t.Errorf("sin footer: %v", err)
	}
	if _, err := readAll(t, data[:len(data)-5]); err == nil || err == io.EOF {
		t.Errorf("sin CRC: %v", err)
	}
	if _, err := readAll(t, written(t, Record{Kind: "footer"}, Record{Kind: "shm"})); err == nil || err == io.EOF {
		t.Errorf("datos tras el footer: %v", err)
	}
}

// raw escribe un registro a mano: longitudes declaradas, metadatos y cuerpo.
func raw(t testing.TB, metaLen, bodyLen uint32, payload []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	header := binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, metaLen), bodyLen)
	if _, err := gz.Write(append(header, payload...)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestRecordingLimits(t *testing.T) {
	meta, err := jsonx.Marshal(Record{Kind: "rest", Key: "a", SHA256: "0"})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"metadatos":      raw(t, maxMeta+1, 0, nil),
		"cuerpo":         raw(t, 2, maxBody+1, []byte("{}")),
		"sin kind":       raw(t, 2, 0, []byte("{}")),
		"hash":           raw(t, uint32(len(meta)), 1, append(slices.Clone(meta), 'x')),
		"cuerpo cortado": raw(t, uint32(len(meta)), 100, meta),
	} {
		if _, err := readAll(t, data); err == nil || err == io.EOF {
			t.Errorf("%s: %v", name, err)
		}
	}
	w := NewWriter(io.Discard)
	if err := w.Record(Record{Body: make([]byte, maxBody+1)}); err == nil {
		t.Error("escribe un cuerpo de más de 16 MiB")
	}
	for i := range maxKeys {
		if err := w.Record(Record{Kind: "rest", Key: string(rune('a' + i))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Record(Record{Kind: "rest", Key: "una más"}); err == nil {
		t.Error("admite más fuentes que el tope")
	}
}

func TestRecordingHistoryHasAnAggregateLimit(t *testing.T) {
	body := make([]byte, maxBody)
	var records []Record
	for _, key := range []string{"a", "b", "c", "d"} {
		records = append(records, Record{Kind: "rest", Key: key, Body: body})
	}
	got, err := readAll(t, written(t, append(records, Record{Kind: "footer"})...))
	// Cuatro cuerpos de 16 MiB más sus claves pasan de 64 MiB.
	if len(got) != 3 || err == nil || err == io.EOF {
		t.Fatalf("%d cuerpos, %v", len(got), err)
	}
	// Reducir una fuente devuelve su parte del presupuesto.
	records = []Record{records[0], records[1], records[2], {Kind: "rest", Key: "a", Body: body[:4]},
		{Kind: "rest", Key: "d", Body: body}, {Kind: "footer"}}
	if got, err := readAll(t, written(t, records...)); len(got) != 6 || err != io.EOF {
		t.Errorf("%d cuerpos, %v", len(got), err)
	}
}
