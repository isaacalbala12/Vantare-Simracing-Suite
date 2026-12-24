package jsonx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
)

// serde_json admite 127 arrays u objetos anidados; el siguiente es un error.
const maxDepth = 127

// Syntax es un JSON bien formado, en UTF-8 y sin medias parejas \u sueltas.
func Syntax(data []byte) bool {
	return json.Valid(data) && utf8.Valid(data) && pairedSurrogates(data)
}

// Validate rechaza lo que serde_json rechaza y encoding/json deja pasar (o
// cambia por U+FFFD): UTF-8 inválido, medias parejas \u sueltas, demasiada
// profundidad y números fuera de rango, también en campos que se ignoran.
func Validate(data []byte) error {
	if !Syntax(data) {
		return errors.New("json: texto no válido")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	for depth := 0; ; {
		token, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			if depth++; depth > maxDepth {
				return errors.New("json: demasiado anidado")
			}
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
	}
}

// pairedSurrogates exige que cada \uD8xx vaya seguido de su \uDCxx. data es JSON
// sintácticamente válido: toda barra invertida inicia un escape completo.
func pairedSurrogates(data []byte) bool {
	high := false // queda una media pareja alta por cerrar
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if data[i] != 'u' {
			continue
		}
		unit, _ := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		isLow := unit >= 0xdc00 && unit <= 0xdfff
		if isLow != high {
			return false
		}
		i += 4
		if high = unit >= 0xd800 && unit <= 0xdbff; high {
			if !bytes.HasPrefix(data[i+1:], []byte(`\u`)) {
				return false
			}
		}
	}
	return true
}
