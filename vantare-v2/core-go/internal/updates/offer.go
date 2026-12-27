package updates

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/hubhost/strict"
)

const (
	repository    = "isaacalbala12/Vantare-Downloads"
	releasesURL   = "https://api.github.com/repos/" + repository + "/releases?per_page=100"
	releaseBase   = "https://github.com/" + repository + "/releases/download/"
	tagPrefix     = "hub-beta-v"
	manifestName  = "vantare-hub-beta.json"
	packageName   = "vantare-native-amd64-package.zip"
	zipLimit      = 256 * 1024 * 1024
	expandedLimit = 768 * 1024 * 1024
)

// ErrSetupRequired: la oferta es auténtica pero el paquete ya no cabe en el
// actualizador.
var ErrSetupRequired = errors.New("Requiere Setup nuevo: paquete Hub fuera de los límites")

// Version son los tres componentes cerrados de un paquete.
type Version [3]uint16

// ParseVersion admite tres números u16 sin ceros a la izquierda.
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

func (v Version) newer(than Version) bool { return slices.Compare(v[:], than[:]) > 0 }

// Offer es la oferta firmada del feed del Hub.
type Offer struct {
	Schema          uint32 `json:"schema"`
	Product         string `json:"product"`
	Channel         string `json:"channel"`
	Version         string `json:"version"`
	URL             string `json:"url"`
	SHA256          string `json:"sha256"`
	Notes           string `json:"notes"`
	CompressedBytes uint64 `json:"compressed_bytes"`
	ExpandedBytes   uint64 `json:"expanded_bytes"`
}

func decodeOffer(payload []byte) (Offer, error) {
	var offer Offer
	if err := strict.Unmarshal(payload, &offer); err != nil {
		return Offer{}, fmt.Errorf("JSON de oferta incompatible: %w", err)
	}
	return offer, nil
}

func (o Offer) validate() error {
	_, versionErr := ParseVersion(o.Version)
	if o.Schema != 2 || o.Product != "vantare-hub" || o.Channel != "beta" ||
		o.URL != releaseBase+tagPrefix+o.Version+"/"+packageName ||
		versionErr != nil || !LowerHex(o.SHA256, 64) || len(o.Notes) > 8192 ||
		o.CompressedBytes == 0 || o.ExpandedBytes == 0 {
		return errors.New("Oferta Hub firmada incompatible")
	}
	if o.CompressedBytes > zipLimit || o.ExpandedBytes > expandedLimit {
		return ErrSetupRequired
	}
	return nil
}

func (o Offer) verifyArchiveLength(path string) error {
	path, err := CheckedPath(path)
	if err != nil {
		return err
	}
	file, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !file.Mode().IsRegular() || uint64(file.Size()) != o.CompressedBytes {
		return errors.New("Longitud ZIP distinta de la firmada")
	}
	return nil
}

// verifyExpanded compara manifest.json más los tamaños de sus archivos con el
// total firmado.
func (o Offer) verifyExpanded(directory string, files []uint64) error {
	manifest, err := os.Stat(filepath.Join(directory, "manifest.json"))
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
	if actual != o.ExpandedBytes {
		return errors.New("Tamaño expandido distinto del firmado")
	}
	return nil
}
