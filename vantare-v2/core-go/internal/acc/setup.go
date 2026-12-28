package acc

// Activar el broadcasting de ACC: es lo único que Vantare escribe en la carpeta
// del juego, y solo si se pide. Se cambian los bytes de nuestros dos campos y
// nada más; la contraseña nunca sale de aquí.

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"unicode/utf16"

	"vantare/core/internal/ipc/files"
)

// SetupState es cómo está el ajuste.
type SetupState string

const (
	SetupOff       SetupState = "off"       // por activar
	SetupByVantare SetupState = "byVantare" // activado por Vantare
	SetupAlready   SetupState = "already"   // ya estaba activado
	SetupBlocked   SetupState = "blocked"   // no se puede tocar
)

// Motivos de SetupBlocked.
const (
	BlockedNoFolder   = "noFolder" // ACC no se ha abierto nunca
	BlockedUnreadable = "unreadable"
	BlockedLink       = "link"
	BlockedReadOnly   = "readOnly"
	BlockedTooLarge   = "tooLarge"
	BlockedNoCopy     = "copy" // falta la copia con la que deshacer
)

// Setup es el estado y, si está por activar, qué falta.
type Setup struct {
	State    SetupState
	Blocked  string
	Port     bool // falta el puerto
	Password bool // falta la contraseña
}

const (
	setupPort    = 9000
	passwordKey  = "connectionPassword"
	recordSuffix = ".vantare"
	copySuffix   = ".vantare-copia"
)

// portKeys en el orden en que los lee [parseConfig]; ACC escribe la segunda.
var portKeys = []string{"udpListenerPort", "updListenerPort"}

// BlockedError dice por qué no se toca el archivo.
type BlockedError string

func (e BlockedError) Error() string { return "broadcasting.json no se toca: " + string(e) }

// writeSetup es variable solo para probar un guardado que falla.
var writeSetup = func(path string, data, expected []byte) error {
	return files.Save(path, data, files.Observed(expected), files.Options{Limit: maxConfigBytes})
}

// record es lo que Vantare deja junto al archivo para poder deshacer.
type setupRecord struct {
	Copy     string `json:"copy"`     // vacío: el archivo no existía
	Written  string `json:"written"`  // huella de lo que escribimos
	Port     bool   `json:"port"`     // pusimos el puerto
	Password string `json:"password"` // huella de la contraseña puesta, o vacío
}

type member struct {
	key               string
	start, value, end int
}

// document es el texto de broadcasting.json con la posición de cada campo.
type document struct {
	bom     string
	text    []byte
	wide    bool // UTF-16 LE
	members []member
}

func parseDocument(b []byte) (document, error) {
	wide := bytes.HasPrefix(b, []byte{0xff, 0xfe}) || len(b) > 1 && b[1] == 0
	text, err := decodeText(b)
	if err != nil {
		return document{}, err
	}
	d := document{wide: wide}
	if rest, ok := bytes.CutPrefix(text, []byte("\ufeff")); ok {
		d.bom, text = "\ufeff", rest
	}
	d.text = text
	if len(trimASCII(text)) == 0 {
		return d, nil
	}
	if !json.Valid(text) || !bytes.Equal(d.encode(), b) {
		return document{}, invalid("broadcasting.json inválido")
	}
	return d, d.index()
}

// index anota dónde empieza y acaba cada campo del objeto.
func (d *document) index() error {
	d.members = nil
	decoder := json.NewDecoder(bytes.NewReader(d.text))
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return invalid("broadcasting.json no es un objeto")
	}
	for decoder.More() {
		before := int(decoder.InputOffset())
		token, err := decoder.Token()
		key, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || decoder.Decode(&value) != nil {
			return invalid("broadcasting.json inválido")
		}
		if d.find(key) >= 0 && (key == passwordKey || slices.Contains(portKeys, key)) {
			return invalid("broadcasting.json con un campo repetido")
		}
		end := int(decoder.InputOffset())
		d.members = append(d.members, member{key, before + bytes.IndexByte(d.text[before:], '"'), end - len(value), end})
	}
	return nil
}

func (d *document) find(key string) int {
	return slices.IndexFunc(d.members, func(m member) bool { return m.key == key })
}

func (d *document) raw(key string) []byte {
	if i := d.find(key); i >= 0 {
		return d.text[d.members[i].value:d.members[i].end]
	}
	return nil
}

// set cambia el valor de key o lo añade el primero; value nil lo quita.
func (d *document) set(key string, value []byte) error {
	i := d.find(key)
	switch {
	case i >= 0 && value != nil:
		d.text = slices.Concat(d.text[:d.members[i].value], value, d.text[d.members[i].end:])
	case i >= 0:
		from, to := d.members[i].start, d.members[i].end
		if i+1 < len(d.members) {
			to = d.members[i+1].start
		} else if i > 0 {
			from = d.members[i-1].end
		}
		d.text = slices.Concat(d.text[:from], d.text[to:])
	case value == nil:
		return nil
	default:
		open := bytes.IndexByte(d.text, '{') + 1
		added := slices.Concat([]byte(`"`+key+`":`), value)
		if len(d.members) > 0 {
			// El mismo sangrado que el primer campo.
			indent := d.text[open:d.members[0].start]
			added = slices.Concat(indent, added, []byte(","))
		}
		d.text = slices.Concat(d.text[:open], added, d.text[open:])
	}
	return d.index()
}

func (d *document) encode() []byte {
	text := d.bom + string(d.text)
	if !d.wide {
		return []byte(text)
	}
	var out []byte
	for _, unit := range utf16.Encode([]rune(text)) {
		out = binary.LittleEndian.AppendUint16(out, unit)
	}
	return out
}

// port es el puerto que leería [parseConfig] y la clave donde está; 0 si falta.
func (d *document) port() (string, uint16, error) {
	for _, key := range portKeys {
		if raw := d.raw(key); raw != nil {
			port, err := strconv.ParseUint(string(raw), 10, 16)
			if err != nil {
				return "", 0, invalid("puerto broadcasting ilegible")
			}
			return key, uint16(port), nil
		}
	}
	return portKeys[1], 0, nil
}

// password es la contraseña puesta; vacía si falta.
func (d *document) password() (string, error) {
	raw := d.raw(passwordKey)
	var password string
	if raw != nil && json.Unmarshal(raw, &password) != nil {
		return "", invalid("contraseña broadcasting ilegible")
	}
	return password, nil
}

type loaded struct {
	bytes    []byte // nil: no existe
	document document
	port     uint16
	portKey  string
	password string
}

func load(path string) (loaded, error) {
	var c loaded
	if folder, err := os.Stat(filepath.Dir(path)); err != nil || !folder.IsDir() {
		return c, BlockedError(BlockedNoFolder)
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.portKey = portKeys[1]
		return c, nil
	case err != nil:
		return c, BlockedError(BlockedUnreadable)
	case !files.Ordinary(path, info):
		return c, BlockedError(BlockedLink)
	case info.Mode().Perm()&0o200 == 0:
		return c, BlockedError(BlockedReadOnly)
	case info.Size() > maxConfigBytes:
		return c, BlockedError(BlockedTooLarge)
	}
	if c.bytes, err = files.Read(path, maxConfigBytes); err != nil {
		return c, BlockedError(BlockedUnreadable)
	}
	if c.document, err = parseDocument(c.bytes); err != nil {
		return c, BlockedError(BlockedUnreadable)
	}
	if c.portKey, c.port, err = c.document.port(); err != nil {
		return c, BlockedError(BlockedUnreadable)
	}
	if c.password, err = c.document.password(); err != nil {
		return c, BlockedError(BlockedUnreadable)
	}
	return c, nil
}

func readRecord(path string) (setupRecord, bool) {
	b, err := files.ReadOptional(path+recordSuffix, maxConfigBytes)
	var r setupRecord
	return r, err == nil && b != nil && json.Unmarshal(b, &r) == nil &&
		(r.Copy == "" || filepath.Base(r.Copy) == r.Copy)
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ours: queda al menos uno de los valores que puso Vantare.
func (r setupRecord) ours(c loaded) bool {
	return r.Port && c.port == setupPort || r.Password != "" && digest([]byte(c.password)) == r.Password
}

// Inspect dice cómo está el ajuste sin tocar nada.
func Inspect(path string) Setup {
	c, err := load(path)
	var blocked BlockedError
	if errors.As(err, &blocked) {
		return Setup{State: SetupBlocked, Blocked: string(blocked)}
	}
	if c.port == 0 || c.password == "" {
		return Setup{State: SetupOff, Port: c.port == 0, Password: c.password == ""}
	}
	if r, ok := readRecord(path); ok && r.ours(c) {
		return Setup{State: SetupByVantare}
	}
	return Setup{State: SetupAlready}
}

// saveCopy guarda el original al lado sin pisar una copia anterior.
func saveCopy(path string, original []byte) (string, error) {
	for n := 1; n < 100; n++ {
		name := path + copySuffix
		if n > 1 {
			name += "-" + strconv.Itoa(n)
		}
		file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			// Una copia idéntica ya sirve.
			if previous, err := files.Read(name, maxConfigBytes); err == nil && bytes.Equal(previous, original) {
				return filepath.Base(name), nil
			}
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = file.Write(original)
		if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
			_ = os.Remove(name)
			return "", err
		}
		return filepath.Base(name), nil
	}
	return "", errors.New("demasiadas copias de broadcasting.json")
}

// Enable pone solo lo que falta. Sin nada que poner no escribe.
func Enable(path string) error {
	c, err := load(path)
	if err != nil {
		return err
	}
	if c.port != 0 && c.password != "" {
		return nil
	}
	d := c.document
	if len(trimASCII(d.text)) == 0 {
		// Sin archivo o vacío: como los escribe ACC, en UTF-16 LE.
		d.wide, d.text = true, []byte("{\n    \"commandPassword\": \"\"\n}")
		if err := d.index(); err != nil {
			return err
		}
	}
	var r setupRecord
	if c.password == "" {
		password := rand.Text()[:16]
		if err := d.set(passwordKey, []byte(`"`+password+`"`)); err != nil {
			return err
		}
		r.Password = digest([]byte(password))
	}
	if c.port == 0 {
		if err := d.set(c.portKey, []byte(strconv.Itoa(setupPort))); err != nil {
			return err
		}
		r.Port = true
	}
	out := d.encode()
	r.Written = digest(out)
	if c.bytes != nil {
		if r.Copy, err = saveCopy(path, c.bytes); err != nil {
			return err
		}
	}
	// La anotación va antes: si el guardado se corta, el original sigue igual.
	note, err := json.Marshal(r)
	if err != nil {
		return err
	}
	previous, err := files.ReadOptional(path+recordSuffix, maxConfigBytes)
	if err != nil {
		return err
	}
	if err := files.Save(path+recordSuffix, note, files.Replace, files.DefaultOptions()); err != nil {
		return err
	}
	if err := writeSetup(path, out, c.bytes); err != nil {
		if previous == nil {
			_ = os.Remove(path + recordSuffix)
		} else {
			_ = files.Save(path+recordSuffix, previous, files.Replace, files.DefaultOptions())
		}
		return err
	}
	return nil
}

// Disable quita lo que puso Vantare: si nadie ha tocado el archivo, vuelve el
// original exacto; si no, solo nuestros campos.
func Disable(path string) error {
	r, ok := readRecord(path)
	if !ok {
		return nil
	}
	c, err := load(path)
	if err != nil {
		return err
	}
	var original []byte
	if r.Copy != "" {
		if original, err = files.Read(filepath.Join(filepath.Dir(path), r.Copy), maxConfigBytes); err != nil {
			return BlockedError(BlockedNoCopy)
		}
	}
	switch {
	case c.bytes == nil:
	case digest(c.bytes) == r.Written && r.Copy == "":
		if err := os.Remove(path); err != nil {
			return err
		}
	case digest(c.bytes) == r.Written:
		if err := writeSetup(path, original, c.bytes); err != nil {
			return err
		}
	default:
		var before document
		if r.Copy != "" {
			if before, err = parseDocument(original); err != nil {
				return BlockedError(BlockedNoCopy)
			}
		}
		d := c.document
		if r.Port && c.port == setupPort {
			if err := d.set(c.portKey, before.raw(c.portKey)); err != nil {
				return err
			}
		}
		if r.Password != "" && digest([]byte(c.password)) == r.Password {
			if err := d.set(passwordKey, before.raw(passwordKey)); err != nil {
				return err
			}
		}
		if out := d.encode(); !bytes.Equal(out, c.bytes) {
			if err := writeSetup(path, out, c.bytes); err != nil {
				return err
			}
		}
	}
	return os.Remove(path + recordSuffix)
}
