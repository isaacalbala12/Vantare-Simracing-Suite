package lmu

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/domain"
)

const (
	maxResponseBytes = 4 << 20
	restTTL          = 2 * time.Second
	standingsPath    = "/rest/watch/standings"
	sessionPath      = "/rest/watch/sessionInfo"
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
	flags                            []domain.Flag
}

type cache struct {
	standings   map[int32]carNumber
	standingsAt time.Duration
	session     *sessionInfo
	sessionAt   time.Duration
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

func decodeDocument(body []byte, out any) error {
	switch {
	case len(body) > maxResponseBytes:
		return errTooLarge
	case !hasBody(body):
		return errEmpty
	case !utf8.Valid(body):
		return errMalformed
	}
	// Validate the full document, including the numeric range of ignored fields.
	if err := json.Unmarshal(body, out); err != nil {
		return errMalformed
	}
	return nil
}

func restText(row map[string]any, key string) (optional[string], error) {
	v := row[key]
	if v == nil {
		return optional[string]{}, nil
	}
	s, ok := v.(string)
	if !ok {
		return optional[string]{}, errMalformed
	}
	return when(strings.TrimSpace(s), true), nil
}

func decodeStandings(body []byte) (map[int32]carNumber, error) {
	var raw []map[string]any
	if err := decodeDocument(body, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, errEmpty
	}
	// Use RawMessage on the second pass to preserve JSON integer semantics for
	// slotID and pitstops, including the distinction between 1 and 1.0.
	var integers []struct {
		Slot  json.RawMessage `json:"slotID"`
		Stops json.RawMessage `json:"pitstops"`
	}
	if err := json.Unmarshal(body, &integers); err != nil {
		return nil, errMalformed
	}
	rows := make(map[int32]carNumber)
	seen := make(map[int32]bool)
	for i, row := range raw {
		number, err := restText(row, "carNumber")
		if err != nil {
			return nil, err
		}
		vehicle, err := restText(row, "vehicleName")
		if err != nil {
			return nil, err
		}
		if row["slotID"] == nil {
			continue
		}
		slot, err := strconv.ParseInt(string(integers[i].Slot), 10, 32)
		if err != nil || integers[i].Slot[0] == '-' && slot == 0 {
			return nil, errMalformed
		}
		if slot < 0 {
			continue
		}
		id := int32(slot)
		if seen[id] {
			delete(rows, id)
			continue
		}
		seen[id] = true
		n := number.value
		if len(n) > 4 || strings.IndexFunc(n, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			n = ""
		}
		stops, stopErr := strconv.ParseUint(string(integers[i].Stops), 10, 32)
		energy, energyOK := row["veFraction"].(float64)
		details := carNumber{number: n, vehicle: vehicle.value, pitStops: when(uint32(stops), stopErr == nil && stops <= 10000), energy: when(energy, energyOK && energy >= 0 && energy <= 1), flag: restFlag(row["flag"])}
		if n != "" || details.pitStops.ok || details.energy.ok || details.flag.ok {
			rows[id] = details
		}
	}
	return rows, nil
}

func decodeSession(body []byte) (sessionInfo, error) {
	var row map[string]any
	if err := decodeDocument(body, &row); err != nil {
		return sessionInfo{}, err
	}
	session, err := restText(row, "session")
	if err != nil {
		return sessionInfo{}, err
	}
	track, err := restText(row, "trackName")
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
	code, _ := row["yellowFlagState"].(float64)
	info.globalYellow = code == 2 || code == 3 || code == 4 || code == 5
	if wind, ok := row["windSpeed"].(map[string]any); ok {
		info.calmWind = true
		for _, key := range [...]string{"velocity", "x", "y", "z"} {
			info.calmWind = info.calmWind && wind[key] == float64(0)
		}
	}
	info.dryTrack = row["averagePathWetness"] == float64(0)
	if sectors, ok := row["sectorFlag"].([]any); ok && len(sectors) == 3 {
		for i, value := range sectors {
			if flag := restFlag(value); flag.ok {
				info.flags = append(info.flags, domain.Flag{Kind: domain.FlagKind{Tag: flag.value}, Scope: domain.FlagScope{Tag: domain.FlagScopeSector, Sector: uint8(i)}})
			}
		}
	}
	return info, nil
}

func restFlag(value any) optional[domain.FlagKindTag] {
	s, _ := value.(string)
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
