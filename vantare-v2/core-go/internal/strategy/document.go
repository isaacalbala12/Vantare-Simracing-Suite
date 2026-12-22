package strategy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/jsonx"
)

const (
	MaxBytes             = 12 * 1024 * 1024
	SchemaVersionV2      = "2.0.0"
	SchemaVersionV2Rules = "2.1.0"
	// SchemaVersionV2Plan añade `acceptedPlan` a una variante. El documento solo
	// sube al aceptar el primer plan; un lector anterior lo rechaza.
	SchemaVersionV2Plan = "2.2.0"
)

var editorProvenance = map[string]any{"kind": "manual", "sourceId": "native:strategy-editor"}

const editorBasis = "entrada explícita del usuario"

// Document es un documento V2 que conserva sus bytes: una edición solo toca el
// campo que cambia. Es un valor: copiarlo da un documento independiente.
type Document struct {
	bytes []byte
	value any
}

// ParseDocument valida el documento entero y conserva sus bytes.
func ParseDocument(data []byte) (Document, error) {
	if len(data) > MaxBytes {
		return Document{}, errors.New("documento Strategy supera 12 MiB")
	}
	value, err := ParseValue(data)
	if err != nil {
		return Document{}, fmt.Errorf("JSON Strategy: %w", err)
	}
	if err := ValidateDocument(value); err != nil {
		return Document{}, err
	}
	return Document{bytes: bytes.Clone(data), value: value}, nil
}

// EmptyDocument es un documento sin eventos.
func EmptyDocument(at string) (Document, error) {
	data, err := jsonx.Marshal(map[string]any{
		"contractVersion": "strategy.v2", "schemaVersion": SchemaVersionV2Rules,
		"generatedAt": at, "events": []any{},
	})
	if err != nil {
		return Document{}, err
	}
	return ParseDocument(data)
}

// Bytes y Value son de solo lectura.
func (d *Document) Bytes() []byte { return d.bytes }
func (d *Document) Value() any    { return d.value }
func (d *Document) SchemaVersion() string {
	return str(get(d.value, "schemaVersion"))
}

// Pointer lee un JSON pointer (RFC 6901).
func (d *Document) Pointer(pointer string) (any, bool) {
	v := d.value
	if pointer == "" {
		return v, true
	}
	if pointer[0] != '/' {
		return nil, false
	}
	for _, part := range pointerParts(pointer[1:]) {
		switch t := v.(type) {
		case map[string]any:
			inner, ok := t[part]
			if !ok {
				return nil, false
			}
			v = inner
		case []any:
			i, ok := arrayIndex(part)
			if !ok || i >= len(t) {
				return nil, false
			}
			v = t[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func arrayIndex(s string) (int, bool) {
	if s == "" || len(s) > 9 || s[0] == '+' || (s[0] == '0' && len(s) > 1) {
		return 0, false
	}
	n := 0
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func unescapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

func pointerParts(s string) []string {
	parts := strings.Split(s, "/")
	for i := range parts {
		parts[i] = unescapePointer(parts[i])
	}
	return parts
}

func encodeValue(v any) ([]byte, error) { return jsonx.Marshal(normalize(v)) }

func (d *Document) commit(data []byte) error {
	next, err := ParseDocument(data)
	if err != nil {
		return err
	}
	*d = next
	return nil
}

func (d *Document) splice(start, end int, insert []byte) error {
	data := make([]byte, 0, len(d.bytes)+len(insert))
	data = append(data, d.bytes[:start]...)
	data = append(data, insert...)
	return d.commit(append(data, d.bytes[end:]...))
}

// Set sustituye el valor de un JSON pointer existente.
func (d *Document) Set(pointer string, value any) error {
	rest, ok := strings.CutPrefix(pointer, "/")
	if !ok {
		return errors.New("se requiere JSON pointer")
	}
	start, end, err := locate(d.bytes, 0, len(d.bytes), pointerParts(rest))
	if err != nil {
		return err
	}
	encoded, err := encodeValue(value)
	if err != nil {
		return err
	}
	return d.splice(start, end, encoded)
}

// EditSourced cambia un valor y lo marca como escrito por el usuario.
func (d *Document) EditSourced(pointer string, value any) error {
	next := *d
	if err := next.Set(pointer+"/value", value); err != nil {
		return err
	}
	if err := next.Set(pointer+"/evidence/provenance", editorProvenance); err != nil {
		return err
	}
	if err := next.Set(pointer+"/evidence/confidence", map[string]any{"level": "high", "basis": editorBasis}); err != nil {
		return err
	}
	*d = next
	return nil
}

// AppendEvent añade un evento al final sin reescribir los demás.
func (d *Document) AppendEvent(event any) error {
	if get(d.value, "events") == nil {
		return d.Set("/events", []any{event})
	}
	_, end, err := locate(d.bytes, 0, len(d.bytes), []string{"events"})
	if err != nil {
		return err
	}
	insert, err := encodeValue(event)
	if err != nil {
		return err
	}
	if len(arr(get(d.value, "events"))) > 0 {
		insert = append([]byte{','}, insert...)
	}
	return d.splice(end-1, end-1, insert)
}

// Remove quita un miembro (o un elemento) y su coma; el resto de bytes queda.
// Una clave repetida desaparece en todas sus copias.
func (d *Document) Remove(pointer string) error {
	slash := strings.LastIndexByte(pointer, '/')
	if slash < 0 {
		return errors.New("se requiere JSON pointer")
	}
	var parts []string
	if slash > 0 {
		parts = pointerParts(pointer[1:slash])
	}
	key := unescapePointer(pointer[slash+1:])
	data := bytes.Clone(d.bytes)
	removed := false
	for {
		next, isObject, found, err := removeLast(data, parts, key)
		if err != nil {
			return err
		}
		if !found {
			break
		}
		data, removed = next, true
		// Un elemento de lista es una posición: tras quitarlo, el siguiente
		// ocupa su índice, así que solo un objeto se vuelve a preguntar.
		if !isObject {
			break
		}
	}
	if !removed {
		return fmt.Errorf("campo no encontrado: %s", key)
	}
	return d.commit(data)
}

// Put pone una propiedad opcional sin reescribir las existentes.
func (d *Document) Put(pointer string, value any) error {
	if _, ok := d.Pointer(pointer); ok {
		return d.Set(pointer, value)
	}
	slash := strings.LastIndexByte(pointer, '/')
	if slash < 0 {
		return errors.New("se requiere JSON pointer")
	}
	parentValue, _ := d.Pointer(pointer[:slash])
	parent, ok := parentValue.(map[string]any)
	if !ok {
		return errors.New("objeto padre ausente")
	}
	var parts []string
	if slash > 0 {
		parts = pointerParts(pointer[1:slash])
	}
	_, end, err := locate(d.bytes, 0, len(d.bytes), parts)
	if err != nil {
		return err
	}
	insert, err := encodeValue(unescapePointer(pointer[slash+1:]))
	if err != nil {
		return err
	}
	encoded, err := encodeValue(value)
	if err != nil {
		return err
	}
	insert = append(append(insert, ':'), encoded...)
	if len(parent) > 0 {
		insert = append([]byte{','}, insert...)
	}
	return d.splice(end-1, end-1, insert)
}

// Manual envuelve un valor escrito por el usuario con su evidencia.
func Manual(value any) map[string]any {
	return map[string]any{
		"evidence": map[string]any{
			"provenance": maps.Clone(editorProvenance),
			"confidence": map[string]any{"level": "high", "basis": editorBasis},
		},
		"value": normalize(value),
	}
}

// NewEvent es un evento manual con una variante vacía.
func NewEvent(id, name string, duration uint32, tank, pit float64) map[string]any {
	return map[string]any{
		"id": id, "name": Manual(name), "source": Manual("custom"),
		"track": Manual(""), "cls": Manual(""), "durationMin": Manual(duration),
		"startAt": Manual(nil), "tankLiters": Manual(F64(tank)), "pitLossSeconds": Manual(F64(pit)),
		"drivers": []any{map[string]any{"id": "driver-1", "order": int64(0)}}, "availability": map[string]any{}, "fillMode": Manual("manual"),
		"tyreInventory": map[string]any{"sets": []any{}},
		"strategies": []any{map[string]any{"id": "variant-1", "name": Manual("Base"),
			"note": Manual(""), "mode": Manual("dry"), "state": Manual("draft"), "order": []any{"driver-1"}}},
	}
}

// El documento ya se ha leído entero: esto solo localiza tramos de bytes.
func skipSpace(data []byte, pos int) int {
	for pos < len(data) && strings.IndexByte(" \t\n\r\f", data[pos]) >= 0 {
		pos++
	}
	return pos
}

func tokenEnd(data []byte, start int) (int, error) {
	pos, depth, quoted := start, 0, false
	for pos < len(data) {
		c := data[pos]
		if quoted {
			if c == '\\' {
				pos += 2
				continue
			}
			if c == '"' {
				quoted = false
				if depth == 0 {
					return pos + 1, nil
				}
			}
		} else {
			switch c {
			case '"':
				quoted = true
			case '{', '[':
				depth++
			case '}', ']':
				if depth == 0 {
					return pos, nil
				}
				depth--
				if depth == 0 {
					return pos + 1, nil
				}
			case ',', ' ', '\t', '\n', '\r', '\f':
				if depth == 0 {
					return pos, nil
				}
			}
		}
		pos++
	}
	if !quoted && depth == 0 {
		return pos, nil
	}
	return 0, errors.New("token JSON incompleto")
}

type member struct {
	name                   string
	start, valueStart, end int
}

// members recorre el contenedor que empieza en start y acaba en end.
func members(data []byte, start, end int, each func(member)) error {
	isObject := data[start] == '{'
	pos := skipSpace(data, start+1)
	for index := 0; pos < end-1; index++ {
		m := member{start: pos}
		if isObject {
			keyEnd, err := tokenEnd(data, pos)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data[pos:keyEnd], &m.name); err != nil {
				return err
			}
			pos = skipSpace(data, keyEnd) + 1 // los dos puntos
		} else {
			m.name = fmt.Sprint(index)
		}
		pos = skipSpace(data, pos)
		valueEnd, err := tokenEnd(data, pos)
		if err != nil {
			return err
		}
		m.valueStart, m.end = pos, valueEnd
		each(m)
		pos = skipSpace(data, valueEnd)
		if pos < len(data) && data[pos] == ',' {
			pos = skipSpace(data, pos+1)
		}
	}
	return nil
}

func locate(data []byte, from, to int, parts []string) (int, int, error) {
	start := skipSpace(data[:to], from)
	end, err := tokenEnd(data, start)
	if err != nil || len(parts) == 0 {
		return start, end, err
	}
	if start >= len(data) || (data[start] != '{' && data[start] != '[') {
		return 0, 0, errors.New("ruta no es contenedor")
	}
	foundStart, foundEnd := -1, 0
	if err := members(data, start, end, func(m member) {
		if m.name == parts[0] {
			foundStart, foundEnd = m.valueStart, m.end
		}
	}); err != nil {
		return 0, 0, err
	}
	if foundStart < 0 {
		return 0, 0, fmt.Errorf("campo no encontrado: %s", parts[0])
	}
	return locate(data, foundStart, foundEnd, parts[1:])
}

// removeLast quita el último miembro `key` del contenedor `parts`.
func removeLast(data []byte, parts []string, key string) (out []byte, isObject, found bool, err error) {
	start, end, err := locate(data, 0, len(data), parts)
	if err != nil || (data[start] != '{' && data[start] != '[') {
		return data, false, false, nil
	}
	var all []member
	if err := members(data, start, end, func(m member) { all = append(all, m) }); err != nil {
		return data, false, false, err
	}
	at := -1
	for i, m := range all {
		if m.name == key {
			at = i
		}
	}
	if at < 0 {
		return data, false, false, nil
	}
	// Se lleva la coma de después, o la de antes si era el último.
	from, to := all[at].start, all[at].end
	if at+1 < len(all) {
		to = all[at+1].start
	} else if at > 0 {
		from = all[at-1].end
	}
	return slices.Delete(data, from, to), data[start] == '{', true, nil
}

func check(ok bool, field string) error {
	if ok {
		return nil
	}
	return errors.New("campo inválido: " + field)
}

func nonempty(v any) bool { return strings.TrimSpace(str(v)) != "" }

func timestamp(v any) (time.Time, error) {
	t, err := parseRFC3339(str(v))
	if err != nil {
		return t, fmt.Errorf("timestamp: %w", err)
	}
	// El cero de time.Time de Go es 0001-01-01T00:00:00Z, con cualquier zona.
	return t, check(t.Unix() != -62_135_596_800 || t.Nanosecond() != 0, "timestamp cero")
}

var provenanceKinds = []string{"unknown", "observed", "corrected", "manual", "derived", "estimated", "range", "reference", "legacy_synthetic_default"}

func documentProvenance(v any) error {
	kind := str(get(v, "kind"))
	if err := check(slices.Contains(provenanceKinds, kind), "provenance.kind"); err != nil {
		return err
	}
	if kind == "unknown" {
		return check(!nonempty(get(v, "sourceId")) && get(v, "observedAt") == nil, "unknown provenance")
	}
	if err := check(nonempty(get(v, "sourceId")), "provenance.sourceId"); err != nil {
		return err
	}
	if at := get(v, "observedAt"); at != nil {
		_, err := timestamp(at)
		return err
	}
	return nil
}

func evidence(v any) error {
	if err := documentProvenance(get(v, "provenance")); err != nil {
		return err
	}
	level := str(get(v, "confidence", "level"))
	if err := check(slices.Contains([]string{"unknown", "low", "medium", "high"}, level), "confidence.level"); err != nil {
		return err
	}
	return check(nonempty(get(v, "confidence", "basis")) == (level != "unknown"), "confidence.basis")
}

func sourced(v any) error {
	if err := check(isObject(v) && has(v, "value"), "sourced.value"); err != nil {
		return err
	}
	return evidence(get(v, "evidence"))
}

func requireNumber(v any, minimum float64, positive bool) (float64, error) {
	n, ok := asF64(v)
	if !ok {
		return 0, errors.New("valor numérico requerido")
	}
	return n, check(finite(n) && n >= minimum && (!positive || n > 0), "número fuera de rango")
}

func uniqueIDs(values []any, field string) (map[string]bool, error) {
	seen := map[string]bool{}
	for _, v := range values {
		if err := check(nonempty(get(v, field)), field); err != nil {
			return nil, err
		}
		id := str(get(v, field))
		if err := check(!seen[id], "identificador duplicado"); err != nil {
			return nil, err
		}
		seen[id] = true
	}
	return seen, nil
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

// ValidateDocument comprueba un documento V2 ya leído.
func ValidateDocument(doc any) error {
	if err := check(str(get(doc, "contractVersion")) == "strategy.v2", "contractVersion"); err != nil {
		return err
	}
	schema := str(get(doc, "schemaVersion"))
	if err := check(slices.Contains([]string{SchemaVersionV2, SchemaVersionV2Rules, SchemaVersionV2Plan}, schema), "schemaVersion"); err != nil {
		return err
	}
	if _, err := timestamp(get(doc, "generatedAt")); err != nil {
		return err
	}
	events := get(doc, "events")
	if err := check(events == nil || arr(events) != nil, "events"); err != nil {
		return err
	}
	ids, err := uniqueIDs(arr(events), "id")
	if err != nil {
		return err
	}
	for _, event := range arr(events) {
		if err := validateEvent(event, schema); err != nil {
			return err
		}
	}
	if active := get(doc, "activeEventId"); active != nil {
		if err := check(ids[str(active)], "activeEventId"); err != nil {
			return err
		}
	}
	if meta := get(doc, "migrationMeta"); meta != nil {
		if err := validateMigration(meta); err != nil {
			return err
		}
	}
	for _, archive := range arr(get(doc, "migrationArchives")) {
		if err := check(nonempty(get(archive, "journalId")), "archive.journalId"); err != nil {
			return err
		}
		if _, err := timestamp(get(archive, "archivedAt")); err != nil {
			return err
		}
		archivedSchema, ok := get(archive, "schemaVersion").(string)
		if !ok {
			archivedSchema = SchemaVersionV2
		}
		if err := ValidateDocument(map[string]any{
			"contractVersion": "strategy.v2", "schemaVersion": archivedSchema,
			"generatedAt": get(archive, "generatedAt"), "events": get(archive, "events"), "activeEventId": get(archive, "activeEventId"),
		}); err != nil {
			return err
		}
	}
	return nil
}
