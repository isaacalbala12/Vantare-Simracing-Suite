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
	writeVoice(t, source, size)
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
				members = append(members, member{name: fmt.Sprintf("%s-%d.wav", intent.Key(), variant), data: wavBytes(320)})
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
	valid := func(name string) member { return member{name: name, data: wavBytes(320)} }
	whole := filepath.Join(t.TempDir(), "es.zip")
	rawZip(t, whole, "", good())
	bytesOf, err := os.ReadFile(whole)
	check(t, err)
	end := len(bytesOf) - zipEndSize
	patched := func(at int, value uint32) []byte {
		b := bytes.Clone(bytesOf)
		binary.LittleEndian.PutUint32(b[end+at:], value)
		return b
	}
	many := make([]member, maxPackEntries+1)
	for n := range many {
		many[n] = member{name: fmt.Sprintf("a-%d.wav", n+1), data: []byte("x")}
	}
	cases := map[string]func(path string){
		"basura":            func(p string) { check(t, os.WriteFile(p, bytes.Repeat([]byte("no soy un zip "), 100), 0o600)) },
		"vacío":             func(p string) { check(t, os.WriteFile(p, nil, 0o600)) },
		"cortado":           func(p string) { check(t, os.WriteFile(p, bytesOf[:len(bytesOf)/2], 0o600)) },
		"directorio enorme": func(p string) { check(t, os.WriteFile(p, patched(12, 1<<30), 0o600)) },
		"zip64":             func(p string) { check(t, os.WriteFile(p, patched(16, 0xffffffff), 0o600)) },
		"comentario":        func(p string) { rawZip(t, p, "x", good()) },
		"demasiados":        func(p string) { rawZip(t, p, "", many) },
		"archivo gigante": func(p string) {
			file, err := os.Create(p)
			check(t, err)
			check(t, file.Truncate(maxPackBytes+1))
			check(t, file.Close())
		},
		"falta un clip": func(p string) { rawZip(t, p, "", good()[1:]) },
		"formato malo": func(p string) {
			rawZip(t, p, "", first(func(m *member) { m.data = []byte("esto no es un wav, ni de lejos, ni nada de nada") }))
		},
		"nombre con ..":       func(p string) { rawZip(t, p, "", with(valid("../a-1.wav"))) },
		"ruta interior":       func(p string) { rawZip(t, p, "", with(valid("es/../a-1.wav"))) },
		"barra invertida":     func(p string) { rawZip(t, p, "", with(valid(`..\a-1.wav`))) },
		"ruta absoluta":       func(p string) { rawZip(t, p, "", with(valid("C:/a-1.wav"))) },
		"nombre ajeno":        func(p string) { rawZip(t, p, "", with(valid("guion.txt"))) },
		"repetido":            func(p string) { rawZip(t, p, "", with(good()[0])) },
		"comprimido":          func(p string) { rawZip(t, p, "", first(func(m *member) { m.method = zip.Deflate })) },
		"tamaño absurdo":      func(p string) { rawZip(t, p, "", with(member{name: "a-1.wav", data: []byte("x"), declared: 1 << 40})) },
		"clip de 5 MiB":       func(p string) { rawZip(t, p, "", with(member{name: "a-1.wav", data: make([]byte, 5<<20)})) },
		"se sale del archivo": func(p string) { rawZip(t, p, "", with(member{name: "a-1.wav", data: []byte("x"), declared: 1 << 20})) },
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

// Medir lee la cabecera; el sonido dañado se descubre al ir a sonar, sin caerse.
func TestCorruptedSoundIsCaughtWhenPlayed(t *testing.T) {
	root := packed(t, voiceSource(t, 320))
	path := filepath.Join(root, "es.zip")
	data, err := os.ReadFile(path)
	check(t, err)
	entries, err := readPack(path, int64(len(data)))
	check(t, err)
	name, _ := clipName(LocaleEs, Blue, 1)
	data[entries[filepath.Base(name)].offset+wavHeader] ^= 0xff
	check(t, os.WriteFile(path, data, 0o600))
	modifiedAt(t, path, time.Unix(1_000_000_000, 0))
	if _, err := clipLength(root, LocaleEs, Blue, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveClip(root, LocaleEs, Blue, 1); errorKind(err) != "InvalidData" {
		t.Fatal(err)
	}
}

func TestPackerRefusesForeignFiles(t *testing.T) {
	for _, name := range []string{"es/guion.txt", "muestra.wav", "es/Toma 1.wav"} {
		source := voiceSource(t, 320)
		check(t, os.WriteFile(filepath.Join(source, name), []byte("x"), 0o600))
		if err := PackVoice(source, t.TempDir()); err == nil {
			t.Error("aceptó", name)
		}
	}
	source := voiceSource(t, 320)
	check(t, os.Remove(filepath.Join(source, "NOTICE.txt")))
	if PackVoice(source, t.TempDir()) == nil {
		t.Error("aceptó una voz sin licencia")
	}
}

// Mil clips del tamaño de los de verdad: siguen siendo dos archivos y la radio
// solo guarda dónde está cada uno.
func TestThousandClips(t *testing.T) {
	source := voiceSource(t, 70_000)
	clip := wavBytes(70_000)
	for n := len(Intents) * Variants; n < 1000; n++ {
		check(t, os.WriteFile(filepath.Join(source, "es", fmt.Sprintf("extra.%d-1.wav", n)), clip, 0o600))
	}
	root := packed(t, source)
	files, err := os.ReadDir(root)
	check(t, err)
	info, err := os.Stat(filepath.Join(root, "es.zip"))
	check(t, err)
	if len(files) != 2 {
		t.Fatal(files)
	}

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
		header := make([]byte, wavHeader)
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
