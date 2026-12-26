package account

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"unicode"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

// Perfil de presentación del userinfo autenticado. La imagen se descarga sin
// bearer ni redirecciones y el Hub solo recibe una miniatura.

type cachedProfile struct {
	Identity Identity           `json:"identity"`
	Profile  ipc.AccountProfile `json:"profile"`
}

func restoreProfile(store services.Store, atMillis uint64, identity Identity) *ipc.AccountProfile {
	var cached cachedProfile
	found, err := services.Recover(store, "account-profile", atMillis, &cached, nil)
	if err != nil {
		// Solo presentación: un fallo de caché no impide restaurar OAuth.
		fmt.Fprintf(os.Stderr, "No se pudo leer la caché de perfil: %v\n", err)
		return nil
	}
	if !found || cached.Identity != identity {
		return nil
	}
	return &cached.Profile
}

func saveProfile(store services.Store, identity Identity, profile ipc.AccountProfile) error {
	return store.Save("account-profile", cachedProfile{identity, profile})
}

// imageURL solo admite las fotos de Clerk por HTTPS.
func imageURL(value string) (string, bool) {
	if len(value) > 4096 {
		return "", false
	}
	u, err := services.ParseURL(value)
	if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil || u.Fragment != "" {
		return "", false
	}
	if host := u.Hostname(); host != "img.clerk.com" && host != "images.clerk.dev" {
		return "", false
	}
	return u.String(), true
}

func thumbnail(data []byte) (string, error) {
	decoded, err := services.DecodeImage(data, 1024)
	if err != nil {
		return "", err
	}
	small, err := services.EncodeJPEG(services.Fit(decoded, 128, 128), 75)
	if err != nil {
		return "", err
	}
	if len(small) > 24*1024 {
		return "", services.ErrTooLarge
	}
	return base64.StdEncoding.EncodeToString(small), nil
}

func (i *userInfo) profile(h *services.Http) ipc.AccountProfile {
	var name string
	if i.Name != nil {
		name = *i.Name
	} else {
		var parts []string
		for _, part := range []*string{i.GivenName, i.FamilyName} {
			if part != nil {
				parts = append(parts, *part)
			}
		}
		name = strings.Join(parts, " ")
	}
	var clean []rune
	for _, r := range name {
		if !unicode.IsControl(r) && len(clean) < 128 {
			clean = append(clean, r)
		}
	}
	profile := ipc.AccountProfile{Name: strings.TrimSpace(string(clean))}
	// Clerk OAuth llama picture a la imagen del perfil.
	picture := i.ImageURL
	if picture == nil {
		picture = i.Picture
	}
	if picture == nil {
		return profile
	}
	address, ok := imageURL(*picture)
	if !ok {
		return profile
	}
	profile.ImageURL = &address
	u, err := services.ParseURL(address)
	if err != nil {
		return profile
	}
	u.RawQuery = "width=128&height=128&fit=crop&quality=75"
	// La foto es opcional: su fallo no invalida OAuth ni los derechos.
	if response, err := h.ProfileImage(u); err == nil && response.Success() == nil {
		if small, err := thumbnail(response.Body); err == nil {
			profile.ImageJpeg = &small
		}
	}
	return profile
}
