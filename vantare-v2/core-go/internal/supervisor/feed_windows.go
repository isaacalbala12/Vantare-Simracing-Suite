package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	repository    = "isaacalbala12/Vantare-Downloads"
	releasesURL   = "https://api.github.com/repos/" + repository + "/releases?per_page=100"
	releaseBase   = "https://github.com/" + repository + "/releases/download/"
	packageName   = "vantare-native-amd64-package.zip"
	manifestLimit = 65536
	legacyLimit   = 128 * 1024 * 1024
	zipLimit      = 256 * 1024 * 1024
	expandedLimit = 768 * 1024 * 1024
	queryTimeout  = 30 * time.Second
	legacyTimeout = 5 * time.Minute
	hubTimeout    = 2 * time.Hour
)

var ErrSetupRequired = errors.New("Requiere Setup nuevo: paquete Hub fuera de los límites")

type Version [3]uint16

func ParseVersion(value string) (Version, error) {
	var result Version
	parts := strings.Split(value, ".")
	if len(parts) != len(result) {
		return result, errors.New("Versión debe tener tres componentes")
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil || len(part) > 1 && part[0] == '0' {
			return Version{}, errors.New("Versión inválida")
		}
		result[i] = uint16(n)
	}
	return result, nil
}

func lowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, b := range []byte(value) {
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return false
		}
	}
	return true
}

type Offer struct {
	Schema          uint32 `json:"schema"`
	Product         string `json:"product"`
	Channel         string `json:"channel"`
	Version         string `json:"version"`
	URL             string `json:"url"`
	SHA256          string `json:"sha256"`
	Notes           string `json:"notes"`
	CompressedBytes uint64 `json:"compressed_bytes,omitempty"`
	ExpandedBytes   uint64 `json:"expanded_bytes,omitempty"`
}

type FeedKind uint8

const (
	LegacyFeed FeedKind = iota
	HubFeed
)

func (kind FeedKind) tagPrefix() string {
	if kind == HubFeed {
		return "hub-beta-v"
	}
	return "native-beta-v"
}

func (kind FeedKind) metadata() (uint32, string, string, string, time.Duration) {
	if kind == HubFeed {
		return 2, "vantare-hub", "vantare-hub-beta.json", "Vantare-Hub-Beta", hubTimeout
	}
	return 1, "vantare-native", "vantare-native-beta.json", "Vantare-Native-Beta", legacyTimeout
}

func decodeOffer(raw []byte, kind FeedKind) (Offer, error) {
	names := []string{"schema", "product", "channel", "version", "url", "sha256", "notes"}
	if kind == HubFeed {
		names = append(names, "compressed_bytes", "expanded_bytes")
	}
	var offer Offer
	err := decodeClosed(raw, &offer, names...)
	return offer, err
}

func (offer Offer) validate(kind FeedKind) error {
	schema, product, _, _, _ := kind.metadata()
	_, versionErr := ParseVersion(offer.Version)
	if offer.Schema != schema || offer.Product != product || offer.Channel != "beta" ||
		offer.URL != releaseBase+kind.tagPrefix()+offer.Version+"/"+packageName ||
		versionErr != nil || !lowerHex(offer.SHA256, 64) || len(offer.Notes) > 8192 ||
		kind == HubFeed && (offer.CompressedBytes == 0 || offer.ExpandedBytes == 0) {
		if kind == HubFeed {
			return errors.New("Oferta Hub firmada incompatible")
		}
		return errors.New("Oferta beta firmada incompatible")
	}
	if kind == HubFeed && (offer.CompressedBytes > zipLimit || offer.ExpandedBytes > expandedLimit) {
		return ErrSetupRequired
	}
	return nil
}

func (offer Offer) VerifyArchiveLength(path string) error {
	path, err := checkedPath(path)
	if err != nil {
		return err
	}
	file, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !file.Mode().IsRegular() || uint64(file.Size()) != offer.CompressedBytes {
		return errors.New("Longitud ZIP distinta de la firmada")
	}
	return nil
}

func (offer Offer) VerifyExpanded(directory string, files []uint64) error {
	path, err := checkedPath(filepath.Join(directory, "manifest.json"))
	if err != nil {
		return err
	}
	manifest, err := os.Stat(path)
	if err != nil {
		return err
	}
	actual := uint64(manifest.Size())
	for _, size := range files {
		if size > math.MaxUint64-actual {
			return errors.New("Tamaño expandido fuera de rango")
		}
		actual += size
	}
	if actual != offer.ExpandedBytes {
		return errors.New("Tamaño expandido distinto del firmado")
	}
	return nil
}

type Downloaded struct {
	Signed []byte
	Offer  Offer
}

type release struct {
	Draft   *bool   `json:"draft"`
	TagName *string `json:"tag_name"`
}

type Feed struct {
	kind   FeedKind
	verify func([]byte) ([]byte, error)
	query  func(context.Context, string, int64) ([]byte, error)
	fetch  func(context.Context, Offer, string) error
}

func NewFeed(kind FeedKind, verify func([]byte) ([]byte, error)) Feed {
	_, _, _, agent, timeout := kind.metadata()
	query := httpClient(queryTimeout, kind == HubFeed)
	download := httpClient(timeout, kind == HubFeed)
	return Feed{
		kind: kind, verify: verify,
		query: func(ctx context.Context, url string, limit int64) ([]byte, error) {
			r, err := httpBody(ctx, query, url, agent, kind == HubFeed)
			if err != nil {
				return nil, err
			}
			defer r.Close()
			return readLimit(r, limit)
		},
		fetch: func(ctx context.Context, offer Offer, path string) error {
			r, err := httpBody(ctx, download, offer.URL, agent, kind == HubFeed)
			if err != nil {
				return err
			}
			defer r.Close()
			return saveDownload(ctx, r, offer, path, kind)
		},
	}
}

func httpClient(timeout time.Duration, httpsOnly bool) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || httpsOnly && req.URL.Scheme != "https" {
			return errors.New("Redirección no admitida")
		}
		return nil
	}}
}

func httpBody(ctx context.Context, client *http.Client, url, agent string, httpsOnly bool) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if httpsOnly && request.URL.Scheme != "https" {
		return nil, errors.New("Se requiere HTTPS")
	}
	request.Header.Set("User-Agent", agent)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, errors.New("Feed HTTP no disponible")
	}
	return response.Body, nil
}

func (f Feed) decode(signed []byte) (Offer, error) {
	if f.verify == nil {
		return Offer{}, errors.New("Autoridad del feed no disponible")
	}
	if len(signed) > manifestLimit {
		return Offer{}, errors.New("Oferta pendiente demasiado grande")
	}
	payload, err := f.verify(signed)
	if err != nil {
		return Offer{}, err
	}
	return decodeOffer(payload, f.kind)
}

func (f Feed) Verify(signed []byte) (Offer, error) {
	offer, err := f.decode(signed)
	if err == nil {
		err = offer.validate(f.kind)
	}
	return offer, err
}

func (f Feed) Check(ctx context.Context, current, staging, rejected string) (*Downloaded, error) {
	installed, err := ParseVersion(current)
	if err != nil {
		return nil, err
	}
	if f.kind == HubFeed {
		staging, err = checkedPath(staging)
		if err != nil {
			return nil, err
		}
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	if f.verify == nil {
		return nil, errors.New("Autoridad del feed no disponible")
	}
	raw, err := f.query(ctx, releasesURL, 512*1024)
	if err != nil {
		return nil, err
	}
	var releases []release
	if err := json.Unmarshal(raw, &releases); err != nil {
		return nil, err
	}
	if releases == nil {
		return nil, errors.New("Lista de publicaciones inválida")
	}
	type candidate struct {
		tag     string
		version Version
	}
	var candidates []candidate
	for _, release := range releases {
		if release.Draft == nil || release.TagName == nil {
			return nil, errors.New("Publicación inválida")
		}
		version, found := strings.CutPrefix(*release.TagName, f.kind.tagPrefix())
		if !found || *release.Draft || version == rejected {
			continue
		}
		parsed, err := ParseVersion(version)
		if err == nil && slices.Compare(parsed[:], installed[:]) > 0 {
			candidates = append(candidates, candidate{*release.TagName, parsed})
		}
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return slices.Compare(b.version[:], a.version[:]) })
	_, _, manifest, _, _ := f.kind.metadata()
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return nil, nil
		}
		signed, err := f.query(ctx, releaseBase+candidate.tag+"/"+manifest, manifestLimit)
		if err != nil {
			continue
		}
		offer, err := f.decode(signed)
		if err != nil || candidate.tag != f.kind.tagPrefix()+offer.Version {
			continue
		}
		if err := offer.validate(f.kind); err != nil {
			if errors.Is(err, ErrSetupRequired) {
				return nil, err
			}
			continue
		}
		if err := os.MkdirAll(staging, 0700); err != nil {
			return nil, err
		}
		if err := f.cache(ctx, staging, offer); err != nil {
			return nil, err
		}
		return &Downloaded{Signed: signed, Offer: offer}, nil
	}
	return nil, nil
}

func (f Feed) cache(ctx context.Context, staging string, offer Offer) error {
	target, err := checkedPath(filepath.Join(staging, offer.SHA256+".zip"))
	if err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		if f.kind == LegacyFeed || offer.VerifyArchiveLength(target) == nil {
			digest, err := fileDigest(target)
			if err != nil {
				return err
			}
			if digest == offer.SHA256 {
				return nil
			}
		}
		if _, err := removeOptional(target); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	temporary, err := checkedPath(filepath.Join(staging, offer.SHA256+".download"))
	if err != nil {
		return err
	}
	if _, err := removeOptional(temporary); err != nil {
		return err
	}
	defer removeOptional(temporary)
	if err := f.fetch(ctx, offer, temporary); err != nil {
		return err
	}
	if f.kind == HubFeed {
		if err := offer.VerifyArchiveLength(temporary); err != nil {
			return err
		}
	}
	return os.Rename(temporary, target)
}

type cancelledReader struct {
	ctx context.Context
	r   io.Reader
}

func (r cancelledReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, fmt.Errorf("Descarga cancelada: %w", err)
	}
	return r.r.Read(p)
}

func saveDownload(ctx context.Context, input io.Reader, offer Offer, target string, kind FeedKind) (err error) {
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	h := sha256.New()
	limit := int64(legacyLimit)
	if kind == HubFeed {
		limit = int64(offer.CompressedBytes)
	}
	limited := io.LimitReader(cancelledReader{ctx, input}, limit)
	n, err := io.CopyBuffer(io.MultiWriter(f, h), limited, make([]byte, 65536))
	if err != nil {
		return err
	}
	if n == limit {
		var one [1]byte
		if _, err := io.ReadFull(cancelledReader{ctx, input}, one[:]); err != io.EOF {
			if err != nil {
				return err
			}
			if kind == HubFeed {
				return errors.New("Longitud ZIP distinta de la firmada")
			}
			return errors.New("Paquete fuera del límite")
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	matches := hex.EncodeToString(h.Sum(nil)) == offer.SHA256
	if kind == HubFeed && (n != limit || !matches) {
		return errors.New("Longitud o SHA del paquete distintos de los firmados")
	}
	if !matches {
		return errors.New("SHA del paquete incorrecto")
	}
	return nil
}
