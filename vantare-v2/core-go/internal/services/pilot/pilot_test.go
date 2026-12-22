package pilot

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func open(t *testing.T, store *Store) *Local {
	t.Helper()
	l, err := Open(store)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

const legacyState = `{"profile":{"public_name":"","description":"B pendiente","country":null,"simulators":[],"favorite_car":"","favorite_team":"","photo":null},"revision":4,"remote_revision":2,"pending":true}`

func TestOlderRecordsKeepThePendingProfile(t *testing.T) {
	previous := `{"state":` + legacyState + `,"attempt":{"fingerprint":"` + strings.Repeat("a", 64) + `","remote_revision":2}}`
	for _, record := range []string{previous, legacyState} {
		store := NewStore()
		store.Docs["pilot-profile"] = []byte(record)
		l := open(t, store)
		if l.State().Profile.Description != "B pendiente" || l.State().Revision != 4 || !license.UUID(l.operation.OpID) {
			t.Fatal(l.State())
		}
		id := l.operation.OpID
		if again := open(t, store); again.operation.OpID != id {
			t.Fatal("mismo UUID")
		}
	}
	store := NewStore()
	store.Docs["pilot-profile"] = []byte(`{"damaged":1}`)
	_, err := Open(store)
	IsErr(t, err, services.ErrStorage)
}

func TestSaveReopenStaleEditAndScopes(t *testing.T) {
	store := NewStore()
	l := open(t, store)
	es := "ES"
	profile := ipc.PilotProfile{PublicName: "Piloto", Description: "Piloto de GT\nCarreras de resistencia", Country: &es, Simulators: []string{}}
	if err := l.Save(profile, 0); err != nil {
		t.Fatal(err)
	}
	IsErr(t, l.Save(ipc.PilotProfile{}, 0), services.ErrConflict)
	again := open(t, store)
	if again.State().Profile.Description != profile.Description || !again.State().Pending {
		t.Fatal(again.State())
	}
	local, _ := Context("", "")
	a, _ := Context("https://fixture.invalid", "user_a")
	b, _ := Context("https://fixture.invalid", "user_b")
	other, _ := Context("https://other.invalid", "user_a")
	if local != "pilot-v1|local" || a == b || a == other {
		t.Fatal("aislamiento")
	}
	_, err := Context("x", "")
	IsErr(t, err, services.ErrAuthentication)
}

func TestProfileLimits(t *testing.T) {
	for _, control := range []string{"\r", "\t", "\x1b", "\x7f", "\u0085"} {
		IsErr(t, Validate(ipc.PilotProfile{Description: "GT" + control + "Carreras"}), services.ErrProtocol)
	}
	zz, lower := "ZZ", "es"
	for _, p := range []ipc.PilotProfile{{PublicName: strings.Repeat("a", 65)}, {PublicName: "a\n"}, {Country: &zz},
		{Country: &lower}, {Simulators: []string{"LMU", "LMU"}}, {Simulators: []string{" "}}} {
		if Validate(p) == nil {
			t.Error(p)
		}
	}
	if err := Validate(ipc.PilotProfile{}); err != nil {
		t.Fatal(err)
	}
}

func encode(img image.Image) []byte {
	var out bytes.Buffer
	png.Encode(&out, img)
	return out.Bytes()
}

func TestPhotoIsSquareAndBounded(t *testing.T) {
	noise := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for i := range noise.Pix {
		noise.Pix[i] = byte(rand.Uint32())
	}
	photo, err := CropPhoto(encode(noise), FullCrop)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(ipc.PilotProfile{Photo: &photo}); err != nil {
		t.Fatal(err)
	}
	// El recorte usa coordenadas de la imagen original.
	half := image.NewRGBA(image.Rect(0, 0, 600, 300))
	for x := range 600 {
		for y := range 300 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 300 {
				c = color.RGBA{0, 0, 255, 255}
			}
			half.SetRGBA(x, y, c)
		}
	}
	photo, err = CropPhoto(encode(half), Crop{0.5, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := base64.StdEncoding.DecodeString(photo.Jpeg)
	img, _, _ := image.Decode(bytes.NewReader(data))
	r, _, b, _ := img.At(128, 128).RGBA()
	if b>>8 < 240 || r>>8 > 15 {
		t.Fatal(r>>8, b>>8)
	}
	for _, crop := range []Crop{{float32(math.NaN()), 0, 1}, {0.9, 0, 1}, {0, 0, 0}} {
		if _, err := CropPhoto(encode(half), crop); err == nil {
			t.Error(crop)
		}
	}
	if _, err := CropPhoto([]byte("GIF89a"), FullCrop); err == nil {
		t.Error("formato")
	}
	_, err = CropPhoto(make([]byte, MaxSourceBytes+1), FullCrop)
	IsErr(t, err, services.ErrTooLarge)
}
