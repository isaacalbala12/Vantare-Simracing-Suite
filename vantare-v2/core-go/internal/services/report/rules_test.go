package report

import (
	"strings"
	"testing"

	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
	. "vantare/core/internal/services/servicestest"
)

// Cambiar solo la prosa, con la misma clave, también invalida lo consentido.
func TestAnyDraftChangeRevokesTheConsent(t *testing.T) {
	s, store := Start(t, Reply{200, granted}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	d := draft(t, store, fields)
	preview := prepare(t, r, q, d)
	d.Fields.ActionText = "otra prosa"
	if err := store.Save("report-draft", d); err != nil {
		t.Fatal(err)
	}
	_, _, err := r.Send(q, preview.ID, store)
	IsErr(t, err, services.ErrCanceled)
}

// Un informe autenticado no revela el identificador de las estadísticas.
func TestTheReportIdentifierIsNotTheUsageOne(t *testing.T) {
	root := t.TempDir()
	usage, err := diagnostics.AnonymousID(root)
	if err != nil {
		t.Fatal(err)
	}
	line, err := installation(root, "testers")
	if err != nil || strings.Contains(line, usage) {
		t.Fatal(line, err)
	}
}
