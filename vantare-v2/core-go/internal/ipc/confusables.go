package ipc

// Letras y signos que imitan a los latinos. Se muestran como [U+XXXX]:
//   - siempre, los puntos, barras, guiones y el «;» griego que imitan a los ASCII;
//   - en una palabra con alguna letra latina o de estilo latino, toda letra de un
//     bloque de riesgo: «Stеam», «obs６４»;
//   - en una palabra de un solo alfabeto de riesgo, sus letras de riesgo si el
//     texto tiene latín y ninguna letra propia de ese alfabeto;
//   - en una palabra que mezcla dos alfabetos de riesgo, todas las de riesgo.
// CJK, kana y hangul no son de riesgo, ni el ancho completo junto a ellos en una
// palabra sin letras ASCII.
//
// La ruta del programa se bloquea si no tiene una extensión ASCII alfanumérica,
// si lleva un punto o una barra que imitan a los ASCII, o si Windows la recorta
// (espacio o punto final, «:» fuera de la unidad). El motivo no cambia qué se
// bloquea, solo qué se explica.
//
// Sin tablas Unicode completas: las letras precompuestas se pliegan a su base y
// los acentos combinables cuentan como parte de la palabra.

import (
	"slices"
	"strings"
	"unicode"
)

// Letras de otro alfabeto que se confunden con una latina.
var confusablePairs = []rune{
	0x04C0, 0xA646, 0xA647, 0x051A, 0x051C, 0x04BA, 0x04AF, 0x037F, 0x03F3,
	0x0585, 0x0555, 0x057D, 0x054D, 0x0570, 0x0578, 0x0566, 0x0581,
	0x0430, 0x0435, 0x043E, 0x0440, 0x0441, 0x0445, 0x0443, 0x0456, 0x0458, 0x0455,
	0x0501, 0x051B, 0x051D, 0x04BB, 0x04CF,
	0x0410, 0x0412, 0x0415, 0x041A, 0x041C, 0x041D, 0x041E, 0x0420, 0x0421, 0x0422,
	0x0425, 0x0406, 0x0408, 0x0405, 0x04AE,
	0x03BF, 0x03B1, 0x03BD, 0x03C1, 0x03C5, 0x03B9, 0x03BA, 0x03C7, 0x03F2, 0x03BC,
	0x0391, 0x0392, 0x0395, 0x0396, 0x0397, 0x0399, 0x039A, 0x039C, 0x039D, 0x039F,
	0x03A1, 0x03A4, 0x03A5, 0x03A7, 0x03F9, 0x0131,
}

// Letra precompuesta y su base: «ё» es «е» + «◌̈».
var composedLetters = map[rune]rune{
	0x0400: 0x0415, 0x0401: 0x0415, 0x0450: 0x0435, 0x0451: 0x0435, 0x04D6: 0x0415,
	0x04D7: 0x0435, 0x0407: 0x0406, 0x0457: 0x0456, 0x040C: 0x041A, 0x04D0: 0x0410,
	0x04D1: 0x0430, 0x04D2: 0x0410, 0x04D3: 0x0430, 0x04E6: 0x041E, 0x04E7: 0x043E,
	0x04EE: 0x0423, 0x04EF: 0x0443, 0x04F0: 0x0423, 0x04F1: 0x0443,
	0x0386: 0x0391, 0x0388: 0x0395, 0x0389: 0x0397, 0x038A: 0x0399, 0x038C: 0x039F,
	0x038E: 0x03A5, 0x03AA: 0x0399, 0x03AB: 0x03A5, 0x03AC: 0x03B1, 0x03AF: 0x03B9,
	0x03CA: 0x03B9, 0x0390: 0x03B9, 0x03CC: 0x03BF, 0x03CD: 0x03C5, 0x03CB: 0x03C5,
}

// Letras cuya base no se parece sola, pero sí con el acento («ӱ» ≈ «ü»).
var lookalikeBases = []rune{0x0423, 0x0443}

// Puntos y barras que imitan «.», «\» y «/»: se marcan y bloquean la ruta.
var pathPunctuation = []rune{
	0x2024, 0xFF0E, 0xFE52, 0xA4F8, 0x0701, 0x0702, 0x0660, 0x06F0,
	0x2215, 0x2044, 0x29F5, 0x29F8, 0x29F9, 0x2216, 0xFF0F, 0xFF3C, 0xFE68, 0x2571, 0x2572,
}

// Puntos usados en nombres legítimos (kana, chino, «l·l»): ni se marcan ni
// bloquean; solo explican un bloqueo. U+0323 falta a propósito.
var dotLookalikes = []rune{0x00B7, 0x0387, 0x2027, 0x22C5, 0xFF61, 0x3002, 0x30FB}

// Guiones que imitan «-» y el «;» griego: se marcan siempre.
var otherPunctuation = []rune{0x2010, 0x2011, 0x2012, 0x2212, 0xFE63, 0xFF0D, 0x037E}

type riskScript uint8

const (
	noRisk riskScript = iota
	cyrillic
	greek
	armenian
	cherokee
	lisu
	latinLike
)

func between(c, from, to rune) bool { return c >= from && c <= to }

// scriptOf es el bloque de riesgo: letras que pueden pasar por latinas.
func scriptOf(c rune) riskScript {
	switch {
	case between(c, 0x0400, 0x052F), between(c, 0x1C80, 0x1C8F), between(c, 0xA640, 0xA69F):
		return cyrillic
	case between(c, 0x0370, 0x03FF), between(c, 0x1F00, 0x1FFF):
		return greek
	case between(c, 0x0530, 0x058F):
		return armenian
	case between(c, 0x13A0, 0x13FF), between(c, 0xAB70, 0xABBF):
		return cherokee
	case between(c, 0xA4D0, 0xA4FF):
		return lisu
	case c == 0x0131, between(c, 0x01C0, 0x01C3), between(c, 0x0250, 0x02AF),
		between(c, 0x1D00, 0x1DBF), between(c, 0x2100, 0x218F), isFullWidth(c),
		between(c, 0x1D400, 0x1D7FF):
		return latinLike
	}
	return noRisk
}

// alphabetic es la propiedad Alphabetic que usa Rust.
func alphabetic(c rune) bool {
	return unicode.In(c, unicode.L, unicode.Nl, unicode.Other_Alphabetic, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

func asciiLetter(c rune) bool { return between(c, 'a', 'z') || between(c, 'A', 'Z') }

// isConfusable: está en la lista (o es su forma precompuesta) o es de estilo latino.
func isConfusable(c rune) bool {
	folded, composed := composedLetters[c]
	if !composed {
		folded = c
	}
	if slices.Contains(confusablePairs, folded) || composed && slices.Contains(lookalikeBases, folded) {
		return true
	}
	switch scriptOf(c) {
	case latinLike, lisu, cherokee:
		return true
	}
	return false
}

func isLatin(c rune) bool {
	return asciiLetter(c) || (between(c, 0xC0, 0x24F) || between(c, 0x1E00, 0x1EFF)) && alphabetic(c) && scriptOf(c) == noRisk
}

// ownLetter es una letra propia de otro alfabeto: no latina ni confundible.
func ownLetter(c rune) bool { return alphabetic(c) && !combining(c) && !isLatin(c) && !isConfusable(c) }

func combining(c rune) bool {
	return between(c, 0x0300, 0x036F) || between(c, 0x1AB0, 0x1AFF) || between(c, 0x1DC0, 0x1DFF) ||
		between(c, 0x20D0, 0x20FF) || between(c, 0xFE20, 0xFE2F)
}

// inWord: un acento o un invisible que no es espacio pertenece a la palabra.
func inWord(c rune) bool {
	return alphabetic(c) || unicode.IsNumber(c) || combining(c) || invisible(c) && !unicode.IsSpace(c)
}

// cjk: junto a kana, CJK y hangul el ancho completo es la forma normal.
func cjk(c rune) bool {
	return between(c, 0x1100, 0x11FF) || between(c, 0x3040, 0x30FF) || between(c, 0x3130, 0x318F) ||
		between(c, 0x31F0, 0x31FF) || between(c, 0x3400, 0x4DBF) || between(c, 0x4E00, 0x9FFF) ||
		between(c, 0xAC00, 0xD7AF) || between(c, 0xF900, 0xFAFF) || between(c, 0xFF66, 0xFF9F)
}

func isFullWidth(c rune) bool {
	return between(c, 0xFF10, 0xFF19) || between(c, 0xFF21, 0xFF3A) || between(c, 0xFF41, 0xFF5A)
}

// Letras del turco junto a las que la «ı» sin punto es legítima («Işık»).
func turkish(c rune) bool { return strings.ContainsRune("ŞşĞğÇçİÖöÜü", c) }

// marked dice, por carácter, si imita a uno latino. Los acentos que siguen a uno
// marcado se marcan con él para no montarse en «]».
func marked(chars []rune) []bool {
	marks := make([]bool, len(chars))
	latinText := slices.ContainsFunc(chars, isLatin)
	for start := 0; start < len(chars); start++ {
		if !inWord(chars[start]) {
			continue
		}
		end := start + 1
		for end < len(chars) && inWord(chars[end]) {
			end++
		}
		word := chars[start:end]
		turkishWord := slices.ContainsFunc(word, turkish)
		// Con una letra ASCII la palabra es latina: una kana no esconde «Stｅamー».
		cjkWord := slices.ContainsFunc(word, cjk) && !slices.ContainsFunc(word, asciiLetter)
		risky := func(c rune) bool {
			return scriptOf(c) != noRisk && !(c == 0x131 && turkishWord) && !(isFullWidth(c) && cjkWord)
		}
		var first riskScript
		twoScripts, latin := false, false
		for _, c := range word {
			// Solo las letras deciden: un dígito o un número de estilo latino no.
			letter := risky(c) && alphabetic(c)
			if letter {
				if s := scriptOf(c); first == noRisk {
					first = s
				} else if s != first {
					twoScripts = true
				}
			}
			latin = latin || isLatin(c) || letter && scriptOf(c) == latinLike
		}
		lookalikeWord := first != noRisk && latinText &&
			!slices.ContainsFunc(chars, func(c rune) bool { return ownLetter(c) && scriptOf(c) == first })
		if twoScripts || latin || lookalikeWord {
			for i := start; i < end; i++ {
				marks[i] = risky(chars[i]) || i > start && marks[i-1] && combining(chars[i])
			}
		}
		start = end
	}
	for i, c := range chars {
		marks[i] = marks[i] || slices.Contains(pathPunctuation, c) || slices.Contains(otherPunctuation, c)
	}
	return marks
}

// fileNameStart: tras el último «\» o «/».
func fileNameStart(chars []rune) int {
	for i := len(chars) - 1; i >= 0; i-- {
		if chars[i] == '\\' || chars[i] == '/' {
			return i + 1
		}
	}
	return 0
}

// lacksASCIIExtension: tras el último punto del último segmento no hay
// extensión, o tiene algo que no es ASCII alfanumérico.
func lacksASCIIExtension(chars []rune) bool {
	segment := chars[fileNameStart(chars):]
	for dot := len(segment) - 1; dot >= 0; dot-- {
		if segment[dot] != '.' {
			continue
		}
		ext := segment[dot+1:]
		return len(ext) == 0 || slices.ContainsFunc(ext, func(c rune) bool { return !asciiLetter(c) && !between(c, '0', '9') })
	}
	return true
}

// trimmedByWindows: Windows recorta el final y «:» fuera de la unidad abre un
// flujo del mismo archivo («steam.ехе::$DATA»).
func trimmedByWindows(chars []rune) bool {
	separator := func(c rune) bool { return c == '\\' || c == '/' }
	drive := 0
	if len(chars) >= 4 && separator(chars[0]) && separator(chars[1]) && (chars[2] == '?' || chars[2] == '.') && separator(chars[3]) {
		drive = 4
	}
	if n := len(chars); n > 0 && (chars[n-1] == '.' || unicode.IsSpace(chars[n-1])) {
		return true
	}
	for i, c := range chars {
		if c == ':' && !(i == drive+1 && asciiLetter(chars[drive])) {
			return true
		}
	}
	return false
}

// imitatingName: el nombre tiene una letra marcada, mirado dentro de su ruta o
// él solo: una carpeta en cirílico no convierte «steam.ехе» en un nombre propio.
func imitatingName(chars []rune) bool {
	start := fileNameStart(chars)
	name := chars[start:]
	inPath, alone := marked(chars), marked(name)
	for i, c := range name {
		if alphabetic(c) && (inPath[start+i] || alone[i]) {
			return true
		}
	}
	return false
}

// blockedPath devuelve el motivo del bloqueo, o 0.
func blockedPath(text string) BlockedReason {
	chars := []rune(text)
	sign := slices.ContainsFunc(chars, func(c rune) bool { return slices.Contains(pathPunctuation, c) })
	if !sign && !lacksASCIIExtension(chars) && !trimmedByWindows(chars) {
		return 0
	}
	dot := slices.ContainsFunc(chars, func(c rune) bool { return slices.Contains(dotLookalikes, c) })
	if sign || dot || imitatingName(chars) {
		return BlockedReasonLookalike
	}
	return BlockedReasonUnusualPath
}
