package diagnostics

// Limpieza local, sin red; también protege colas antiguas.

import (
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CleanPaths elimina perfiles de usuario, correos y tokens.
func CleanPaths(text string) string {
	var profiles []string
	for _, name := range []string{"USERPROFILE", "HOME"} {
		if value, ok := os.LookupEnv(name); ok {
			profiles = append(profiles, value)
		}
	}
	return emails(tokens(removeProfiles(text, profiles)))
}

// asciiLower conserva los índices de UTF-8.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return r
	}, s)
}

func removeProfiles(text string, profiles []string) string {
	text = strings.ReplaceAll(text, `\\`, `\`)
	lower := asciiLower(strings.ReplaceAll(text, `\`, "/"))
	var roots []string
	for _, root := range profiles {
		root = strings.ReplaceAll(strings.ReplaceAll(root, `\\`, `\`), `\`, "/")
		if root = asciiLower(strings.TrimRight(root, "/")); root != "" {
			roots = append(roots, root)
		}
	}
	// match devuelve el final del perfil real en i, o -1.
	match := func(i int) int {
		for _, root := range roots {
			end, ok := i, true
			for _, expected := range root {
				actual, size := utf8.DecodeRuneInString(lower[end:])
				if size == 0 || unicode.ToLower(actual) != unicode.ToLower(expected) {
					ok = false
					break
				}
				end += size
			}
			if ok && (end >= len(lower) || strings.IndexByte(" \t\n\f\r/\"'),;:]", lower[end]) >= 0) {
				return end
			}
		}
		return -1
	}
	var out strings.Builder
	for i := 0; i < len(text); {
		tail := lower[i:]
		end := match(i)
		if end < 0 {
			name := -1
			switch {
			case tail[0] >= 'a' && tail[0] <= 'z' && strings.HasPrefix(tail[1:], ":/users/"):
				name = i + 9
			case strings.HasPrefix(tail, "/home/"):
				name = i + 6
			case strings.HasPrefix(tail, "/users/"):
				name = i + 7
			}
			if name >= 0 {
				stop := len(text)
				if n := strings.IndexAny(text[name:], "\\/\n\r"); n >= 0 {
					stop = name + n
				}
				if stop > name {
					end = stop
				}
			}
		}
		if end >= 0 {
			out.WriteString("<usuario>")
			i = end
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		out.WriteString(text[i : i+size])
		i += size
	}
	return out.String()
}

func tokens(text string) string {
	lower := asciiLower(text)
	var out strings.Builder
	for i := 0; i < len(text); {
		tail := lower[i:]
		jwt := strings.HasPrefix(tail, "eyj")
		bearer := strings.HasPrefix(tail, "bearer") && len(tail) > 6 && (tail[6] == ' ' || tail[6] == '\t')
		start, quote := i, byte(0)
		if bearer {
			start = i + 6
			for start < len(text) && (text[start] == ' ' || text[start] == '\t') {
				start++
			}
			if start < len(text) && (text[start] == '"' || text[start] == '\'') {
				quote, start = text[start], start+1
			}
		}
		if jwt || bearer {
			end := len(text)
			stop := strings.IndexFunc(text[start:], func(r rune) bool {
				if jwt {
					return !(r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)) || strings.ContainsRune("._-=+/", r))
				}
				return unicode.IsSpace(r) || strings.ContainsRune("\"'()[]{}<>,;", r)
			})
			if stop >= 0 {
				end = start + stop
			}
			if end > start {
				if quote != 0 && end < len(text) && text[end] == quote {
					end++
				}
				out.WriteString("<redactado>")
				i = end
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		out.WriteString(text[i : i+size])
		i += size
	}
	return out.String()
}

func alphanumeric(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

func emails(text string) string {
	var out strings.Builder
	from := 0
	for at := 0; at < len(text); at++ {
		if text[at] != '@' || at < from {
			continue
		}
		start := at
		for start > from {
			r, size := utf8.DecodeLastRuneInString(text[:start])
			if !alphanumeric(r) && !strings.ContainsRune(".!#$%&'*+-/=?^_`{|}~", r) {
				break
			}
			start -= size
		}
		start = max(start, from)
		end := len(text)
		if n := strings.IndexFunc(text[at+1:], func(r rune) bool { return !alphanumeric(r) && r != '.' && r != '-' }); n >= 0 {
			end = at + 1 + n
		}
		if start < at && strings.ContainsFunc(text[at+1:end], alphanumeric) {
			out.WriteString(text[from:start])
			out.WriteString("<redactado>")
			from = end
		}
	}
	out.WriteString(text[from:])
	return out.String()
}
