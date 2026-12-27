package report

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

// Límites del servidor para el cuerpo, en caracteres; en bytes manda el campo.
const bodyMax = 1000

// unsaid es lo que la pantalla escribe sola en «qué esperabas».
const unsaid = "No indicado"

// titleOf es el principio de lo escrito, como lo calcula la pantalla.
func titleOf(observed string) string {
	words := strings.FieldsFunc(observed, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' })
	runes := []rune(strings.Join(words, " "))
	return strings.TrimSpace(string(runes[:min(len(runes), 80)]))
}

// sentText es lo que ha escrito el tester, tal cual. Lo que un borrador antiguo
// guardaba en otros campos va detrás, con su nombre. La pantalla lo calcula igual
// (sentText en report-kind.ts).
func sentText(f ipc.ReportFields) (title, body string, err error) {
	title, body = titleOf(f.ObservedText), f.ObservedText
	add := func(name, value string) {
		if strings.TrimSpace(value) != "" {
			body += "\n\n" + name + ": " + value
		}
	}
	if f.ActionText != title {
		add("Qué hiciste", f.ActionText)
	}
	if f.ExpectedText != unsaid {
		add("Qué esperabas", f.ExpectedText)
	}
	context := f.ContextText
	if kindOf(context) != "" {
		_, context, _ = strings.Cut(context, "\n")
	}
	add("Contexto", context)
	if !textFits(title, body) {
		return "", "", services.ErrTooLarge
	}
	return title, body, nil
}

func textFits(title, body string) bool {
	return strings.TrimSpace(title) != "" && utf8.RuneCountInString(title) <= 120 && strings.TrimSpace(body) != "" &&
		utf8.RuneCountInString(body) <= bodyMax && len(body) <= fieldLimits[2]
}
