// Package pilot es el perfil privado de presentación: solo los campos
// editables. No concede identidad ni derechos.
package pilot

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

const (
	nameLimit        = 64
	descriptionLimit = 280
	favoriteLimit    = 120
	simulatorLimit   = 64
	simulatorCount   = 16
	maxPhotoBytes    = 24 * 1024
	maxDocumentBytes = 48 * 1024
)

// ISO 3166-1, con los territorios; nunca se infiere del idioma.
const countries = "AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW"

// Fields son los campos que edita la pantalla.
type Fields struct {
	PublicName   string   `json:"publicName"`
	Description  string   `json:"description"`
	Country      *string  `json:"country" strict:"required"`
	Simulators   []string `json:"simulators"`
	FavoriteCar  string   `json:"favoriteCar"`
	FavoriteTeam string   `json:"favoriteTeam"`
	Photo        *string  `json:"photo" strict:"required"`
}

// View es el perfil cargado.
type View struct {
	Fields   Fields `json:"fields"`
	Revision string `json:"revision"`
	Pending  bool   `json:"pending"`
}

type reply struct {
	Value View `json:"value"`
}

type saveParams struct {
	Fields       Fields `json:"fields"`
	BaseRevision string `json:"baseRevision"`
}

func text(v string, limit int, newlines bool) bool {
	return utf8.RuneCountInString(v) <= limit && !strings.ContainsFunc(v, func(r rune) bool {
		return unicode.IsControl(r) && !(newlines && r == '\n')
	})
}

// valid aplica los campos a profile y comprueba el documento entero.
func valid(profile ipc.PilotProfile) bool {
	if !text(profile.PublicName, nameLimit, false) || !text(profile.Description, descriptionLimit, true) ||
		!text(profile.FavoriteCar, favoriteLimit, false) || !text(profile.FavoriteTeam, favoriteLimit, false) {
		return false
	}
	if c := profile.Country; c != nil && (len(*c) != 2 || !slices.Contains(strings.Fields(countries), *c)) {
		return false
	}
	if len(profile.Simulators) > simulatorCount {
		return false
	}
	for i, s := range profile.Simulators {
		if strings.TrimSpace(s) == "" || !text(s, simulatorLimit, false) || slices.Contains(profile.Simulators[:i], s) {
			return false
		}
	}
	if p := profile.Photo; p != nil && (p.Jpeg == "" || len(p.Jpeg) > maxPhotoBytes*4/3) {
		return false
	}
	raw, err := jsonx.Marshal(profile)
	return err == nil && len(raw) <= maxDocumentBytes
}

func (f Fields) apply(profile *ipc.PilotProfile) {
	profile.PublicName, profile.Description, profile.Country = f.PublicName, f.Description, f.Country
	profile.Simulators, profile.FavoriteCar, profile.FavoriteTeam = f.Simulators, f.FavoriteCar, f.FavoriteTeam
	profile.Photo = nil
	if f.Photo != nil {
		profile.Photo = &ipc.PilotPhoto{Jpeg: *f.Photo}
	}
}

func view(state *ipc.PilotState) View {
	p := &state.Profile
	fields := Fields{p.PublicName, p.Description, p.Country, p.Simulators, p.FavoriteCar, p.FavoriteTeam, nil}
	if fields.Simulators == nil {
		fields.Simulators = []string{}
	}
	if p.Photo != nil {
		fields.Photo = &p.Photo.Jpeg
	}
	return View{fields, strconv.FormatUint(state.Revision, 10), state.Pending}
}

// Module atiende pilot.*.
type Module struct{ state *ipc.PilotState }

func (*Module) Methods() []string { return []string{"pilot.load", "pilot.save"} }
func (*Module) Topics() []string  { return nil }

// Forget olvida el perfil al cambiar de identidad.
func (m *Module) Forget() { m.state = nil }

// save exige el perfil cargado y su revisión; conserva lo que no edita.
func (m *Module) save(p saveParams) (ipc.ServicesCommand, error) {
	if m.state == nil || p.BaseRevision != strconv.FormatUint(m.state.Revision, 10) {
		return ipc.ServicesCommand{}, module.ErrDenied
	}
	profile := m.state.Profile
	p.Fields.apply(&profile)
	if !valid(profile) {
		return ipc.ServicesCommand{}, module.ErrDenied
	}
	return ipc.ServicesCommand{Command: ipc.ServicesCommandPilotSave, Profile: profile, ExpectedRevision: m.state.Revision}, nil
}

// Request implementa [module.Module].
func (m *Module) Request(_ module.Host, _ uint32, method string, data json.RawMessage) (any, error) {
	var params saveParams
	var target any = &struct{}{}
	if method == "pilot.save" {
		target = &params
	}
	if err := module.Decode(data, target, "method"); err != nil {
		return nil, err
	}
	command := ipc.ServicesCommand{Command: ipc.ServicesCommandPilotLoad}
	if method == "pilot.save" {
		var err error
		if command, err = m.save(params); err != nil {
			return nil, err
		}
	}
	return &module.Remote{Command: command, Done: func(_ module.Host, value any, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		answer, ok := value.(ipc.ServicesReply)
		if !ok || answer.Result != ipc.ServicesReplyPilot {
			return nil, module.ErrDenied
		}
		m.state = &answer.State
		return reply{view(m.state)}, nil
	}}, nil
}
