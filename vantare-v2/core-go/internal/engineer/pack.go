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
	maxPackBytes      = 256 * 1024 * 1024
	maxPackEntries    = 20000
	maxPackDirectory  = 4 * 1024 * 1024
	zipEndSize        = 22
	zipEndSignature   = 0x06054b50
	firstJanuary1980  = 1<<5 | 1 // fecha MS-DOS fija: el zip solo cambia con sus clips
	packedNoticeAsset = "NOTICE.txt"
)

var (
	packName = regexp.MustCompile(`^[a-z][a-z0-9_.]*-[1-9][0-9]*\.wav$`)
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

func loadPack(path string) (map[string]packEntry, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < zipEndSize || info.Size() > maxPackBytes {
		return nil, errPack
	}
	packCache.Lock()
	defer packCache.Unlock()
	index, ok := packCache.byPath[path]
	if !ok || index.size != info.Size() || !index.modified.Equal(info.ModTime()) {
		index = packIndex{size: info.Size(), modified: info.ModTime()}
		index.entries, index.err = readPack(path, info.Size())
		packCache.byPath[path] = index
	}
	return index.entries, index.err
}

// readPack rechaza el zip entero a la primera cosa rara.
func readPack(path string, size int64) (map[string]packEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	// El directorio se acota antes de que archive/zip lo lea: sin comentario, sin
	// zip64 y pegado al final.
	end := make([]byte, zipEndSize)
	if _, err := file.ReadAt(end, size-zipEndSize); err != nil {
		return nil, errPack
	}
	u16, u32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	count, length, offset := u16(end[10:]), u32(end[12:]), u32(end[16:])
	if u32(end) != zipEndSignature || u16(end[20:]) != 0 || count > maxPackEntries || length == 0xffff ||
		length > maxPackDirectory || int64(offset)+int64(length) != size-zipEndSize {
		return nil, errPack
	}
	archive, err := zip.NewReader(file, size)
	if err != nil || len(archive.File) > maxPackEntries {
		return nil, errPack
	}
	entries := make(map[string]packEntry, len(archive.File))
	for _, member := range archive.File {
		_, repeated := entries[member.Name]
		if repeated || !packName.MatchString(member.Name) || member.Method != zip.Store ||
			member.UncompressedSize64 == 0 || member.UncompressedSize64 > maxClipBytes ||
			member.CompressedSize64 != member.UncompressedSize64 {
			return nil, errPack
		}
		start, err := member.DataOffset()
		length := int64(member.UncompressedSize64)
		if err != nil || start < 0 || start+length > size {
			return nil, errPack
		}
		entries[member.Name] = packEntry{start, length, member.CRC32}
	}
	return entries, nil
}

// PackVoice junta la voz de source (NOTICE.txt y una carpeta de clips por idioma)
// como viaja en el paquete: el aviso suelto y <idioma>.zip. Los mismos clips dan
// los mismos bytes.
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
		case entry.IsDir():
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
	return nil
}

func packLanguage(folder string) ([]byte, error) {
	clips, err := os.ReadDir(folder) // ordenados por nombre
	if err != nil {
		return nil, err
	}
	if len(clips) == 0 || len(clips) > maxPackEntries {
		return nil, fmt.Errorf("voz: %d clips en %s", len(clips), folder)
	}
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, clip := range clips {
		if !clip.Type().IsRegular() || !packName.MatchString(clip.Name()) {
			return nil, fmt.Errorf("voz: archivo no permitido %s", clip.Name())
		}
		data, err := os.ReadFile(filepath.Join(folder, clip.Name()))
		if err != nil {
			return nil, err
		}
		if len(data) == 0 || len(data) > maxClipBytes {
			return nil, fmt.Errorf("voz: tamaño no admitido en %s", clip.Name())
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
	if out.Len() > maxPackBytes {
		return nil, errors.New("voz: el paquete supera el máximo")
	}
	return out.Bytes(), nil
}

// voiceClip es un clip abierto, de la carpeta de un idioma o de su zip.
type voiceClip struct {
	io.Reader
	size  int64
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
	info, err := dir.Stat(name)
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
	return voiceClip{Reader: file, size: info.Size(), close: file.Close}, nil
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
	file, err := os.Open(path)
	if err != nil {
		return voiceClip{}, err
	}
	return voiceClip{io.NewSectionReader(file, entry.offset, entry.size), entry.size, &entry.crc, file.Close}, nil
}
