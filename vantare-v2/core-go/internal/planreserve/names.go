package planreserve

import "strings"

// En el Hub el circuito y la clase son texto libre. Casan si son el mismo texto,
// sin mirar mayúsculas, tildes ni signos, o si los dos están en la misma fila.
// Nunca por parecido.
//
// Cada fila es un trazado. El primer nombre es el que escribe LMU
// (docs/strategy-planner/evidence/isa-694-spike/inventario-sesiones.csv, 336
// sesiones reales); detrás van los del calendario del Hub y el corto de uso
// común.
// Lo que podría ser más de un trazado («Silverstone», «Paul Ricard»,
// «Portimao (ELMS)») no está a propósito.
var tracks = index([][]string{
	{"Circuit de Barcelona", "Barcelona"},
	{"Autodromo Nazionale Monza", "Monza"},
	{"Autodromo Enzo e Dino Ferrari", "Imola"},
	{"Fuji Speedway", "Fuji"},
	{"Fuji Speedway Classic", "Fuji (Classic)"},
	{"Circuit of the Americas", "COTA"},
	{"COTA National Circuit", "COTA (National)"},
	{"Autódromo José Carlos Pace", "Interlagos"},
	{"Circuit de Spa-Francorchamps", "Spa", "Spa-Francorchamps"},
	{"Circuit de la Sarthe", "Le Mans", "La Sarthe"},
	{"Algarve International Circuit", "Portimao"},
	{"WeatherTech Raceway Laguna Seca", "Laguna Seca"},
	{"Bahrain International Circuit", "Bahrain"},
	{"Sebring International Raceway", "Sebring"},
	{"Daytona International Speedway Road Course", "Daytona International Speedway"},
	{"Silverstone Grand Prix Circuit - ELMS", "Silverstone (ELMS)"},
})

// LMP2 y LMP2_ELMS no son la misma clase: gastan distinto.
var classRows = [][]string{
	{"Hyper", "Hypercar", "LMH", "LMDh"},
	{"GT3", "LMGT3"},
	{"GTE", "LMGTE"},
	{"LMP2_ELMS", "LMP2 (ELMS)"},
}

var classes = index(classRows)

// ClassLabel es como llama el calendario a la clase que escribe LMU: el segundo
// nombre de su fila. La que no está se queda como viene.
func ClassLabel(name string) string {
	if row, known := classes[plain(name)]; known {
		return classRows[row][1]
	}
	return name
}

func SameTrack(a, b string) bool { return same(tracks, a, b) }
func SameClass(a, b string) bool { return same(classes, a, b) }

func same(rows map[string]int, a, b string) bool {
	a, b = plain(a), plain(b)
	if a == "" || b == "" {
		return false
	}
	row, known := rows[a]
	other, too := rows[b]
	return a == b || known && too && row == other
}

func index(rows [][]string) map[string]int {
	out := map[string]int{}
	for i, names := range rows {
		for _, name := range names {
			out[plain(name)] = i
		}
	}
	return out
}

var accents = strings.NewReplacer("á", "a", "à", "a", "ã", "a", "â", "a", "ä", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ï", "i", "ó", "o", "ò", "o", "õ", "o", "ô", "o", "ö", "o", "ú", "u", "ü", "u", "ç", "c", "ñ", "n")

// plain deja las palabras en minúsculas, sin tildes y separadas por un espacio.
func plain(name string) string {
	words := strings.FieldsFunc(accents.Replace(strings.ToLower(name)), func(r rune) bool {
		return r < '0' || r > '9' && r < 'a' || r > 'z' && r < 0x80
	})
	return strings.Join(words, " ")
}
