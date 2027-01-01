package lmu

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

const (
	maxResponseBytes = 4 << 20
	restTTL          = 2 * time.Second
	standingsPath    = "/rest/watch/standings"
	sessionPath      = "/rest/watch/sessionInfo"
	// El mismo punto que lee TinyPedal. No RepairAndRefuel: consultarlo hace
	// parpadear el menú de boxes del juego.
	damagePath = "/rest/garage/UIScreen/DriverHandOffStintEnd"
	repairPath = "/rest/strategy/pitstop-estimate"
	// maxRepairS: una reparación de más de una hora no es un dato.
	maxRepairS = 3600
)

var (
	errEmpty     = errors.New("Empty")
	errTooLarge  = errors.New("TooLarge")
	errMalformed = errors.New("Malformed")
)

type carNumber struct {
	number, vehicle string
	pitStops        optional[uint32]
	energy          optional[float64]
	flag            optional[domain.FlagKindTag]
}

type sessionInfo struct {
	track                            optional[string]
	kind                             kind
	globalYellow, calmWind, dryTrack bool
	unknownYellow                    string // yellowFlagState en un texto sin conocer
	flags                            []domain.Flag
}

type cache struct {
	standings   map[int32]carNumber
	standingsAt time.Duration
	session     *sessionInfo
	sessionAt   time.Duration
	damage      garageDamage
	damageAt    time.Duration
}

// garageDamage es lo que LMU da por perdido (0 = intacto), pasado a integridad.
type garageDamage struct {
	aero       optional[float64]
	suspension optional[[4]float64]
	repairS    optional[float64]
}

func (d garageDamage) ok() bool { return d.aero.ok || d.suspension.ok || d.repairS.ok }

// decodeRepair lee los segundos de reparación; 0 solo si LMU dice 0.
func decodeRepair(body []byte) optional[float64] {
	var doc struct {
		Damage *float64 `json:"damage"`
	}
	if _, err := document(body); err != nil || json.Unmarshal(body, &doc) != nil || doc.Damage == nil {
		return optional[float64]{}
	}
	return when(*doc.Damage, *doc.Damage >= 0 && *doc.Damage <= maxRepairS)
}

// decodeDamage no confunde nunca un hueco con intacto: lo que falta, es null o
// se sale de 0-1 no se publica.
func decodeDamage(body []byte) (garageDamage, error) {
	if _, err := document(body); err != nil {
		return garageDamage{}, err
	}
	var doc struct {
		Wearables struct {
			Body struct {
				Aero *float64 `json:"aero"`
			} `json:"body"`
			Suspension []*float64 `json:"suspension"`
		} `json:"wearables"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return garageDamage{}, errMalformed
	}
	var d garageDamage
	lost := func(v *float64) bool { return v != nil && *v >= 0 && *v <= 1 }
	if aero := doc.Wearables.Body.Aero; lost(aero) {
		d.aero = when(1-*aero, true)
	}
	if wheels := doc.Wearables.Suspension; len(wheels) == 4 {
		var integrity [4]float64
		valid := true
		for i, v := range wheels {
			if valid = valid && lost(v); valid {
				integrity[i] = 1 - *v
			}
		}
		d.suspension = when(integrity, valid)
	}
	return d, nil
}

func (c *cache) acceptStandings(body []byte, at time.Duration) error {
	rows, err := decodeStandings(body)
	if err == nil {
		c.standings, c.standingsAt = rows, at
	}
	return err
}

func (c *cache) acceptSession(body []byte, at time.Duration) error {
	info, err := decodeSession(body)
	if err == nil {
		c.session, c.sessionAt = &info, at
	}
	return err
}

func (c *cache) sessionFor(now, floor time.Duration) (*sessionInfo, bool) {
	if c.session == nil || c.sessionAt < floor {
		return nil, false
	}
	return c.session, current(c.sessionAt, now)
}

func (c *cache) sessionAlive(now, floor time.Duration) *sessionInfo {
	info, _ := c.sessionFor(now, floor)
	if info == nil || info.kind == unknown || now < c.sessionAt || now-c.sessionAt >= stallLimit {
		return nil
	}
	return info
}

func current(start, now time.Duration) bool { return now >= start && now-start <= restTTL }

func hasBody(body []byte) bool {
	return len(bytes.Trim(body, " \t\r\n\v\f")) != 0
}

// document comprueba el cuerpo entero, también lo que se va a ignorar.
func document(body []byte) (cursor, error) {
	switch {
	case len(body) > maxResponseBytes:
		return cursor{}, errTooLarge
	case !hasBody(body):
		return cursor{}, errEmpty
	case !jsonx.Syntax(body):
		return cursor{}, errMalformed
	}
	return cursor{data: body}, nil
}

// restText: ausente y null son lo mismo; cualquier otra cosa es una cadena.
func restText(raw []byte) (optional[string], error) {
	if len(raw) == 0 || string(raw) == "null" {
		return optional[string]{}, nil
	}
	s, ok := jsonString(raw)
	if !ok {
		return optional[string]{}, errMalformed
	}
	return when(strings.TrimSpace(s), true), nil
}

// standingsRow son los campos que se consumen; repetido gana el último.
type standingsRow struct {
	slot, number, vehicle, pitStops, energy, flag []byte
}

func decodeStandings(body []byte) (map[int32]carNumber, error) {
	c, err := document(body)
	if err != nil {
		return nil, err
	}
	switch c.peek() {
	case 'n':
		return nil, errEmpty
	case '[':
	default:
		return nil, errMalformed
	}
	rows := make(map[int32]carNumber, 64)
	seen := make(map[int32]bool, 64)
	var row standingsRow
	member := func(key []byte) {
		value := c.value()
		switch string(key) {
		case "slotID":
			row.slot = value
		case "carNumber":
			row.number = value
		case "vehicleName":
			row.vehicle = value
		case "pitstops":
			row.pitStops = value
		case "veFraction":
			row.energy = value
		case "flag":
			row.flag = value
		}
	}
	c.array(func() {
		row = standingsRow{}
		switch c.peek() {
		case '{':
			c.object(member)
		case 'n':
			c.value()
		default:
			c.value()
			c.bad = true
		}
		c.bad = c.bad || !addRow(rows, seen, row)
	})
	if c.bad {
		return nil, errMalformed
	}
	return rows, nil
}

// addRow: false si la fila invalida el cuerpo.
func addRow(rows map[int32]carNumber, seen map[int32]bool, row standingsRow) bool {
	number, err := restText(row.number)
	if err != nil {
		return false
	}
	vehicle, err := restText(row.vehicle)
	if err != nil {
		return false
	}
	if len(row.slot) == 0 || string(row.slot) == "null" {
		return true
	}
	slot, err := strconv.ParseInt(string(row.slot), 10, 32)
	if err != nil || row.slot[0] == '-' && slot == 0 {
		return false
	}
	if slot < 0 {
		return true
	}
	// Un hueco repetido es ambiguo: ninguno de sus coches recibe nada.
	id := int32(slot)
	if seen[id] {
		delete(rows, id)
		return true
	}
	seen[id] = true
	n := number.value
	if len(n) > 4 || strings.IndexFunc(n, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		n = ""
	}
	stops, stopErr := strconv.ParseUint(string(row.pitStops), 10, 32)
	energy, energyOK := jsonNumber(row.energy)
	details := carNumber{number: n, vehicle: vehicle.value, pitStops: when(uint32(stops), stopErr == nil && stops <= 10000), energy: when(energy, energyOK && energy >= 0 && energy <= 1), flag: restFlag(row.flag)}
	if n != "" || details.pitStops.ok || details.energy.ok || details.flag.ok {
		rows[id] = details
	}
	return true
}

func decodeSession(body []byte) (sessionInfo, error) {
	c, err := document(body)
	if err != nil {
		return sessionInfo{}, err
	}
	var rawSession, rawTrack, yellow, wind, wetness, sectors []byte
	switch c.peek() {
	case 'n':
	case '{':
		c.object(func(key []byte) {
			value := c.value()
			switch string(key) {
			case "session":
				rawSession = value
			case "trackName":
				rawTrack = value
			case "yellowFlagState":
				yellow = value
			case "windSpeed":
				wind = value
			case "averagePathWetness":
				wetness = value
			case "sectorFlag":
				sectors = value
			}
		})
	default:
		return sessionInfo{}, errMalformed
	}
	if c.bad {
		return sessionInfo{}, errMalformed
	}
	session, err := restText(rawSession)
	if err != nil {
		return sessionInfo{}, err
	}
	track, err := restText(rawTrack)
	if err != nil {
		return sessionInfo{}, err
	}
	info := sessionInfo{track: track}
	name := strings.ToUpper(session.value)
	switch {
	case strings.HasPrefix(name, "PRACTICE"):
		info.kind = practice
	case strings.HasPrefix(name, "QUAL"):
		info.kind = qualifying
	case strings.HasPrefix(name, "RACE"):
		info.kind = race
	case strings.HasPrefix(name, "WARMUP"):
		info.kind = warmup
	}
	code, isNumber := jsonNumber(yellow)
	info.globalYellow = isNumber && (code == 2 || code == 3 || code == 4 || code == 5)
	// En texto solo se conoce «NONE» (capturas propias): otro cualquiera no se
	// adivina, se calla y se anota.
	if text, ok := jsonString(yellow); ok && text != "NONE" {
		info.unknownYellow = strings.Clone(text)
	}
	info.calmWind = calm(wind)
	wet, isNumber := jsonNumber(wetness)
	info.dryTrack = isNumber && wet == 0
	info.flags = sectorFlags(sectors)
	return info, nil
}

// calm: los cuatro componentes del viento, presentes y a cero.
func calm(raw []byte) bool {
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	var zero [4]bool
	c := cursor{data: raw}
	c.object(func(key []byte) {
		value, ok := jsonNumber(c.value())
		for i, name := range [...]string{"velocity", "x", "y", "z"} {
			if string(key) == name {
				zero[i] = ok && value == 0
			}
		}
	})
	return zero == [4]bool{true, true, true, true}
}

// sectorFlags lee una lista de exactamente tres sectores.
func sectorFlags(raw []byte) []domain.Flag {
	if len(raw) == 0 || raw[0] != '[' {
		return nil
	}
	var flags []domain.Flag
	sector := 0
	c := cursor{data: raw}
	c.array(func() {
		if flag := restFlag(c.value()); flag.ok && sector < 3 {
			flags = append(flags, domain.Flag{Kind: domain.FlagKind{Tag: flag.value}, Scope: domain.FlagScope{Tag: domain.FlagScopeSector, Sector: uint8(sector)}})
		}
		sector++
	})
	if sector != 3 {
		return nil
	}
	return flags
}

func restFlag(raw []byte) optional[domain.FlagKindTag] {
	s, _ := jsonString(raw)
	switch s {
	case "GREEN":
		return when(domain.FlagKindGreen, true)
	case "YELLOW":
		return when(domain.FlagKindYellow, true)
	case "BLUE":
		return when(domain.FlagKindBlue, true)
	case "WHITE":
		return when(domain.FlagKindWhite, true)
	case "RED":
		return when(domain.FlagKindRed, true)
	case "BLACK":
		return when(domain.FlagKindBlack, true)
	case "CHECKERED":
		return when(domain.FlagKindCheckered, true)
	}
	return optional[domain.FlagKindTag]{}
}
