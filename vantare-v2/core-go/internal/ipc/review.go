package ipc

// Páginas de revisión de un perfil importado, iguales en el Hub y en el
// residente: su huella es lo que el usuario autoriza.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	AuthorizationMS = 10_000

	reviewWrap     = 76
	reviewBudget   = 26
	reviewMaxPages = 3
	// Lo que cabe en una revisión.
	reviewMaxMessage = 64 << 10
	// Hasta aquí se juzga la ruta de un programa; más larga es «demasiado largo».
	reviewMaxPath = 260

	confusableNotice = "\nAtención: letras o signos que imitan a los normales, marcados así: [U+…]."
)

var (
	ErrReviewUnavailable = errors.New("revisión no disponible")
	ErrReviewTooLong     = errors.New("el perfil no cabe en la revisión")
)

// BlockedReason dice por qué se bloquea; el Hub tiene una frase para cada uno.
type BlockedReason uint8

const (
	// BlockedReasonLookalike: un punto o una barra que imitan, o una letra
	// imitada en el nombre del archivo.
	BlockedReasonLookalike BlockedReason = iota + 1
	// BlockedReasonUnusualPath: la ruta no tiene la forma de un programa normal.
	BlockedReasonUnusualPath
)

// ReviewBlocked: la ruta de un programa no es de fiar y no se ofrece «Confiar».
type ReviewBlocked struct{ Reason BlockedReason }

func (ReviewBlocked) Error() string { return "la ruta de un programa no es de fiar" }

type reviewProfile struct {
	Name           string          `json:"name" required:"true"`
	Startup        bool            `json:"startup" required:"true"`
	Hotkey         string          `json:"hotkey" required:"true"`
	FirstDelay     uint32          `json:"firstDelay" required:"true"`
	Retries        uint8           `json:"retries" required:"true"`
	AlreadyRunning json.RawMessage `json:"alreadyRunning"`
	Steps          []reviewStep    `json:"steps" required:"true"`
}

type reviewStep struct {
	App   string   `json:"app" required:"true"`
	Path  string   `json:"path" required:"true"`
	Args  []string `json:"args" required:"true"`
	Steam bool     `json:"steam" required:"true"`
	Delay uint32   `json:"delay" required:"true"`
}

func (s *reviewStep) UnmarshalJSON(data []byte) error {
	type wire reviewStep
	return decodeObject(data, (*wire)(s), true)
}

func parseReview(message string) *reviewProfile {
	data := []byte(message)
	if !utf8.ValidString(message) || loneSurrogate(data) {
		return nil
	}
	var profile reviewProfile
	if decodeObject(data, &profile, true) != nil {
		return nil
	}
	if len(profile.AlreadyRunning) > 0 && validateEventJSON(profile.AlreadyRunning) != nil {
		return nil
	}
	return &profile
}

// ReviewPages devuelve las páginas a revisar. Si algún paso está bloqueado
// decide el primero de ellos, haya lo que haya delante; por eso se juzga también
// un mensaje que no cabe en la revisión, hasta lo que cabe en el estado.
func ReviewPages(message string) ([]string, error) {
	var profile *reviewProfile
	if len(message) <= MaxStatusBytes {
		profile = parseReview(message)
	}
	if profile != nil {
		for _, step := range profile.Steps {
			if n := utf8.RuneCountInString(step.Path); n == 0 || n > reviewMaxPath {
				continue
			}
			if reason := blockedPath(step.Path); reason != 0 {
				return nil, ReviewBlocked{reason}
			}
		}
	}
	if len(message) > reviewMaxMessage {
		return nil, ErrReviewTooLong
	}
	if profile == nil {
		return nil, ErrReviewUnavailable
	}
	notice := ""
	if raw := profile.AlreadyRunning; len(raw) > 0 && string(raw) != "null" {
		var policy string
		if json.Unmarshal(raw, &policy) != nil {
			return nil, ErrReviewUnavailable
		}
		switch policy {
		case "restart":
			notice = "Si ya está abierta: la reinicia si la abrió Vantare"
		case "reuse":
			notice = "Si ya está abierta: la usa"
		case "ask":
			notice = "Si ya está abierta: te pregunta"
		default:
			return nil, ErrReviewUnavailable
		}
	}
	for _, step := range profile.Steps {
		if utf8.RuneCountInString(step.Path) > reviewMaxPath ||
			slices.ContainsFunc(step.Args, func(arg string) bool { return utf8.RuneCountInString(arg) > 200 }) {
			return nil, ErrReviewTooLong
		}
		if step.Path == "" {
			return nil, ErrReviewUnavailable
		}
	}
	header := profile.header()
	if len(profile.Steps) == 0 {
		return []string{"Este perfil importado no tiene pasos\n" + header +
			"\n\nNo hay ninguna aplicación que revisar ni que lanzar. Pulsa «Cancelar» para cancelar el lanzamiento."}, nil
	}
	last := profile.footer()
	const next = "\nSigue en la parte siguiente."
	// Los mensajes anteriores conservan sus páginas y su huella. En los nuevos
	// se reserva también la línea en blanco entre la cabecera y los pasos.
	overhead := pageLines(header) + 1
	if notice != "" {
		overhead++
	}
	available := max(0, reviewBudget-overhead-max(pageLines(last), pageLines(next)))
	var pages [][]string
	var page []string
	used := 0
	for i, step := range profile.Steps {
		block := step.format(i+1, notice)
		needed := pageLines(block)
		if needed > available {
			return nil, ErrReviewTooLong
		}
		if used+needed > available {
			pages = append(pages, page)
			if len(pages) >= reviewMaxPages {
				return nil, ErrReviewTooLong
			}
			page, used = nil, 0
		}
		page = append(page, block)
		used += needed
	}
	pages = append(pages, page)
	noun := "el paso"
	if total := len(profile.Steps); total != 1 {
		noun = fmt.Sprintf("los %d pasos", total)
	}
	out := make([]string, len(pages))
	for i, blocks := range pages {
		part, footer := "", next
		if len(pages) > 1 {
			part = fmt.Sprintf(" (parte %d de %d)", i+1, len(pages))
		}
		if i+1 == len(pages) {
			footer = last
		}
		out[i] = fmt.Sprintf("Revisa %s de este perfil importado%s\n%s\n\n%s\n%s",
			noun, part, header, strings.Join(blocks, "\n"), footer)
	}
	return out, nil
}

// FramePages delimita las cadenas exactas mostradas antes de calcular su huella.
func FramePages(pages []string) []byte {
	out := binary.BigEndian.AppendUint64(nil, uint64(len(pages)))
	for _, page := range pages {
		out = binary.BigEndian.AppendUint64(out, uint64(len(page)))
		out = append(out, page...)
	}
	return out
}

// CanTrust: solo las páginas que listan programas ofrecen confiar.
func CanTrust(pages []string) bool { return len(pages) > 0 && strings.HasPrefix(pages[0], "Revisa ") }

func AuthorizationCurrent(issuedMS, nowMS uint64) bool {
	return nowMS >= issuedMS && nowMS-issuedMS <= AuthorizationMS
}

func invisible(c rune) bool {
	switch {
	case c <= 0x1f, c >= 0x7f && c <= 0xa0, c == 0xad, c == 0x34f, c == 0x61c,
		c >= 0x115f && c <= 0x1160, c >= 0x180b && c <= 0x180e,
		c >= 0x2000 && c <= 0x200f, c >= 0x2028 && c <= 0x202f, c >= 0x205f && c <= 0x2069,
		c == 0x2800, c == 0x3000, c == 0x3164, c >= 0xfe00 && c <= 0xfe0f, c == 0xfeff,
		c == 0xffa0, c >= 0xfff9 && c <= 0xfffb, c >= 0xe0000 && c <= 0xe007f:
		return true
	}
	return false
}

// shown es lo que se muestra de cada carácter: él mismo, o [U+XXXX] si es
// invisible o imita a uno latino.
func shown(text string) []string {
	chars := []rune(text)
	marks := marked(chars)
	parts := make([]string, len(chars))
	for i, c := range chars {
		if marks[i] || invisible(c) {
			parts[i] = fmt.Sprintf("[U+%04X]", c)
		} else {
			parts[i] = string(c)
		}
	}
	return parts
}

func visible(text string) string { return strings.Join(shown(text), "") }

// label recorta sin partir un [U+XXXX].
func label(text string, limit int) string {
	parts := shown(text)
	whole := strings.Join(parts, "")
	if utf8.RuneCountInString(whole) <= limit {
		return whole
	}
	var out strings.Builder
	used := 0
	for _, part := range parts {
		width := utf8.RuneCountInString(part)
		if used+width > limit-1 {
			break
		}
		out.WriteString(part)
		used += width
	}
	return out.String() + "…"
}

func pageLines(text string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		n += max(1, (utf8.RuneCountInString(line)+reviewWrap-1)/reviewWrap)
	}
	return n
}

func (s *reviewStep) format(number int, notice string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%d. %s", number, label(s.App, 40))
	if s.Steam {
		out.WriteString(" (se abre con Steam)")
	}
	if s.Delay > 0 {
		fmt.Fprintf(&out, " · espera %d s", s.Delay)
	}
	out.WriteString("\n   Programa: " + visible(s.Path))
	args := make([]string, len(s.Args))
	for i, arg := range s.Args {
		arg = visible(arg)
		if arg == "" || strings.ContainsFunc(arg, func(c rune) bool { return unicode.IsSpace(c) || c == '"' }) {
			arg = `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
		}
		args[i] = arg
	}
	single := "   Argumentos: " + strings.Join(args, " ")
	switch {
	case len(args) == 0:
		out.WriteString("\n   Sin argumentos")
	case utf8.RuneCountInString(single) <= reviewWrap:
		out.WriteString("\n" + single)
	default:
		fmt.Fprintf(&out, "\n   Argumentos (%d):", len(args))
		line := ""
		for _, arg := range args {
			if line != "" && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(arg) > reviewWrap-5 {
				out.WriteString("\n     " + line)
				line = ""
			}
			if line != "" {
				line += " "
			}
			line += arg
		}
		out.WriteString("\n     " + line)
	}
	if notice != "" {
		out.WriteString("\n   " + notice)
	}
	return out.String()
}

func (p *reviewProfile) header() string {
	header := "Perfil: «" + label(p.Name, 60) +
		"»\nOrigen: importado. Vantare no sabe quién lo creó y no puede comprobar que sea fiable."
	texts := []string{p.Name, p.Hotkey}
	for _, step := range p.Steps {
		texts = append(append(texts, step.App, step.Path), step.Args...)
	}
	if slices.ContainsFunc(texts, func(t string) bool { return strings.ContainsFunc(t, invisible) }) {
		header += "\nAtención: contiene caracteres invisibles; aquí se muestran como [U+…]."
	}
	if slices.ContainsFunc(texts, func(t string) bool { return slices.Contains(marked([]rune(t)), true) }) {
		header += confusableNotice
	}
	return header
}

func (p *reviewProfile) footer() string {
	startup, hotkey := "no se abre solo", "ninguno"
	if p.Startup {
		startup = "se abre solo"
	}
	if p.Hotkey != "" {
		hotkey = visible(p.Hotkey)
	}
	options := "Al iniciar Windows: " + startup + " · Atajo: " + hotkey
	if p.FirstDelay != 0 {
		options += fmt.Sprintf(" · Espera %d s antes del primer paso", p.FirstDelay)
	}
	if p.Retries != 0 {
		unit := "veces"
		if p.Retries == 1 {
			unit = "vez"
		}
		options += fmt.Sprintf(" · Si falla, lo reintenta hasta %d %s", p.Retries, unit)
	}
	return "\n" + options + "\n\nPulsa «Confiar y lanzar» solo si reconoces todos los programas. Vantare recordará exactamente este contenido y volverá a preguntar si cambia algo."
}
