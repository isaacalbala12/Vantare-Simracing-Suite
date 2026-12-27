// Package pilot es el perfil privado, local y protegido. No concede identidad ni
// derechos. La sincronización con la cuenta está desactivada (#1612).
package pilot

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

// PhotoSide es el lado de la foto guardada.
const PhotoSide = 256

// ISO 3166-1, incluidos los territorios; nunca se infiere del idioma.
const countries = "AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW"

func countryValid(value string) bool {
	return len(value) == 2 && slices.Contains(strings.Split(countries, " "), value)
}

func text(value string, limit int) bool {
	return utf8.RuneCountInString(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl)
}

func indented(value any) ([]byte, error) {
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if e.Encode(value) != nil {
		return nil, services.ErrProtocol
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// normalize: Rust escribe [] y rechaza null.
func normalize(p ipc.PilotProfile) ipc.PilotProfile {
	if p.Simulators == nil {
		p.Simulators = []string{}
	}
	return p
}

// Validate comprueba límites, país y foto.
func Validate(p ipc.PilotProfile) error {
	ok := text(p.PublicName, 64) &&
		utf8.RuneCountInString(p.Description) <= 280 &&
		!strings.ContainsFunc(p.Description, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) &&
		text(p.FavoriteCar, 120) && text(p.FavoriteTeam, 120) &&
		(p.Country == nil || countryValid(*p.Country)) && len(p.Simulators) <= 16
	for i, s := range p.Simulators {
		ok = ok && strings.TrimSpace(s) != "" && text(s, 64) && !slices.Contains(p.Simulators[:i], s)
	}
	if p.Photo != nil {
		ok = ok && p.Photo.Jpeg != "" && len(p.Photo.Jpeg) <= ipc.MaxPhotoBytes*4/3
	}
	document, err := jsonx.Marshal(normalize(p))
	if !ok || err != nil || len(document) > ipc.MaxDocumentBytes {
		return services.ErrProtocol
	}
	if p.Photo == nil {
		return nil
	}
	jpeg, err := base64.StdEncoding.Strict().DecodeString(p.Photo.Jpeg)
	if err != nil || len(jpeg) > ipc.MaxPhotoBytes || !bytes.HasPrefix(jpeg, []byte{0xff, 0xd8, 0xff}) {
		return services.ErrProtocol
	}
	img, err := services.DecodeImage(jpeg, PhotoSide)
	if err != nil || img.Bounds().Dx() != PhotoSide || img.Bounds().Dy() != PhotoSide {
		return services.ErrProtocol
	}
	return nil
}

// El contenido queda inmutable hasta la confirmación; las ediciones posteriores
// van a state. UUID, contenido y pendiente se protegen en un único blob.
type operation struct {
	OpID           string           `json:"op_id"`
	Profile        ipc.PilotProfile `json:"profile"`
	RemoteRevision uint64           `json:"remote_revision"`
}

func newOperation(profile ipc.PilotProfile, remoteRevision uint64) (*operation, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, services.ErrStorage
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	return &operation{id, profile, remoteRevision}, nil
}

type saved struct {
	State     ipc.PilotState `json:"state"`
	Operation *operation     `json:"operation"`
}

// Formato de QA anterior: no permite dar por confirmado un intento incierto.
type previous struct {
	State   ipc.PilotState `json:"state"`
	Attempt *struct {
		Fingerprint    string `json:"fingerprint"`
		RemoteRevision uint64 `json:"remote_revision"`
	} `json:"attempt"`
}

// Local es el perfil de una cuenta (o el anónimo) de este equipo.
type Local struct {
	store     services.Store
	state     ipc.PilotState
	operation *operation
}

// Context es el nombre del almacén; issuer y subject vienen de la cuenta
// restaurada, nunca del formulario.
func Context(issuer, subject string) (string, error) {
	switch {
	case issuer == "" && subject == "":
		return "pilot-v1|local", nil
	case issuer == "" || subject == "":
		return "", services.ErrAuthentication
	}
	scope, err := jsonx.Marshal([]string{issuer, subject})
	if err != nil {
		return "", services.ErrProtocol
	}
	return "pilot-v1|" + services.ContentHash(scope), nil
}

// Open lee el perfil del almacén dado y se queda con él hasta Close.
func Open(store services.Store) (*Local, error) {
	local := &Local{store: store}
	upgrade, err := local.load()
	if err == nil && upgrade && local.state.Pending && local.operation == nil {
		var next *operation
		if next, err = newOperation(local.state.Profile, local.state.RemoteRevision); err == nil {
			err = local.persist(local.state, next)
		}
	}
	if err != nil {
		store.Close()
		return nil, err
	}
	return local, nil
}

func (l *Local) load() (upgrade bool, err error) {
	data, err := l.store.Load("pilot-profile")
	if errors.Is(err, services.ErrNotFound) {
		l.state.Profile = normalize(l.state.Profile)
		return false, nil
	}
	if errors.Is(err, services.ErrCorrupt) || errors.Is(err, services.ErrTooLarge) {
		return false, services.ErrStorage
	}
	if err != nil {
		return false, err
	}
	var current saved
	var old previous
	var legacy ipc.PilotState
	switch {
	case strict.Unmarshal(data, &current) == nil:
		l.state, l.operation = current.State, current.Operation
	case strict.Unmarshal(data, &old) == nil:
		upgrade, l.state = true, old.State
		if a := old.Attempt; a != nil && (!old.State.Pending || a.RemoteRevision != old.State.RemoteRevision ||
			len(a.Fingerprint) != 64 || strings.Trim(a.Fingerprint, "0123456789abcdefABCDEF") != "") {
			return false, services.ErrProtocol
		}
	case strict.Unmarshal(data, &legacy) == nil:
		upgrade, l.state = true, legacy
	default:
		return false, services.ErrStorage
	}
	if err := Validate(l.state.Profile); err != nil {
		return false, err
	}
	if o := l.operation; o != nil {
		if !l.state.Pending || o.RemoteRevision != l.state.RemoteRevision || !license.UUID(o.OpID) {
			return false, services.ErrProtocol
		}
		return upgrade, Validate(o.Profile)
	}
	return upgrade, nil
}

// State es lo que se presenta.
func (l *Local) State() ipc.PilotState { return l.state }

// Close libera el almacén.
func (l *Local) Close() error { return l.store.Close() }

func (l *Local) persist(state ipc.PilotState, next *operation) error {
	if err := l.store.Save("pilot-profile", saved{state, next}); err != nil {
		return err
	}
	l.state, l.operation = state, next
	return nil
}

// Save guarda una edición si la revisión es la esperada.
func (l *Local) Save(profile ipc.PilotProfile, expectedRevision uint64) error {
	profile = normalize(profile)
	if err := Validate(profile); err != nil {
		return err
	}
	// El servidor reserva el JPEG máximo aunque la foto sea pequeña.
	if profile.Photo != nil {
		document := profile
		document.Photo = nil
		text, err := indented(document)
		if err != nil {
			return err
		}
		if len(text)+32780 > ipc.MaxDocumentBytes {
			return services.ErrTooLarge
		}
	}
	if l.state.Revision != expectedRevision || expectedRevision == math.MaxUint64 {
		return services.ErrConflict
	}
	state := l.state
	state.Profile, state.Revision, state.Pending = profile, expectedRevision+1, true
	next := l.operation
	if next == nil {
		var err error
		if next, err = newOperation(profile, state.RemoteRevision); err != nil {
			return err
		}
	}
	return l.persist(state, next)
}
