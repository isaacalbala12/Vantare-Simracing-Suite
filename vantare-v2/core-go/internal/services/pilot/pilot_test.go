package pilot

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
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

func TestPhotoIsSquareAndBounded(t *testing.T) {
	photo := func(width, height int, format string) *ipc.PilotPhoto {
		var out bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, width, height))
		if format == "png" {
			png.Encode(&out, img)
		} else {
			jpeg.Encode(&out, img, nil)
		}
		return &ipc.PilotPhoto{Jpeg: base64.StdEncoding.EncodeToString(out.Bytes())}
	}
	if err := Validate(ipc.PilotProfile{Photo: photo(PhotoSide, PhotoSide, "jpeg")}); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]*ipc.PilotPhoto{
		"estrecha": photo(255, 256, "jpeg"), "baja": photo(256, 255, "jpeg"), "PNG": photo(256, 256, "png"), "vacía": {},
	} {
		if Validate(ipc.PilotProfile{Photo: bad}) == nil {
			t.Error(name)
		}
	}
}

type damagedStore struct {
	*Store
	fault error
}

func (s damagedStore) Load(string) ([]byte, error) { return nil, s.fault }

// Un documento dañado en disco da el mismo texto que Rust (required → Storage).
func TestDamagedProfileReadsAsStorage(t *testing.T) {
	for _, fault := range []error{services.ErrCorrupt, services.ErrTooLarge} {
		_, err := Open(damagedStore{NewStore(), fault})
		IsErr(t, err, services.ErrStorage)
	}
}
