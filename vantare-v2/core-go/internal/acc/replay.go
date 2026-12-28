package acc

// Replay del formato de vantare-grabar-acc: dos lectores gzip acotados mezclan
// SHM y UDP por t_rel_ns; nunca se extrae ni carga la captura entera.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
)

const (
	maxDatagram    = 65_507
	maxMemberBytes = 512 << 20
	maxManifest    = 64 << 10
)

type event struct {
	at     time.Duration
	kind   int // página, o -1 = datagrama
	bytes  []byte
	stable bool
}

// records lee los registros de un miembro, de uno en uno y con uno adelantado.
type records struct {
	file     *os.File
	reader   io.Reader
	left     int64
	shm      bool
	next     event
	more     bool
	previous time.Duration
}

func openRecords(path, member string, shm bool) (*records, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r, err := seekMember(file, member, shm)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return r, nil
}

func seekMember(file *os.File, member string, shm bool) (*records, error) {
	gz, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	archive := tar.NewReader(gz)
	for {
		h, err := archive.Next()
		if err == io.EOF {
			return nil, invalid("falta " + member)
		}
		if err != nil {
			return nil, err
		}
		if h.Name == member {
			r := &records{file: file, reader: archive, left: h.Size, shm: shm}
			return r, r.advance()
		}
	}
}

func (r *records) read(b []byte) error {
	if int64(len(b)) > r.left {
		return invalid("registro ACC truncado")
	}
	r.left -= int64(len(b))
	_, err := io.ReadFull(r.reader, b)
	return err
}

func (r *records) advance() error {
	r.more = false
	if r.left == 0 {
		return nil
	}
	next := event{kind: -1, stable: true}
	var at uint64
	var size int
	var packet []byte
	if r.shm {
		var h [13]byte
		if err := r.read(h[:]); err != nil {
			return err
		}
		if int(h[0]) >= len(pageSizes) {
			return invalid("kind SHM inválido")
		}
		next.kind, size, at = int(h[0]), pageSizes[h[0]], binary.LittleEndian.Uint64(h[5:])
		if next.kind != pageStatic {
			packet = h[1:5]
		}
	} else {
		var h [12]byte
		if err := r.read(h[:]); err != nil {
			return err
		}
		n := binary.LittleEndian.Uint32(h[:4])
		if n < 1 || n > maxDatagram {
			return invalid("longitud UDP fuera de límite")
		}
		size, at = int(n), binary.LittleEndian.Uint64(h[4:])
	}
	if at > math.MaxInt64 || time.Duration(at) < r.previous {
		return invalid("tiempos de captura desordenados")
	}
	next.at = time.Duration(at)
	r.previous = next.at
	next.bytes = make([]byte, size)
	if err := r.read(next.bytes); err != nil {
		return err
	}
	next.stable = packet == nil || bytes.Equal(next.bytes[:4], packet)
	r.next, r.more = next, true
	return nil
}

// Replay reproduce una captura de ACC.
type Replay struct {
	shm, udp  *records
	t         *translator
	failure   error
	discarded uint64
}

var _ adapter.Adapter = (*Replay)(nil)

// OpenReplay comprueba los SHA-256 de ambos miembros contra manifest.json antes
// de publicar nada.
func OpenReplay(path string) (*Replay, error) {
	if err := verify(path); err != nil {
		return nil, fmt.Errorf("corpus ACC: %w", err)
	}
	shm, err := openRecords(path, "shm.bin", true)
	if err != nil {
		return nil, fmt.Errorf("corpus ACC: %w", err)
	}
	udp, err := openRecords(path, "udp.bin", false)
	if err != nil {
		_ = shm.file.Close()
		return nil, fmt.Errorf("corpus ACC: %w", err)
	}
	return &Replay{shm: shm, udp: udp, t: newTranslator(domain.SourceKindReplay)}, nil
}

func (r *Replay) Close() error {
	if r.shm == nil {
		return nil
	}
	err := errors.Join(r.shm.file.Close(), r.udp.file.Close())
	r.shm, r.udp = nil, nil
	return err
}

// Discarded son las muestras con el packetId de la cabecera distinto del de la
// página: se descartan sin publicar.
func (r *Replay) Discarded() uint64 { return r.discarded }

func (r *Replay) FreshnessDetail(s *domain.Snapshot) string { return freshnessDetail(s) }

// pending es el registro que toca; con empate va primero SHM.
func (r *Replay) pending() *records {
	switch {
	case r.shm == nil || !r.shm.more && !r.udp.more:
		return nil
	case !r.udp.more || r.shm.more && r.shm.next.at <= r.udp.next.at:
		return r.shm
	}
	return r.udp
}

// NextRecordedAt es el instante del siguiente registro.
func (r *Replay) NextRecordedAt() (time.Duration, bool) {
	if p := r.pending(); p != nil && r.failure == nil {
		return p.next.at, true
	}
	return 0, false
}

// NextPoll: agotada o rota la grabación ya no llega nada.
func (r *Replay) NextPoll() (time.Duration, bool) {
	if at, more := r.NextRecordedAt(); more {
		return at, true
	}
	return math.MaxInt64, true
}

func (r *Replay) Poll(now time.Duration) (domain.Observation, bool, error) {
	if r.failure != nil {
		return domain.Observation{}, false, r.failure
	}
	source := r.pending()
	if source == nil || source.next.at > now {
		return domain.Observation{}, false, nil
	}
	e := source.next
	fail := func(err error) (domain.Observation, bool, error) {
		r.failure = adapter.RejectedError("corpus ACC: " + err.Error())
		return domain.Observation{}, false, r.failure
	}
	if err := source.advance(); err != nil {
		return fail(err)
	}
	if !e.stable {
		r.discarded++
		return domain.Observation{}, false, nil
	}
	var changed bool
	var err error
	if e.kind < 0 {
		changed, err = r.t.udp(e.bytes, e.at)
	} else {
		changed, err = r.t.shm(e.kind, e.bytes, e.at)
	}
	if err != nil {
		return fail(err)
	}
	if !changed {
		return domain.Observation{}, false, nil
	}
	// Tiempo grabado, aunque Poll reciba la captura entera de golpe.
	observation, ok := r.t.observe(e.at)
	return observation, ok, nil
}

func verify(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	hashes := map[string]string{}
	var manifest []byte
	archive := tar.NewReader(gz)
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch {
		case h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxMemberBytes:
			return invalid("miembro tar ACC inesperado")
		case (h.Name == "shm.bin" || h.Name == "udp.bin") && hashes[h.Name] == "":
			digest := sha256.New()
			if _, err := io.Copy(digest, archive); err != nil {
				return err
			}
			hashes[h.Name] = hex.EncodeToString(digest.Sum(nil))
		case h.Name == "manifest.json" && manifest == nil && h.Size <= maxManifest:
			if manifest, err = io.ReadAll(archive); err != nil {
				return err
			}
		default:
			return invalid("miembro tar ACC inesperado")
		}
	}
	// Consumir el cierre y el CRC: un final gzip roto no es un final limpio.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return err
	}
	var m struct {
		Schema    string            `json:"schema"`
		SMVersion string            `json:"smVersion"`
		SHA256    map[string]string `json:"sha256"`
	}
	if manifest == nil || json.Unmarshal(manifest, &m) != nil {
		return invalid("falta manifest.json")
	}
	if m.Schema != "vantare.acc-temporal-v1" || m.SMVersion != "1.9" {
		return invalid("esquema de captura ACC desconocido")
	}
	for _, name := range []string{"shm.bin", "udp.bin"} {
		if hashes[name] == "" || m.SHA256[name] != hashes[name] {
			return invalid("SHA-256 de " + name + " no coincide")
		}
	}
	return nil
}
