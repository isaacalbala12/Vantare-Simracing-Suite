// Package report es el borrador local protegido y el envío manual de informes.
// Restaurar no envía y el consentimiento es efímero.
package report

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

// ScreenshotsAvailable: contención hasta que el servidor valide la evidencia
// (VANTA-131). Por eso no hay captura ni subida, solo lo ya guardado.
const ScreenshotsAvailable = false

const maxScreenshots = 3

var (
	fieldLimits = [4]int{2048, 2048, 2048, 4096}
	modules     = []string{"unknown", "hub", "launcher", "settings", "overlay_studio", "overlay_runtime",
		"telemetry", "telemetry_analysis", "engineer", "strategy", "calendar", "billing", "account", "updater",
		"testing_center"}
)

func hexID(value, prefix string) bool {
	v, ok := strings.CutPrefix(value, prefix)
	return ok && len(v) == 64 && strings.Trim(v, "0123456789abcdef") == ""
}

func fieldsValid(f ipc.ReportFields, required bool) error {
	for i, value := range []string{f.ActionText, f.ExpectedText, f.ObservedText, f.ContextText} {
		if len(value) > fieldLimits[i] || strings.ContainsRune(value, 0) {
			return services.ErrTooLarge
		}
	}
	blank := slices.ContainsFunc([]string{f.ActionText, f.ExpectedText, f.ObservedText},
		func(s string) bool { return strings.TrimSpace(s) == "" })
	if !slices.Contains(modules, f.Module) || required && blank {
		return services.ErrProtocol
	}
	return nil
}

// normalize: Rust escribe [] y rechaza null.
func normalize(d ipc.ReportDraft) ipc.ReportDraft {
	if d.Screenshots == nil {
		d.Screenshots = []ipc.ScreenshotPreview{}
	}
	return d
}

func draftValid(d ipc.ReportDraft, required bool) error {
	if d.SchemaVersion != 1 || !hexID(d.IdempotencyKey, "draft_") {
		return services.ErrProtocol
	}
	data, err := jsonx.Marshal(normalize(d))
	if err != nil {
		return services.ErrProtocol
	}
	if len(data) > 60*1024 || len(d.Screenshots) > maxScreenshots ||
		slices.ContainsFunc(d.Screenshots, func(i ipc.ScreenshotPreview) bool {
			return len(i.Jpeg) > 14*1024 || i.ByteSize > services.MaxScreenshotBytes ||
				i.Width == 0 || i.Width > 1920 || i.Height == 0 || i.Height > 1920
		}) {
		return services.ErrTooLarge
	}
	return fieldsValid(d.Fields, required)
}

// LoadDraft es nil si no hay borrador; uno ilegible se conserva.
func LoadDraft(store services.Store) (*ipc.ReportDraft, error) {
	var draft ipc.ReportDraft
	switch err := services.Required(store, "report-draft", &draft); {
	case errors.Is(err, services.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	if draftValid(draft, false) != nil {
		return nil, services.ErrStorage
	}
	draft = normalize(draft)
	return &draft, nil
}

// SaveDraft conserva la clave si el texto no cambia.
func SaveDraft(store services.Store, fields ipc.ReportFields) (ipc.ReportDraft, error) {
	var none ipc.ReportDraft
	if err := fieldsValid(fields, false); err != nil {
		return none, err
	}
	previous, err := LoadDraft(store)
	if err != nil {
		return none, err
	}
	draft := ipc.ReportDraft{SchemaVersion: 1, Fields: fields}
	if previous != nil {
		if previous.Fields == fields {
			return *previous, nil
		}
		draft.Screenshots = previous.Screenshots
	}
	if draft.IdempotencyKey, err = newKey(); err != nil {
		return none, err
	}
	draft = normalize(draft)
	if err := draftValid(draft, false); err != nil {
		return none, err
	}
	return draft, store.Save("report-draft", draft)
}

func newKey() (string, error) {
	id, err := services.RandomID()
	return "draft_" + id, err
}

// Screenshot es una captura guardada por una versión anterior.
type Screenshot struct {
	Preview ipc.ScreenshotPreview `json:"preview"`
	Data    string                `json:"data"`
}

func (s *Screenshot) bytes() ([]byte, error) {
	p := s.Preview
	if !hexID("image_"+p.ID, "image_") || len(s.Data) > (services.MaxScreenshotBytes+2)/3*4 ||
		p.Width == 0 || p.Width > 1920 || p.Height == 0 || p.Height > 1920 {
		return nil, services.ErrTooLarge
	}
	data, err := base64.StdEncoding.Strict().DecodeString(s.Data)
	if err != nil {
		return nil, services.ErrProtocol
	}
	if uint(len(data)) != p.ByteSize || len(data) > services.MaxScreenshotBytes {
		return nil, services.ErrTooLarge
	}
	return data, nil
}

func validateImages(images []Screenshot) error {
	if len(images) > maxScreenshots {
		return services.ErrTooLarge
	}
	for i := range images {
		if _, err := images[i].bytes(); err != nil {
			return err
		}
	}
	return nil
}

// LoadImages devuelve las capturas que el borrador referencia, en su orden.
func LoadImages(store services.Store, draft ipc.ReportDraft) ([]Screenshot, error) {
	if len(draft.Screenshots) == 0 {
		return nil, nil
	}
	var images []Screenshot
	if err := services.Required(store, "report-images", &images); err != nil {
		return nil, err
	}
	var selected []Screenshot
	for _, preview := range draft.Screenshots {
		i := slices.IndexFunc(images, func(s Screenshot) bool { return s.Preview.ID == preview.ID })
		if i < 0 {
			return nil, services.ErrStorage
		}
		selected = append(selected, images[i])
	}
	return selected, validateImages(selected)
}

// RemoveImage quita una captura y cambia la clave, que invalida el consentimiento.
func RemoveImage(store services.Store, id string) (ipc.ReportDraft, error) {
	var none ipc.ReportDraft
	draft, err := LoadDraft(store)
	if err != nil {
		return none, err
	}
	if draft == nil {
		return none, services.ErrNotFound
	}
	images, err := LoadImages(store, *draft)
	if err != nil {
		return none, err
	}
	i := slices.IndexFunc(images, func(s Screenshot) bool { return s.Preview.ID == id })
	if i < 0 {
		return none, services.ErrNotFound
	}
	images = slices.Delete(images, i, i+1)
	draft.Screenshots = slices.DeleteFunc(draft.Screenshots, func(p ipc.ScreenshotPreview) bool { return p.ID == id })
	if draft.IdempotencyKey, err = newKey(); err != nil {
		return none, err
	}
	if err := store.Save("report-draft", *draft); err != nil {
		return none, err
	}
	if images == nil {
		images = []Screenshot{}
	}
	return *draft, store.Save("report-images", images)
}

// DraftRevision es la huella pública del borrador, para el control entre Hubs.
func DraftRevision(draft ipc.ReportDraft) string {
	return services.ContentHash([]byte(draft.IdempotencyKey))[:32]
}
