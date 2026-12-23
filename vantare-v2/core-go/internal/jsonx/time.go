package jsonx

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var errInstant = errors.New("input contains invalid characters")

// ParseRFC3339 acepta lo mismo que chrono::DateTime::parse_from_rfc3339.
func ParseRFC3339(s string) (time.Time, error) {
	if len(s) < 20 || (s[10] != 'T' && s[10] != 't' && s[10] != ' ') {
		return time.Time{}, errInstant
	}
	normal := s[:10] + "T" + s[11:]
	if strings.HasSuffix(normal, "z") {
		normal = normal[:len(normal)-1] + "Z"
	}
	// El huso puede llevar el signo menos de Unicode (U+2212).
	if i := len(normal) - len("−00:00"); strings.HasPrefix(normal[i:], "−") {
		normal = normal[:i] + "-" + normal[i+len("−"):]
	}
	if len(normal) < 20 {
		return time.Time{}, errInstant
	}
	leap := normal[17:19] == "60"
	if leap {
		normal = normal[:17] + "59" + normal[19:]
	}
	t, err := time.Parse(time.RFC3339Nano, normal)
	// time.Parse admite además la hora de una cifra, la coma decimal y husos
	// hasta +24:60.
	if err != nil || normal[12] == ':' || strings.Contains(normal, ",") {
		return time.Time{}, errInstant
	}
	if offset := normal[len(normal)-6:]; !strings.HasSuffix(normal, "Z") && (offset[1:3] > "23" || offset[4:] > "59") {
		return time.Time{}, errInstant
	}
	if leap {
		t = t.Add(time.Second)
	}
	return t, nil
}

const blank = `[\t-\r \x{85}\p{Z}]*`

// relaxed es la gramática de `str::parse` de chrono: el año y los campos admiten
// menos cifras, hay blancos entre ellos y el huso puede ser UTC o ir sin «:».
var relaxed = regexp.MustCompile(strings.ReplaceAll(`^_(\+\d{1,6}|-\d{1,6}|\d{1,4})_-_(\d{1,2})_-_(\d{1,2})[Tt ]`+
	`_(\d{1,2})_:_(\d{1,2})_:_(\d{1,2})(?:\.(\d+))?_(?:[Uu][Tt][Cc]|[Zz]|([+\-−])(\d\d)(?:[:\t-\r \x{85}\p{Z}])*([0-5]\d))_$`, "_", blank))

// ParseDateTime acepta lo mismo que serde al leer un DateTime<Utc> de chrono,
// que es más que RFC 3339. Devuelve UTC.
func ParseDateTime(s string) (time.Time, error) {
	m := relaxed.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, errInstant
	}
	var n [11]int
	for _, i := range []int{1, 2, 3, 4, 5, 6, 9, 10} {
		n[i], _ = strconv.Atoi(m[i]) // vacío con Z o UTC: cero
	}
	year, month, day, hour, minute, second := n[1], time.Month(n[2]), n[3], n[4], n[5], n[6]
	offset := time.Duration(n[9])*time.Hour + time.Duration(n[10])*time.Minute
	nanos, _ := strconv.Atoi((m[7] + "000000000")[:9])
	// Go normaliza lo que se sale de rango; chrono lo rechaza.
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	if date.Month() != month || date.Day() != day || hour > 23 || minute > 59 || second > 60 || offset >= 24*time.Hour {
		return time.Time{}, errInstant
	}
	if m[8] != "" && m[8] != "+" {
		offset = -offset
	}
	return time.Date(year, month, day, hour, minute, second, nanos, time.UTC).Add(-offset), nil
}

// DateTime es un DateTime<Utc> guardado: se escribe como time.Time y se lee como
// lo lee serde.
type DateTime struct{ time.Time }

func (d *DateTime) UnmarshalJSON(data []byte) error {
	var s string
	if string(data) == "null" || json.Unmarshal(data, &s) != nil {
		return errInstant
	}
	at, err := ParseDateTime(s)
	d.Time = at
	return err
}
