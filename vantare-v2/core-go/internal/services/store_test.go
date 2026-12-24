package services_test

import (
	"errors"
	"testing"

	"vantare/core/internal/services"
	"vantare/core/internal/services/servicestest"
)

// Solo cachés y sesión se recuperan a ausencia; los documentos duraderos y los
// desconocidos se rechazan sin tocarlos (storage.rs, document_class).
func TestRecoverNeverMovesDurableDocuments(t *testing.T) {
	for name, recoverable := range map[string]bool{
		"account": true, "oauth-metadata": true, "account-profile": true, "roadmap": true, "report-attempt": true,
		"binding": false, "authority": false, "authority-recovery": false, "report-draft": false,
		"report-images": false, "pilot-profile": false, "license-candidate": false,
		"license-transfer-pending": false, "buy-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa": false,
		"unknown-document": false,
	} {
		store := servicestest.NewStore()
		store.Docs[name] = []byte("dañado")
		var into bool
		found, err := services.Recover(store, name, 9, &into, nil)
		_, kept := store.Docs[name]
		if found || kept == recoverable || recoverable && err != nil || !recoverable && !errors.Is(err, services.ErrStorage) {
			t.Errorf("%s: found=%v err=%v conservado=%v", name, found, err, kept)
		}
	}
}
