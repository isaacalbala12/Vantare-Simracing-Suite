package engineer

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// packed empaqueta una carpeta de voz y devuelve la carpeta instalada.
func packed(t *testing.T, source string) string {
	t.Helper()
	destination := t.TempDir()
	check(t, PackVoice(source, destination))
	return destination
}

func voiceSource(t *testing.T, size int) string {
	t.Helper()
	source := t.TempDir()
	check(t, os.MkdirAll(filepath.Join(source, "es"), 0o700))
	for _, intent := range Intents {
		for variant := uint8(1); variant <= intent.Takes(); variant++ {
			name, _ := clipName(LocaleEs, intent, variant)
			check(t, os.WriteFile(filepath.Join(source, name), flacBytes(size), 0o600))
		}
	}
	check(t, os.WriteFile(filepath.Join(source, "NOTICE.txt"), []byte("aviso"), 0o600))
	return source
}

func TestPackedVoiceIsReproducibleAndSoundsLikeItsClips(t *testing.T) {
	first := packed(t, repoVoice)
	copied := t.TempDir()
	check(t, os.CopyFS(copied, os.DirFS(repoVoice)))
	old := time.Unix(1_000_000_000, 0)
	for _, intent := range Intents {
		for variant := uint8(1); variant <= Variants; variant++ {
			name, _ := clipName(LocaleEs, intent, variant)
			modifiedAt(t, filepath.Join(copied, name), old)
		}
	}
	a, err := os.ReadFile(filepath.Join(first, "es.zip"))
	check(t, err)
	b, err := os.ReadFile(filepath.Join(packed(t, copied), "es.zip"))
	check(t, err)
	if !bytes.Equal(a, b) {
		t.Fatal("los mismos clips dan otro zip")
	}
	entries, err := os.ReadDir(first)
	check(t, err)
	if len(entries) != 2 || entries[0].Name() != "NOTICE.txt" || entries[1].Name() != "es.zip" {
		t.Fatal(entries)
	}
	for _, intent := range Intents {
		for variant := uint8(1); variant <= Variants; variant++ {
			want, _, err := resolveClip(repoVoice, LocaleEs, intent, variant)
			check(t, err)
			got, duration, err := resolveClip(first, LocaleEs, intent, variant)
			check(t, err)
			length, err := clipLength(first, LocaleEs, intent, variant)
			check(t, err)
			if !bytes.Equal(got, want) || length != duration {
				t.Fatal(intent.Key(), variant)
			}
		}
	}
}

type member struct {
	name     string
	data     []byte
	method   uint16
	declared uint64 // 0: el tamaño real
}

func rawZip(t *testing.T, path string, comment string, members []member) {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, m := range members {
		size := uint64(len(m.data))
		if m.declared != 0 {
			size = m.declared
		}
		entry, err := w.CreateRaw(&zip.FileHeader{Name: m.name, Method: m.method, CRC32: crc32.ChecksumIEEE(m.data),
			CompressedSize64: size, UncompressedSize64: size})
		check(t, err)
		_, err = entry.Write(m.data)
		check(t, err)
	}
	check(t, w.SetComment(comment))
	check(t, w.Close())
	check(t, os.WriteFile(path, out.Bytes(), 0o600))
}

// Cada rareza deja la voz como no disponible: sin pánico y sin sonar nada.
func TestBrokenPackIsNoVoice(t *testing.T) {
	good := func() []member {
		var members []member
		for _, intent := range Intents {
			for variant := 1; variant <= Variants; variant++ {
				members = append(members, member{name: fmt.Sprintf("%s-%d.flac", intent.Key(), variant), data: flacBytes(320)})
			}
		}
		return members
	}
	with := func(extra ...member) []member { return append(good(), extra...) }
	first := func(change func(*member)) []member {
		members := good()
		change(&members[0])
		return members
	}
	valid := func(name string) member { return member{name: name, data: flacBytes(320)} }
	whole := filepath.Join(t.TempDir(), "es.zip")
	rawZip(t, whole, "", good())
	bytesOf, err := os.ReadFile(whole)
	check(t, err)
	end := len(bytesOf) - zipEndSize
	// Buenos en todo salvo en lo que dice su nombre: solo los para esa protección.
	dirAt := int(binary.LittleEndian.Uint32(bytesOf[end+16:]))
	ending := func(count uint16, length, offset int) []byte {
		le := binary.LittleEndian
		b := le.AppendUint32(nil, zipEndSignature)
		b = le.AppendUint16(le.AppendUint16(le.AppendUint16(le.AppendUint16(b, 0), 0), count), count)
		b = le.AppendUint32(le.AppendUint32(b, uint32(length)), uint32(offset))
		return le.AppendUint16(b, 0)
	}
	// zip64 deja en el final corto un centinela y manda a archive/zip a otro
	// final, con las cifras de verdad y sin tope.
	zip64 := func() []byte {
		le := binary.LittleEndian
		n, size := uint64(len(good())), uint64(end-dirAt)
		b := bytes.Clone(bytesOf[:end])
		at := len(b)
		b = le.AppendUint32(b, 0x06064b50)
		b = le.AppendUint64(b, 44)
		b = le.AppendUint16(le.AppendUint16(b, 45), 45)
		b = le.AppendUint32(le.AppendUint32(b, 0), 0)
		for _, v := range []uint64{n, n, size, uint64(dirAt)} {
			b = le.AppendUint64(b, v)
		}
		b = le.AppendUint32(le.AppendUint32(b, zip64Locator), 0)
		b = le.AppendUint32(le.AppendUint64(b, uint64(at)), 1)
		return append(b, ending(0xffff, len(b)-dirAt, dirAt)...)
	}
	// El final de verdad lleva de comentario algo que, leído como final, cuadra.
	commented := func() []byte {
		b := bytes.Clone(bytesOf)
		fake := make([]byte, zipEndSize)
		binary.LittleEndian.PutUint32(fake[12:], 100)
		binary.LittleEndian.PutUint32(fake[16:], uint32(len(b)-100))
		binary.LittleEndian.PutUint16(b[end+20:], zipEndSize)
		return append(b, fake...)
	}
	long := good()
	for n := range 80 { // nombres de 60 000 letras: un directorio de casi 5 MiB
		long = append(long, member{name: fmt.Sprintf("a%s-%d.flac", strings.Repeat("a", 60_000), n+1), data: []byte("x")})
	}
	raw := func(data []byte) func(string) {
		return func(p string) { check(t, os.WriteFile(p, data, 0o600)) }
	}
	cases := map[string]func(path string){
		"basura":                     func(p string) { check(t, os.WriteFile(p, bytes.Repeat([]byte("no soy un zip "), 100), 0o600)) },
		"vacío":                      func(p string) { check(t, os.WriteFile(p, nil, 0o600)) },
		"cortado":                    func(p string) { check(t, os.WriteFile(p, bytesOf[:len(bytesOf)/2], 0o600)) },
		"zip64":                      raw(zip64()),
		"comentario que cuadra":      raw(commented()),
		"basura delante":             raw(append(bytes.Repeat([]byte("x"), 100), bytesOf...)),
		"directorio de más de 4 MiB": func(p string) { rawZip(t, p, "", long) },
		"falta un clip":              func(p string) { rawZip(t, p, "", good()[1:]) },
		"formato malo": func(p string) {
			rawZip(t, p, "", first(func(m *member) { m.data = []byte("esto no es un FLAC, ni de lejos, ni nada de nada") }))
		},
		"nombre con ..":       func(p string) { rawZip(t, p, "", with(valid("../a-1.flac"))) },
		"ruta interior":       func(p string) { rawZip(t, p, "", with(valid("es/../a-1.flac"))) },
		"barra invertida":     func(p string) { rawZip(t, p, "", with(valid(`..\a-1.flac`))) },
		"ruta absoluta":       func(p string) { rawZip(t, p, "", with(valid("C:/a-1.flac"))) },
		"nombre ajeno":        func(p string) { rawZip(t, p, "", with(valid("guion.txt"))) },
		"repetido":            func(p string) { rawZip(t, p, "", with(good()[0])) },
		"comprimido":          func(p string) { rawZip(t, p, "", first(func(m *member) { m.method = zip.Deflate })) },
		"tamaño absurdo":      func(p string) { rawZip(t, p, "", with(member{name: "a-1.flac", data: []byte("x"), declared: 1 << 40})) },
		"clip de 5 MiB":       func(p string) { rawZip(t, p, "", with(member{name: "a-1.flac", data: make([]byte, 5<<20)})) },
		"se sale del archivo": func(p string) { rawZip(t, p, "", with(member{name: "a-1.flac", data: []byte("x"), declared: 1 << 20})) },
	}
	for name, write := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write(filepath.Join(root, "es.zip"))
			p := NewPacks(root)
			p.Scan()
			if p.Complete["es"] {
				t.Fatal("dada por buena")
			}
			voice, err := newVoice(root)
			check(t, err)
			failed := 0
			for _, intent := range Intents {
				for variant := uint8(1); variant <= Variants; variant++ {
					if _, err := voice.clip(LocaleEs, intent, variant); err != nil {
						failed++
						if errorKind(err) == "Other" {
							t.Fatal("el fallo no es del clip:", err)
						}
					}
				}
			}
			if failed == 0 {
				t.Fatal("ningún clip falló")
			}
		})
	}
	root := t.TempDir()
	rawZip(t, filepath.Join(root, "es.zip"), "", good())
	p := NewPacks(root)
	p.Scan()
	if !p.Complete["es"] {
		t.Fatal("el zip bueno de partida no vale")
	}
}

// El zip se vuelve a mirar si cambia de tamaño o de fecha.
func TestPackIsReadAgainWhenSizeOrDateChange(t *testing.T) {
	path := filepath.Join(packed(t, voiceSource(t, 320)), "es.zip")
	info, err := os.Stat(path)
	check(t, err)
	good, err := os.ReadFile(path)
	check(t, err)
	broken := bytes.Clone(good)
	broken[len(broken)-zipEndSize] = 0
	for name, change := range map[string]struct {
		data []byte
		date time.Time
	}{
		"otro tamaño, misma fecha": {append(bytes.Clone(good), 0), info.ModTime()},
		"mismo tamaño, otra fecha": {broken, info.ModTime().Add(-time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, os.WriteFile(path, good, 0o600))
			modifiedAt(t, path, info.ModTime())
			if _, err := loadPack(path); err != nil {
				t.Fatal(err)
			}
			check(t, os.WriteFile(path, change.data, 0o600))
			modifiedAt(t, path, change.date)
			if _, err := loadPack(path); err == nil {
				t.Fatal("se quedó con el índice anterior")
			}
		})
	}
}

// Medir lee la cabecera; el sonido dañado se descubre al ir a sonar, sin caerse.
func TestCorruptedSoundIsCaughtWhenPlayed(t *testing.T) {
	root := packed(t, voiceSource(t, 320))
	path := filepath.Join(root, "es.zip")
	data, err := os.ReadFile(path)
	check(t, err)
	entries, err := readPack(path, int64(len(data)))
	check(t, err)
	name, _ := clipName(LocaleEs, Blue, 1)
	entry := entries[filepath.Base(name)]
	data[entry.offset+entry.size-1] ^= 0xff
	check(t, os.WriteFile(path, data, 0o600))
	modifiedAt(t, path, time.Unix(1_000_000_000, 0))
	if _, err := clipLength(root, LocaleEs, Blue, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveClip(root, LocaleEs, Blue, 1); errorKind(err) != "InvalidData" {
		t.Fatal(err)
	}
}

func TestPackerRefusesAVoiceThatIsNotTheCatalogue(t *testing.T) {
	blue := "es/flags.blue-1.flac"
	write := func(data []byte, names ...string) func(string) {
		return func(source string) {
			for _, name := range names {
				check(t, os.MkdirAll(filepath.Dir(filepath.Join(source, name)), 0o700))
				check(t, os.WriteFile(filepath.Join(source, name), data, 0o600))
			}
		}
	}
	remove := func(pattern string) func(string) {
		return func(source string) {
			found, err := filepath.Glob(filepath.Join(source, pattern))
			check(t, err)
			for _, name := range found {
				check(t, os.Remove(name))
			}
		}
	}
	var misspelt []string
	for v := range Variants {
		misspelt = append(misspelt, fmt.Sprintf("es/radio.chek-%d.flac", v+1))
	}
	for name, spoil := range map[string]func(string){
		"archivo ajeno":        write([]byte("x"), "es/guion.txt"),
		"clip suelto":          write(flacBytes(320), "muestra.flac"),
		"nombre raro":          write(flacBytes(320), "es/Toma 1.flac"),
		"sin licencia":         remove("NOTICE.txt"),
		"falta un clip":        remove(blue),
		"falta un aviso":       remove("es/flags.blue-*.flac"),
		"un FLAC que no lo es": write([]byte("esto no es un FLAC, ni de lejos, ni nada de nada"), blue),
		"otro idioma":          write(flacBytes(320), "es-ES/flags.blue-1.flac"),
		"clave que no existe":  write(flacBytes(320), misspelt...),
		"toma de más":          write(flacBytes(320), "es/flags.blue-6.flac"),
		"clip de 5 MiB":        write(make([]byte, 5<<20), blue),
	} {
		source := voiceSource(t, 320)
		spoil(source)
		if err := PackVoice(source, t.TempDir()); err == nil {
			t.Error("aceptó:", name)
		}
	}
	check(t, PackVoice(voiceSource(t, 320), t.TempDir()))
}

// Mil clips del tamaño de los de verdad: siguen siendo dos archivos y la radio
// solo guarda dónde está cada uno.
func TestThousandClips(t *testing.T) {
	source := voiceSource(t, 70_000)
	clip := flacBytes(70_000)
	for n := len(Intents) * Variants; n < 1000; n++ {
		check(t, os.WriteFile(filepath.Join(source, "es", fmt.Sprintf("extra.%d-1.flac", n)), clip, 0o600))
	}
	// PackVoice solo admite el catálogo: el zip de mil se arma por debajo.
	data, err := packLanguage(filepath.Join(source, "es"))
	check(t, err)
	root := t.TempDir()
	check(t, os.WriteFile(filepath.Join(root, "es.zip"), data, 0o600))
	info, err := os.Stat(filepath.Join(root, "es.zip"))
	check(t, err)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	started := time.Now()
	entries, err := loadPack(filepath.Join(root, "es.zip"))
	check(t, err)
	open := time.Since(started)
	runtime.GC()
	runtime.ReadMemStats(&after)
	kept := int64(after.HeapAlloc) - int64(before.HeapAlloc)

	p := NewPacks(root)
	started = time.Now()
	p.Scan()
	scan := time.Since(started)
	started = time.Now()
	for name := range entries { // como si el catálogo tuviera los mil
		c, err := openPacked(filepath.Join(root, "es.zip"), name, nil)
		check(t, err)
		header := make([]byte, flacHeader)
		_, err = c.Read(header)
		check(t, err)
		check(t, c.close())
	}
	headers := time.Since(started)
	started = time.Now()
	_, _, err = resolveClip(root, LocaleEs, Blue, 1)
	check(t, err)
	one := time.Since(started)
	t.Logf("es.zip %d bytes; abrir %v y %d KiB retenidos; validar el catálogo %v; las 1000 cabeceras %v; un clip %v",
		info.Size(), open, kept/1024, scan, headers, one)
	// Holgados: solo cazan que se vuelva a cargar el sonido entero.
	if len(entries) != 1000 || !p.Complete["es"] || kept > 2<<20 || open > 2*time.Second {
		t.Fatal(len(entries), p.Complete["es"], kept, open)
	}
}
