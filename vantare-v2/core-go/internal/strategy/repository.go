package strategy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"unicode/utf8"
)

// Importación de solo lectura del último borrador heredado. Nunca reescribe.

const (
	repositoryV1       = "strategy.repository.v1"
	repositoryV2       = "strategy.repository.v2"
	repositoryHash     = "sha256:strategy-repository-json-v1"
	repositoryFile     = "strategy-repository.json"
	maxSafeGeneration  = 1<<53 - 1
	maxRepositoryBytes = 64 << 20
)

// ImportLastDraft devuelve los bytes del último borrador tras comprobar el hash
// entero; nil sin error si no hay repositorio o no tiene borradores.
func ImportLastDraft(root string) ([]byte, error) {
	file, err := os.Open(filepath.Join(root, repositoryFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Strategy repository: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat Strategy repository: %w", err)
	}
	if info.Size() > maxRepositoryBytes {
		return nil, errors.New("repository_size_limit")
	}
	data, err := readRepository(file)
	if err != nil {
		return nil, err
	}
	drafts, err := decodeRepository(data)
	if err != nil || len(drafts) == 0 {
		return nil, err
	}
	draft := drafts[len(drafts)-1]
	if len(draft) > MaxBytes {
		return nil, errors.New("repository_document_size_limit")
	}
	if len(draft) == 0 || draft[0] != '{' {
		return nil, errors.New("invalid_repository_document")
	}
	return bytes.Clone(draft), nil
}

func readRepository(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxRepositoryBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read Strategy repository: %w", err)
	}
	if len(data) > maxRepositoryBytes {
		return nil, errors.New("repository_size_limit")
	}
	return data, nil
}

// compactRepository reescribe el JSON como lo firmó Go: sin espacios, cadenas
// con su escape de HTML y números tal cual. Rechaza claves repetidas.
func compactRepository(data []byte) ([]byte, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, errors.New("invalid_repository_json")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	out := make([]byte, 0, len(data))
	var value func(depth int) error
	value = func(depth int) error {
		if depth > 127 {
			return errors.New("recursion limit exceeded")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case json.Delim:
			out = append(out, byte(t))
			keys := map[string]bool{}
			for n := 0; d.More(); n++ {
				if n > 0 {
					out = append(out, ',')
				}
				if t == '{' {
					key, err := d.Token()
					if err != nil {
						return err
					}
					name, _ := key.(string)
					if keys[name] {
						return fmt.Errorf("duplicate object key %q", name)
					}
					keys[name] = true
					out = append(appendGoString(out, name), ':')
				}
				if err := value(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil {
				return err
			}
			delim, _ := end.(json.Delim)
			out = append(out, byte(delim))
		case string:
			out = appendGoString(out, t)
		case json.Number:
			out = append(out, t...)
		case bool:
			out = strconv.AppendBool(out, t)
		case nil:
			out = append(out, "null"...)
		}
		return nil
	}
	if err := value(0); err != nil {
		return nil, err
	}
	return out, nil
}

func appendGoString(out []byte, s string) []byte {
	data, _ := json.Marshal(s) // una cadena siempre se puede escribir
	return append(out, data...)
}

func decodeRepository(data []byte) ([]json.RawMessage, error) {
	if _, err := compactRepository(data); err != nil {
		return nil, fmt.Errorf("corrupt_repository: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("corrupt_repository: decode envelope: %w", err)
	}
	text := func(name string) (string, error) {
		var s *string
		if err := json.Unmarshal(fields[name], &s); err != nil || s == nil {
			return "", fmt.Errorf("corrupt_repository: decode envelope: invalid field `%s`", name)
		}
		return *s, nil
	}
	list := func(name string) ([]json.RawMessage, error) {
		var items []json.RawMessage
		if raw, ok := fields[name]; ok {
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, fmt.Errorf("corrupt_repository: decode envelope: invalid field `%s`", name)
			}
		}
		return items, nil
	}
	version, err := text("repositoryVersion")
	if err != nil {
		return nil, err
	}
	algorithm, err := text("hashAlgorithm")
	if err != nil {
		return nil, err
	}
	contentHash, err := text("contentHash")
	if err != nil {
		return nil, err
	}
	generation, err := strconv.ParseUint(string(fields["generation"]), 10, 64)
	if err != nil {
		return nil, errors.New("corrupt_repository: decode envelope: invalid field `generation`")
	}
	drafts, err := list("drafts")
	if err != nil {
		return nil, err
	}
	revisions, err := list("revisions")
	if err != nil {
		return nil, err
	}
	activations, err := list("activations")
	if err != nil {
		return nil, err
	}
	if version != repositoryV1 && version != repositoryV2 {
		return nil, errors.New("unsupported_repository_version: " + version)
	}
	optional := func(name string) json.RawMessage {
		if raw := fields[name]; string(raw) != "null" {
			return raw
		}
		return nil
	}

	// El hash cubre este objeto, en este orden.
	signed := appendGoString([]byte(`{"repositoryVersion":`), version)
	signed = appendGoString(append(signed, `,"hashAlgorithm":`...), algorithm)
	signed = strconv.AppendUint(append(signed, `,"generation":`...), generation, 10)
	appendRaw := func(name string, raw []byte) error {
		compact, err := compactRepository(raw)
		signed = append(append(append(signed, `,"`...), name...), `":`...)
		signed = append(signed, compact...)
		return err
	}
	appendList := func(name string, items []json.RawMessage) error {
		if items == nil {
			return appendRaw(name, []byte("null"))
		}
		raw, err := json.Marshal(items)
		if err != nil {
			return err
		}
		return appendRaw(name, raw)
	}
	if err := appendList("drafts", drafts); err != nil {
		return nil, err
	}
	if err := appendList("revisions", revisions); err != nil {
		return nil, err
	}
	if raw := optional("activePlan"); raw != nil {
		if err := appendRaw("activePlan", raw); err != nil {
			return nil, err
		}
	}
	if len(activations) > 0 {
		if err := appendList("activations", activations); err != nil {
			return nil, err
		}
	}
	document := optional("strategyDocument")
	for _, name := range []string{"strategyDocument", "pendingRevision"} {
		if raw := optional(name); raw != nil {
			if err := appendRaw(name, raw); err != nil {
				return nil, err
			}
		}
	}
	digest := sha256.Sum256(append(signed, '}'))
	if algorithm != repositoryHash || generation > maxSafeGeneration || (version == repositoryV1 && document != nil) ||
		contentHash != hex.EncodeToString(digest[:]) {
		return nil, errors.New("corrupt_repository: invalid envelope or content hash")
	}
	return drafts, nil
}
