// Feed público beta del Hub. Solo la clave Ed25519 compilada autoriza una oferta;
// los metadatos de GitHub eligen candidatas y no dan autoridad. Las ofertas no
// caducan: una ya firmada y más nueva que la instalada puede volver a publicarse.
package updates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/services/updatemanifest"
)

const (
	agent        = "Vantare-Hub-Beta"
	queryTimeout = 30 * time.Second
	// Dos horas dan para 256 MiB a unos 37 KiB/s.
	packageTimeout = 2 * time.Hour
)

var errPackage = errors.New("Longitud o SHA del paquete distintos de los firmados")

// Feed consulta las publicaciones y descarga la oferta elegida.
type Feed struct {
	verify func([]byte) ([]byte, error)
	query  func(ctx context.Context, url string, limit int64) ([]byte, error)
	fetch  func(ctx context.Context, offer Offer, target string) error
	// before se llama con la oferta ya autenticada; falso la deja sin bajar.
	before func(Offer) bool
}

// Downloaded es una oferta con su paquete ya en staging.
type Downloaded struct {
	Signed []byte
	Offer  Offer
	// Held: hay versión nueva pero todavía no se ha bajado.
	Held bool
}

// NewFeed usa la autoridad y el transporte de distribución: solo HTTPS.
func NewFeed() Feed { return newFeed(updatemanifest.Verify, http.DefaultTransport) }

func newFeed(verify func([]byte) ([]byte, error), transport http.RoundTripper) Feed {
	query := httpClient(queryTimeout, transport)
	download := httpClient(packageTimeout, transport)
	return Feed{
		verify: verify,
		query: func(ctx context.Context, url string, limit int64) ([]byte, error) {
			body, err := get(ctx, query, url)
			if err != nil {
				return nil, err
			}
			defer body.Close()
			return readLimit(body, limit)
		},
		fetch: func(ctx context.Context, offer Offer, target string) error {
			body, err := get(ctx, download, offer.URL)
			if err != nil {
				return err
			}
			defer body.Close()
			return saveDownload(body, offer, target)
		},
	}
}

func httpsOnly(request *http.Request) error {
	if request.URL.Scheme != "https" {
		return errors.New("Se requiere HTTPS")
	}
	return nil
}

func httpClient(timeout time.Duration, transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return errors.New("Demasiadas redirecciones")
		}
		return httpsOnly(next)
	}}
}

func get(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if err := httpsOnly(request); err != nil {
		return nil, err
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
	payload, err := f.verify(signed)
	if err != nil {
		return Offer{}, err
	}
	return decodeOffer(payload)
}

// Verify autentica y valida una oferta guardada.
func (f Feed) Verify(signed []byte) (Offer, error) {
	offer, err := f.decode(signed)
	if err == nil {
		err = offer.validate()
	}
	return offer, err
}

// Check descarga a staging la publicación válida más nueva que current. Devuelve
// nil si no hay ninguna o si ctx se cancela entre peticiones.
func (f Feed) Check(ctx context.Context, current, staging string, rejected ...string) (*Downloaded, error) {
	installed, err := ParseVersion(current)
	if err != nil {
		return nil, err
	}
	if staging, err = CheckedPath(staging); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	raw, err := f.query(ctx, releasesURL, 512*1024)
	if err != nil {
		return nil, err
	}
	var releases []struct {
		Draft   *bool   `json:"draft"`
		TagName *string `json:"tag_name"`
	}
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
		text, found := strings.CutPrefix(*release.TagName, tagPrefix)
		if !found || *release.Draft || slices.Contains(rejected, text) {
			continue
		}
		if version, err := ParseVersion(text); err == nil && version.newer(installed) {
			candidates = append(candidates, candidate{*release.TagName, version})
		}
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return slices.Compare(b.version[:], a.version[:]) })
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return nil, nil
		}
		signed, err := f.query(ctx, releaseBase+candidate.tag+"/"+manifestName, documentLimit)
		if err != nil {
			continue
		}
		offer, err := f.decode(signed)
		if err != nil || candidate.tag != tagPrefix+offer.Version {
			continue
		}
		if err := offer.validate(); errors.Is(err, ErrSetupRequired) {
			return nil, err
		} else if err != nil {
			continue
		}
		if f.before != nil && !f.before(offer) {
			return &Downloaded{Signed: signed, Offer: offer, Held: true}, nil
		}
		// Todo lo autenticado se comprueba antes de crear carpetas o pedir el ZIP.
		if err := os.MkdirAll(staging, 0o700); err != nil {
			return nil, err
		}
		if err := f.cache(ctx, staging, offer); err != nil {
			return nil, err
		}
		return &Downloaded{Signed: signed, Offer: offer}, nil
	}
	return nil, nil
}

// cache deja en staging el paquete exacto de la oferta, reutilizándolo si ya está.
func (f Feed) cache(ctx context.Context, staging string, offer Offer) error {
	target := filepath.Join(staging, offer.SHA256+".zip")
	exists, err := pathExists(target)
	if err != nil {
		return err
	}
	if exists {
		if _, err := CheckedPath(target); err != nil {
			return err
		}
		if offer.verifyArchiveLength(target) == nil {
			digest, err := fileDigest(target)
			if err != nil {
				return err
			}
			if digest == offer.SHA256 {
				return nil
			}
		}
		if _, err := RemoveOptional(target); err != nil {
			return err
		}
	}
	temporary, err := CheckedPath(filepath.Join(staging, offer.SHA256+".download"))
	if err != nil {
		return err
	}
	if _, err := RemoveOptional(temporary); err != nil {
		return err
	}
	err = f.fetch(ctx, offer, temporary)
	if err == nil {
		err = offer.verifyArchiveLength(temporary)
	}
	if err == nil {
		err = os.Rename(temporary, target)
	}
	if err != nil {
		if _, removeErr := RemoveOptional(temporary); removeErr != nil {
			return errors.Join(err, removeErr)
		}
	}
	return err
}

// saveDownload escribe como mucho los bytes firmados en un archivo nuevo y
// comprueba longitud y huella.
func saveDownload(input io.Reader, offer Offer, target string) (err error) {
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	digest := sha256.New()
	signed := int64(offer.CompressedBytes)
	n, err := io.Copy(io.MultiWriter(f, digest), io.LimitReader(input, signed))
	if err != nil {
		return err
	}
	extra, err := io.CopyN(io.Discard, input, 1)
	if extra != 0 {
		return errors.New("Longitud ZIP distinta de la firmada")
	}
	if err != io.EOF {
		return err
	}
	if n != signed || hex.EncodeToString(digest.Sum(nil)) != offer.SHA256 {
		return errPackage
	}
	return f.Sync()
}
