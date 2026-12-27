package launcher

import (
	"errors"
	"slices"
	"strings"
)

// Hotkey es un atajo ya validado, con los códigos de Win32.
type Hotkey struct {
	Modifiers  uint32
	VirtualKey uint32
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// ParseHotkey devuelve nil sin error cuando no hay atajo.
func ParseHotkey(raw string) (*Hotkey, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	if len(raw) > 64 {
		return nil, errors.New("atajo demasiado largo")
	}
	parts := strings.Split(lowerASCII(strings.TrimSpace(raw)), "+")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	key, modifiers := parts[len(parts)-1], parts[:len(parts)-1]
	if len(modifiers) == 0 || len(key) != 1 || !(key[0] >= 'a' && key[0] <= 'z' || key[0] >= '0' && key[0] <= '9') {
		return nil, errors.New("atajo: usa modificadores y una letra o numero")
	}
	var flags uint32
	for _, modifier := range modifiers {
		i := slices.Index([]string{"alt", "ctrl", "shift", "win"}, modifier)
		if i < 0 {
			return nil, errors.New("atajo: modificador desconocido")
		}
		flag := uint32(1) << i
		if flags&flag != 0 {
			return nil, errors.New("atajo: modificador repetido")
		}
		flags |= flag
	}
	virtual := strings.ToUpper(key)
	if flags == 2 && strings.Contains("CVXAZYSOPWNQRTFHDEBUILKJ", virtual) || flags == 8 && virtual == "L" {
		return nil, errors.New("atajo reservado por Windows o edicion")
	}
	return &Hotkey{Modifiers: flags, VirtualKey: uint32(virtual[0])}, nil
}

// String es la forma normalizada que se guarda.
func (h Hotkey) String() string {
	var parts []string
	for _, m := range []struct {
		flag uint32
		name string
	}{{2, "ctrl"}, {4, "shift"}, {1, "alt"}, {8, "win"}} {
		if h.Modifiers&m.flag != 0 {
			parts = append(parts, m.name)
		}
	}
	return strings.Join(append(parts, lowerASCII(string(rune(h.VirtualKey)))), "+")
}

// SaveProfile añade o sustituye un perfil: atajo único y un solo perfil al
// iniciar Windows. No cambia el documento si algo falla.
func (d *Document) SaveProfile(profile Profile) error {
	hotkey, err := ParseHotkey(profile.Hotkey)
	if err != nil {
		return err
	}
	profile.Hotkey = ""
	if hotkey != nil {
		for _, other := range d.Profiles {
			if other.ID == profile.ID {
				continue
			}
			if used, err := ParseHotkey(other.Hotkey); err == nil && used != nil && *used == *hotkey {
				return errors.New("atajo asignado a otro perfil")
			}
		}
		profile.Hotkey = hotkey.String()
	}
	if profile.LaunchOnWindowsStartup && len(profile.Steps) == 0 {
		return errors.New("inicio con Windows requiere pasos")
	}
	candidate := *d
	candidate.Profiles = slices.Clone(d.Profiles)
	if profile.LaunchOnWindowsStartup {
		for i := range candidate.Profiles {
			candidate.Profiles[i].LaunchOnWindowsStartup = false
		}
	}
	if i := slices.IndexFunc(candidate.Profiles, func(p Profile) bool { return p.ID == profile.ID }); i >= 0 {
		candidate.Profiles[i] = profile
	} else {
		candidate.Profiles = append(candidate.Profiles, profile)
	}
	if err := candidate.Validate(); err != nil {
		return err
	}
	*d = candidate
	return nil
}

// LmuTrigger dispara al pasar LMU de cerrado a abierto.
type LmuTrigger struct{ seen, open bool }

func (t *LmuTrigger) Observe(enabled, open bool) bool {
	current := enabled && open
	fire := current && t.seen && !t.open
	t.seen, t.open = true, current
	return fire
}
