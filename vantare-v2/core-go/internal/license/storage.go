package license

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

const maxBlob = 2 * 1024 * 1024

type Class uint8

const (
	Durable Class = iota
	Cache
	SessionSecret
)

func DocumentClass(name string) (Class, error) {
	switch name {
	case "account":
		return SessionSecret, nil
	case "oauth-metadata", "account-profile", "roadmap", "report-attempt":
		return Cache, nil
	case "binding", "authority", "authority-recovery", "report-draft", "report-images",
		"pilot-profile", "license-candidate", "license-transfer-pending":
		return Durable, nil
	}
	if strings.HasPrefix(name, "buy-") && len(name) == 36 {
		return Durable, nil
	}
	return Durable, services.ErrStorage
}

type Read uint8

const (
	Value Read = iota
	Missing
	Damaged
)

func (r Read) Required() error {
	switch r {
	case Value:
		return nil
	case Missing:
		return services.ErrNotFound
	default:
		return services.ErrStorage
	}
}

func (r Read) Recover(store *Store, name string, at uint64, valid func() bool) (bool, error) {
	class, err := DocumentClass(name)
	if err != nil || class == Durable {
		return false, services.ErrStorage
	}
	if r == Value && valid() {
		return true, nil
	}
	if r == Missing {
		return false, nil
	}
	return false, store.QuarantineDated(name, at)
}

// Store owns the current user's exclusive DPAPI namespace until Close.
type Store struct {
	root, context string
	unlock        func() error
	closeOnce     sync.Once
	closeErr      error
}

var _ services.Store = (*Store)(nil)

func OpenStore(root, context string) (*Store, error) {
	if runtime.GOOS != "windows" {
		return nil, services.ErrUnsupported
	}
	if len(context) == 0 || len(context) > 2048 {
		return nil, services.ErrStorage
	}
	root = filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256([]byte(context))))
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, services.ErrStorage
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, services.ErrStorage
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, services.ErrStorage
	}
	if err := PrivateACL(root); err != nil {
		return nil, err
	}
	unlock, err := exclusive(filepath.Join(root, "owner.lock"))
	if err != nil {
		return nil, err
	}
	return &Store{root: root, context: context, unlock: unlock}, nil
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.unlock() })
	return s.closeErr
}

func (s *Store) path(name string) (string, error) {
	if len(name) == 0 || len(name) > 40 {
		return "", services.ErrStorage
	}
	for _, c := range name {
		if c != '-' && (c < 'a' || c > 'z') {
			return "", services.ErrStorage
		}
	}
	return filepath.Join(s.root, name+".dpapi"), nil
}

func (s *Store) loadPath(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, services.ErrNotFound
	case err != nil || !info.Mode().IsRegular():
		return nil, services.ErrStorage
	case info.Size() > maxBlob:
		return nil, services.ErrTooLarge
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, services.ErrStorage
	}
	defer file.Close()
	encrypted, err := io.ReadAll(io.LimitReader(file, maxBlob+1))
	if err != nil {
		return nil, services.ErrStorage
	}
	defer clear(encrypted)
	if len(encrypted) > maxBlob {
		return nil, services.ErrTooLarge
	}
	return Unprotect(encrypted, s.context)
}

func (s *Store) Read(name string, dst any) (Read, error) {
	return s.ReadWith(name, func(data []byte) error {
		if !utf8.Valid(data) {
			return services.ErrCorrupt
		}
		return json.Unmarshal(data, dst)
	})
}

// Load returns owned plaintext. The caller must clear it when finished.
func (s *Store) Load(name string) ([]byte, error) {
	path, err := s.path(name)
	if err != nil {
		return nil, err
	}
	return s.loadPath(path)
}

// ReadWith clears the decrypted bytes as soon as decode returns. Decode must
// copy any bytes that it needs to keep.
func (s *Store) ReadWith(name string, decode func([]byte) error) (Read, error) {
	data, err := s.Load(name)
	switch err {
	case nil:
		defer clear(data)
		if decode(data) != nil {
			return Damaged, nil
		}
		return Value, nil
	case services.ErrNotFound:
		return Missing, nil
	case services.ErrCorrupt, services.ErrTooLarge:
		return Damaged, nil
	default:
		return Damaged, err
	}
}

func fingerprint(buffer []uint16) (string, error) {
	// Decode rejects unpaired surrogates, which UTF16ToString would replace.
	for i := 0; i < len(buffer); i++ {
		unit := buffer[i]
		if unit >= 0xd800 && unit <= 0xdbff && i+1 < len(buffer) && buffer[i+1] >= 0xdc00 && buffer[i+1] <= 0xdfff {
			i++
		} else if utf16.IsSurrogate(rune(unit)) {
			return "", services.ErrStorage
		}
	}
	decoded := utf16.Decode(buffer)
	defer clear(decoded)
	utf8Bytes := make([]byte, 0, len(buffer)*3)
	var nonspace bool
	for _, r := range decoded {
		utf8Bytes = utf8.AppendRune(utf8Bytes, r)
		nonspace = nonspace || !unicode.IsSpace(r)
	}
	defer clear(utf8Bytes)
	if !nonspace {
		return "", services.ErrStorage
	}
	return fmt.Sprintf("%x", sha256.Sum256(utf8Bytes)), nil
}

func (s *Store) Save(name string, value any) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	data, err := jsonx.Marshal(value)
	if err != nil {
		return services.ErrStorage
	}
	defer clear(data)
	limit := maxBlob / 2
	if name == "report-images" || name == "report-attempt" {
		limit = maxBlob - 64*1024
	}
	if len(data) > limit {
		return services.ErrTooLarge
	}
	encrypted, err := Protect(data, s.context)
	clear(data)
	if err != nil {
		return err
	}
	defer clear(encrypted)
	if len(encrypted) > maxBlob {
		return services.ErrTooLarge
	}
	id, err := services.RandomID()
	if err != nil {
		return err
	}
	temp := filepath.Join(s.root, id+".tmp")
	file, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return services.ErrStorage
	}
	_, err = file.Write(encrypted)
	if err == nil {
		err = file.Sync()
	}
	if file.Close() != nil || err != nil {
		_ = os.Remove(temp)
		return services.ErrStorage
	}
	const replaceExisting, writeThrough = 1, 8
	if err := move(temp, path, replaceExisting|writeThrough); err != nil {
		_ = os.Remove(temp)
		return services.ErrStorage
	}
	return nil
}

func (s *Store) Remove(name string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return services.ErrStorage
	}
	return nil
}

func quarantineTime(name, file string) (uint64, bool) {
	if file == name+".corrupto" {
		return 0, true
	}
	rest, ok := strings.CutPrefix(file, name+"-")
	if !ok {
		return 0, false
	}
	rest, ok = strings.CutSuffix(rest, ".corrupto")
	if !ok {
		return 0, false
	}
	stamp, id, dated := strings.Cut(rest, "-")
	if !dated {
		stamp, id = "0", rest
	}
	if len(id) != 64 {
		return 0, false
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return 0, false
		}
	}
	at, err := strconv.ParseUint(strings.TrimPrefix(stamp, "+"), 10, 64)
	return at, err == nil
}

func (s *Store) moveToQuarantine(name string, at uint64) (string, error) {
	path, err := s.path(name)
	if err != nil {
		return "", err
	}
	id, err := services.RandomID()
	if err != nil {
		return "", err
	}
	aside := filepath.Join(s.root, fmt.Sprintf("%s-%d-%s.corrupto", name, at, id))
	return aside, move(path, aside, 0)
}

func (s *Store) QuarantineDated(name string, at uint64) error {
	aside, err := s.moveToQuarantine(name, at)
	if err != nil {
		return err
	}
	if s.trimQuarantines(name, filepath.Base(aside)) != nil {
		fmt.Fprintln(os.Stderr, "license-cache-trim-incomplete")
	}
	return nil
}

func (s *Store) trimQuarantines(name, newest string) error {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return services.ErrStorage
	}
	type archive struct {
		name string
		at   uint64
	}
	kept := make([]archive, 0, 3)
	var result error
	for _, entry := range entries {
		file := entry.Name()
		at, owned := quarantineTime(name, file)
		if !owned || !entry.Type().IsRegular() {
			continue
		}
		index := 0
		for index < len(kept) {
			old := kept[index]
			if file == newest || (old.name != newest && (at > old.at || at == old.at && file > old.name)) {
				break
			}
			index++
		}
		kept = slices.Insert(kept, index, archive{file, at})
		if len(kept) > 3 {
			if os.Remove(filepath.Join(s.root, kept[3].name)) != nil {
				result = services.ErrStorage
			}
			kept = kept[:3]
		}
	}
	return result
}

func (s *Store) QuarantineIfPresent(name string, at uint64) (bool, error) {
	path, err := s.path(name)
	if err != nil {
		return false, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return false, services.ErrStorage
	}
	_, err = s.moveToQuarantine(name, at)
	return err == nil, err
}

func (s *Store) retire(name string, revoke func([]byte) error) error {
	current, err := s.path(name)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return services.ErrStorage
	}
	ownedPaths := make([]string, 0)
	for _, entry := range entries {
		path := filepath.Join(s.root, entry.Name())
		_, owned := quarantineTime(name, entry.Name())
		if owned || path == current {
			if !entry.Type().IsRegular() {
				return services.ErrStorage
			}
			ownedPaths = append(ownedPaths, path)
		}
	}
	for _, path := range ownedPaths {
		if revoke != nil {
			data, err := s.loadPath(path)
			if err != nil {
				return err
			}
			err = func() error {
				defer clear(data)
				if !utf8.Valid(data) || !json.Valid(data) {
					return services.ErrStorage
				}
				return revoke(data)
			}()
			if err != nil {
				return err
			}
		}
		if os.Remove(path) != nil {
			return services.ErrStorage
		}
	}
	return nil
}

func (s *Store) RetireSession(revoke func([]byte) error) error {
	if revoke == nil {
		return services.ErrStorage
	}
	return s.retire("account", revoke)
}

func (s *Store) DiscardRetiredSession() error {
	return s.retire("account", nil)
}

func (s *Store) RetireCache(name string) error {
	class, err := DocumentClass(name)
	if err != nil || class != Cache {
		return services.ErrStorage
	}
	return s.retire(name, nil)
}
