package report

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/triage"
)

// packets da un registro distinto en cada recogida, como el de verdad.
func packets(t *testing.T) Collect {
	return func(body triage.Body) (ipc.TriagePacket, error) {
		content := `[{"level":"ERROR","module":"services","relative_ms":100}]`
		id, err := services.RandomID()
		if err != nil {
			t.Fatal(err)
		}
		p := ipc.TriagePacket{ID: id[:8] + "-" + id[8:12] + "-4" + id[13:16] + "-8" + id[17:20] + "-" + id[20:32],
			Title: triage.LocalText, Body: triage.LocalText,
			Context:     []byte(`{"app_channel":"testers","consent":{"version":"triage-v2","items":["app_log"],"accepted_at":"2026-12-27T00:00:00Z"}}`),
			Attachments: []ipc.TriageAttachment{{Kind: "app_log", Content: content, Sha256: services.ContentHash([]byte(content))}}}
		_, err = body(&p)
		return p, err
	}
}

func prepareWithLog(t *testing.T, r *Reports, q *bridge.Request, d ipc.ReportDraft) ipc.ReportPreview {
	p, err := r.Prepare(q, d, env, nil, packets(t))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func suggestion() ipc.ReportFields {
	f := fields
	f.ContextText = "Tipo: Sugerencia\nprosa privada D"
	return f
}

func TestReportAndLogAreOneRequestAndOneReceipt(t *testing.T) {
	s, store := Start(t, Reply{200, granted}, Reply{200, receipt}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	preview := prepareWithLog(t, r, q, draft(t, store, suggestion()))
	if preview.Log == nil || !strings.Contains(preview.Payload, "prosa privada C") || !strings.Contains(preview.Payload, `"p_kind": "idea"`) {
		t.Fatal(preview)
	}
	_, state, err := r.Send(q, preview.ID, store)
	if err != nil || state != ipc.DraftStateCleared {
		t.Fatal(state, err)
	}
	sent := s.Requests()
	if len(sent) != 2 {
		t.Fatal("una sola petición de informe", len(sent))
	}
	var body struct {
		ReportID    string `json:"report_id"`
		Title, Body string
		Variant     string
		Report      map[string]string
		Attachments []ipc.TriageAttachment
	}
	if err := json.Unmarshal([]byte(sent[1].Body), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"app_version": "1.2.3", "os_family": "windows", "os_version": "Windows 11", "module": "hub", "kind": "idea"}
	if body.Variant != "triage" || body.ReportID != preview.Log.Packet.ID || len(body.Report) != len(want) ||
		len(body.Attachments) != 1 || body.Attachments[0] != preview.Log.Packet.Attachments[0] ||
		body.Title != "prosa privada C" || body.Body != written {
		t.Fatal(sent[1].Body)
	}
	for key, value := range want {
		if body.Report[key] != value {
			t.Error(key, body.Report[key])
		}
	}
	// Recibido, ni el registro ni el texto se quedan guardados.
	if saved := string(store.Docs["report-attempt"]); strings.Contains(saved, "app_log") || strings.Contains(saved, "privada") {
		t.Error("conservado", saved)
	}
}

func TestRetryingWithALogRepeatsTheSameRequest(t *testing.T) {
	s, store := Start(t, Reply{200, granted}, Reply{503, "{}"}, Reply{503, "{}"}, Reply{200, receipt}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	d := draft(t, store, fields)
	first := prepareWithLog(t, r, q, d)
	_, _, err := r.Send(q, first.ID, store)
	IsErr(t, err, services.ErrUncertain)
	// Tras reiniciar: por «pendiente» y volviendo a revisar, con y sin registro.
	r = restored(t, store)
	retry, err := r.PrepareRetry(q, "testers")
	if err != nil || retry.Log == nil || retry.Digest != first.Digest {
		t.Fatal("se enseña el mismo registro", err)
	}
	_, _, err = r.Send(q, retry.ID, store)
	IsErr(t, err, services.ErrUncertain)
	for _, collect := range []Collect{packets(t), nil} {
		again, err := r.Prepare(q, d, env, nil, collect)
		if err != nil || !again.Retry || again.Digest != first.Digest {
			t.Fatal("se revisa lo que pudo llegar", err)
		}
		retry = again
	}
	if _, _, err = r.Send(q, retry.ID, store); err != nil {
		t.Fatal(err)
	}
	sent := s.Requests()
	if len(sent) != 4 || sent[1].Body != sent[2].Body || sent[2].Body != sent[3].Body {
		t.Fatal("reintento exacto", len(sent))
	}
}

// Un rechazo deja corregir; el registro nuevo no puede chocar con la clave vieja.
func TestAfterARejectionTheLogTravelsWithItsOwnKey(t *testing.T) {
	s, store := Start(t, Reply{200, granted}, Reply{403, "{}"}, Reply{403, "{}"}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	d := draft(t, store, fields)
	keys := map[string]bool{}
	for i := range 2 {
		preview := prepareWithLog(t, r, q, d)
		_, _, err := r.Send(q, preview.ID, store)
		IsErr(t, err, services.ErrDenied)
		var body struct {
			Key string `json:"idempotency_key"`
		}
		_ = json.Unmarshal([]byte(s.Requests()[i+1].Body), &body)
		keys[body.Key] = true
	}
	if len(keys) != 2 {
		t.Fatal(keys)
	}
}

func TestAnEditAfterReviewingRevokesReportAndLog(t *testing.T) {
	s, store := Start(t, Reply{200, granted}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	preview := prepareWithLog(t, r, q, draft(t, store, fields))
	draft(t, store, suggestion())
	_, _, err := r.Send(q, preview.ID, store)
	IsErr(t, err, services.ErrCanceled)
	// Sin registro no hay informe a medias.
	failed := errors.New("sin registro")
	_, err = r.Prepare(q, draft(t, store, fields), env, nil, func(triage.Body) (ipc.TriagePacket, error) { return ipc.TriagePacket{}, failed })
	IsErr(t, err, failed)
	if len(s.Requests()) != 1 {
		t.Fatal("nada enviado")
	}
}

// Un registro guardado que ya no cuadra se aparta; no se envía.
func TestATamperedStoredLogIsNotSent(t *testing.T) {
	s, store := Start(t, Reply{200, granted}, Reply{503, "{}"}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	_, _, err := r.Send(q, prepareWithLog(t, r, q, draft(t, store, fields)).ID, store)
	IsErr(t, err, services.ErrUncertain)
	store.Docs["report-attempt"] = []byte(strings.Replace(string(store.Docs["report-attempt"]), "ERROR", "OTROS", 1))
	if r := restored(t, store); r.attempt != nil || len(store.Aside) != 1 {
		t.Fatal("cuarentena")
	}
}

// fakeObserve evita abrir powershell.exe en pruebas que no comprueban la captura real.
// Triage.observe es privado para no abrir esa puerta en el código de producto.
func fakeObserve(t *testing.T, log *triage.Triage) {
	t.Helper()
	field := reflect.ValueOf(log).Elem().FieldByName("observe")
	if !field.IsValid() {
		t.Fatal("triage.Triage no tiene el campo observe")
	}
	fake := reflect.MakeFunc(field.Type(), func([]reflect.Value) []reflect.Value {
		seen := reflect.New(field.Type().Out(0)).Elem()
		seen.FieldByName("System").Set(reflect.ValueOf(map[string]any{}))
		seen.FieldByName("Game").SetString("none")
		return []reflect.Value{seen, reflect.Zero(field.Type().Out(1))}
	})
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Set(fake)
}

func TestTheWholeEnvelopeFitsTheRequestLimit(t *testing.T) {
	var log triage.Triage
	fakeObserve(t, &log)
	for range 2000 {
		log.Record(100, true, "request")
	}
	// El texto más largo que se admite también cuenta.
	payload := &submission{Channel: "testers", ActionText: strings.Repeat("\"", 80), ObservedText: strings.Repeat("\"", bodyMax),
		AppVersion: "1.2.3", OSFamily: osFamily, OSVersion: strings.Repeat("9", 64), Module: "telemetry_analysis", Kind: "idea"}
	build := payload.withLog
	packet, err := log.Collect("testers", triage.ReportItems[1:], 100, build)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := build(&packet)
	data, _ := jsonx.Marshal(body)
	if len(data) > services.RequestLimit || body.Report == nil {
		t.Fatal(len(data))
	}
}
