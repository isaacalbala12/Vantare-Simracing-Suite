package engineer

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// La voz instalada es un zip por idioma, sin comprimir (es.zip): un solo miembro
// del manifiesto, tenga sesenta clips o mil. No se descomprime a disco.
const (
	maxPackDirectory  = 4 * 1024 * 1024 // acota la memoria del índice
	zipEndSize        = 22
	zipEndSignature   = 0x06054b50
	zip64LocatorSize  = 20
	zip64Locator      = 0x07064b50
	firstJanuary1980  = 1<<5 | 1 // fecha MS-DOS fija: el zip solo cambia con sus clips
	packedNoticeAsset = "NOTICE.txt"
)

var (
	packName = regexp.MustCompile(`^[a-z][a-z0-9_.]*-[1-9][0-9]*\.flac$`)
	errPack  = clipError{"InvalidData", "paquete de voz roto o no admitido"}
)

type packEntry struct {
	offset, size int64
	crc          uint32
}

// packIndex guarda del último zip mirado solo dónde está cada clip, y no deja el
// archivo abierto: cada clip se lee cuando hace falta.
type packIndex struct {
	size     int64
	modified time.Time
	entries  map[string]packEntry
	err      error
}

var packCache = struct {
	sync.Mutex
	byPath map[string]packIndex
}{byPath: map[string]packIndex{}}

// openPackFile se sustituye en las pruebas.
var openPackFile = os.Open

// loadPack guarda el índice o que el zip está roto. Un fallo pasajero (ocupado,
// sin leer) no se guarda: la próxima vez se vuelve a mirar.
func loadPack(path string) (map[string]packEntry, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < zipEndSize {
		return nil, errPack
	}
	packCache.Lock()
	defer packCache.Unlock()
	index, ok := packCache.byPath[path]
	if !ok || index.size != info.Size() || !index.modified.Equal(info.ModTime()) {
		index = packIndex{size: info.Size(), modified: info.ModTime()}
		index.entries, index.err = readPack(path, info.Size())
		if index.err != nil && !errors.Is(index.err, errPack) {
			return nil, index.err
		}
		packCache.byPath[path] = index
	}
	return index.entries, index.err
}

// sourceReader apunta el fallo de lectura, que archive/zip no distingue siempre
// de un zip roto.
type sourceReader struct {
	file *os.File
	err  error
}

func (r *sourceReader) ReadAt(p []byte, offset int64) (int, error) {
	n, err := r.file.ReadAt(p, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

// readPack rechaza el zip entero a la primera cosa rara (errPack); cualquier
// otro error es de abrirlo o leerlo.
func readPack(path string, size int64) (map[string]packEntry, error) {
	file, err := openPackFile(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	source := &sourceReader{file: file}
	broken := func() (map[string]packEntry, error) {
		if source.err != nil {
			return nil, source.err
		}
		return nil, errPack
	}
	// El directorio se acota antes de que archive/zip lo lea: el fin sin
	// comentario, el directorio pegado a él y sin zip64, que lo redirige.
	end := make([]byte, zipEndSize)
	if _, err := source.ReadAt(end, size-zipEndSize); err != nil {
		return broken()
	}
	u32 := binary.LittleEndian.Uint32
	length, offset := u32(end[12:]), u32(end[16:])
	if u32(end) != zipEndSignature || length > maxPackDirectory || int64(offset)+int64(length) != size-zipEndSize {
		return broken()
	}
	if size >= zipEndSize+zip64LocatorSize {
		locator := make([]byte, 4)
		if _, err := source.ReadAt(locator, size-zipEndSize-zip64LocatorSize); err != nil || u32(locator) == zip64Locator {
			return broken()
		}
	}
	archive, err := zip.NewReader(source, size)
	if err != nil {
		return broken()
	}
	entries := make(map[string]packEntry, len(archive.File))
	for _, member := range archive.File {
		_, repeated := entries[member.Name]
		if repeated || !packName.MatchString(member.Name) || member.Method != zip.Store ||
			member.UncompressedSize64 == 0 || member.UncompressedSize64 > maxClipBytes ||
			member.CompressedSize64 != member.UncompressedSize64 {
			return broken()
		}
		start, err := member.DataOffset()
		length := int64(member.UncompressedSize64)
		if err != nil || start < 0 || start+length > size {
			return broken()
		}
		entries[member.Name] = packEntry{start, length, member.CRC32}
	}
	return entries, nil
}

// PackVoice junta la voz de source (NOTICE.txt y una carpeta de clips por idioma)
// como viaja en el paquete: el aviso suelto y <idioma>.zip. Los mismos clips dan
// los mismos bytes. Falla si lo armado no es una voz completa del catálogo.
func PackVoice(source, destination string) error {
	top, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}
	noticed, languages := false, 0
	for _, entry := range top {
		switch {
		case entry.Name() == packedNoticeAsset && entry.Type().IsRegular():
			notice, err := os.ReadFile(filepath.Join(source, entry.Name()))
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(destination, entry.Name()), notice, 0o644); err != nil {
				return err
			}
			noticed = true
		case entry.IsDir() && entry.Name() == LocaleEs.Code(): // la única con voz grabada
			data, err := packLanguage(filepath.Join(source, entry.Name()))
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(destination, entry.Name()+".zip"), data, 0o644); err != nil {
				return err
			}
			languages++
		default:
			return fmt.Errorf("voz: archivo no permitido %s", entry.Name())
		}
	}
	if !noticed || languages == 0 {
		return errors.New("voz sin aviso de licencia o sin clips")
	}
	return checkPacked(destination, LocaleEs)
}

// checkPacked lee lo empaquetado como lo leerá la radio. Admite cualquier clave
// de la tabla del catálogo, entera; las de Intents son obligatorias.
func checkPacked(destination string, locale Locale) error {
	if isDir(filepath.Join(destination, locale.Code())) {
		return errors.New("voz: la salida tiene una carpeta de clips que taparía el zip")
	}
	path := filepath.Join(destination, locale.Code()+".zip")
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	entries, err := readPack(path, info.Size())
	if err != nil {
		return fmt.Errorf("voz: %s: %w", path, err)
	}
	known := map[string]int{}
	for i := range intents {
		for variant := uint8(1); variant <= Intent(i).Takes(); variant++ {
			name, _ := clipName(locale, Intent(i), variant)
			known[filepath.Base(name)] = i
		}
	}
	takes := map[int]int{}
	for name := range entries {
		intent, ok := known[name]
		if !ok {
			return fmt.Errorf("voz: %s no está en el catálogo", name)
		}
		clip, err := openPacked(path, name, fs.ErrNotExist)
		if err != nil {
			return err
		}
		_, err = measure(clip)
		if err != nil {
			return fmt.Errorf("voz: %s: %w", name, err)
		}
		takes[intent]++
	}
	for intent, count := range takes {
		if expected := Intent(intent).Takes(); count != int(expected) {
			return fmt.Errorf("voz: %s tiene %d tomas de %d", Intent(intent).Key(), count, expected)
		}
	}
	if complete, _ := completeVoice(destination, locale); !complete {
		return errors.New("voz incompleta: faltan avisos del catálogo")
	}
	return nil
}

func packLanguage(folder string) ([]byte, error) {
	clips, err := os.ReadDir(folder) // ordenados por nombre
	if err != nil {
		return nil, err
	}
	if len(clips) == 0 {
		return nil, fmt.Errorf("voz: %d clips en %s", len(clips), folder)
	}
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, clip := range clips {
		if !clip.Type().IsRegular() || !packName.MatchString(clip.Name()) {
			return nil, fmt.Errorf("voz: archivo no permitido %s", clip.Name())
		}
		info, err := clip.Info()
		if err != nil {
			return nil, err
		}
		if info.Size() == 0 || info.Size() > maxClipBytes {
			return nil, fmt.Errorf("voz: %s: %w", clip.Name(), errClipSize)
		}
		data, err := os.ReadFile(filepath.Join(folder, clip.Name()))
		if err != nil {
			return nil, err
		}
		if _, _, err := flacToWAV(data); err != nil {
			return nil, fmt.Errorf("voz: %s: %w", clip.Name(), err)
		}
		member, err := archive.CreateRaw(&zip.FileHeader{Name: clip.Name(), Method: zip.Store, ModifiedDate: firstJanuary1980,
			CRC32: crc32.ChecksumIEEE(data), CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))})
		if err != nil {
			return nil, err
		}
		if _, err := member.Write(data); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// voiceClip es un clip abierto, de la carpeta de un idioma o de su zip.
type voiceClip struct {
	io.Reader
	size  int64
	flac  bool
	crc   *uint32 // solo en el zip
	close func() error
}

// openClip mira primero la carpeta <idioma> y, si no la hay, <idioma>.zip.
// No admite clips que salgan de la carpeta ni medios irregulares.
func openClip(root string, locale Locale, name string) (voiceClip, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return voiceClip{}, err
	}
	defer dir.Close()
	missing := clipError{"NotFound", "clip ausente: " + name}
	if _, err := dir.Lstat(locale.Code()); errors.Is(err, fs.ErrNotExist) {
		return openPacked(filepath.Join(root, locale.Code()+".zip"), filepath.Base(name), missing)
	}
	wavName := legacyClipName(name)
	info, err := dir.Stat(wavName)
	flac := errors.Is(err, fs.ErrNotExist)
	if flac {
		info, err = dir.Stat(name)
	} else {
		name = wavName
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return voiceClip{}, missing
	case err != nil && bytes.Contains([]byte(err.Error()), []byte("escapes")):
		return voiceClip{}, errIrregular
	case err != nil:
		return voiceClip{}, err
	case !info.Mode().IsRegular():
		return voiceClip{}, errIrregular
	case info.Size() == 0 || info.Size() > maxClipBytes:
		return voiceClip{}, errClipSize
	}
	file, err := dir.Open(name)
	if err != nil {
		return voiceClip{}, err
	}
	return voiceClip{Reader: file, size: info.Size(), flac: flac, close: file.Close}, nil
}

func openPacked(path, name string, missing error) (voiceClip, error) {
	entries, err := loadPack(path)
	if errors.Is(err, fs.ErrNotExist) {
		return voiceClip{}, missing
	}
	if err != nil {
		return voiceClip{}, err
	}
	entry, ok := entries[name]
	if !ok {
		return voiceClip{}, missing
	}
	file, err := openPackFile(path)
	if err != nil {
		return voiceClip{}, err
	}
	return voiceClip{io.NewSectionReader(file, entry.offset, entry.size), entry.size, true, &entry.crc, file.Close}, nil
}
