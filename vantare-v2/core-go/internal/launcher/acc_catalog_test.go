package launcher

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func TestDocumentsFromBeforeAccStillOpenAndOnlyStoreItWhenUsed(t *testing.T) {
	old := FreshInstall()
	old.Apps = old.Apps[:0]
	for _, app := range DefaultDocument().Apps {
		if app.ID != "acc" {
			old.Apps = append(old.Apps, app)
		}
	}
	data, err := old.Bytes()
	if err != nil || bytes.Contains(data, []byte(`"acc"`)) {
		t.Fatal(err)
	}
	document, err := DocumentFromBytes(data)
	if err != nil || document.app("acc") == nil || document.Apps[1].ID != "acc" {
		t.Fatal("un documento anterior no abre con ACC", err)
	}
	if again, err := document.Bytes(); err != nil || !bytes.Equal(again, data) {
		t.Fatal("sin usar ACC el documento cambia", err)
	}
	document.Profiles[0].Steps[0].AppID = "acc"
	data, err = document.Bytes()
	if err != nil || !bytes.Contains(data, []byte(`"id": "acc"`)) {
		t.Fatal("el perfil con ACC no se guarda", err)
	}
	if reopened, err := DocumentFromBytes(data); err != nil || len(reopened.Apps) != len(document.Apps) {
		t.Fatal(err)
	}
}

func TestAccIsDetectedFromItsSteamManifest(t *testing.T) {
	root := t.TempDir()
	file(t, root, "steamapps/appmanifest_805550.acf",
		`"AppState" { "appid" "805550" "StateFlags" "4" "installdir" "Assetto Corsa Competizione" }`)
	file(t, root, "steamapps/common/Assetto Corsa Competizione/AC2/Binaries/Win64/AC2-Win64-Shipping.exe", "MZ")
	found := Scan(DefaultDocument().Apps, Sources{SteamRoots: []string{root}})
	app := found.App("acc")
	if app == nil || !app.Availability.Installed || filepath.Base(app.Executable) != "AC2-Win64-Shipping.exe" {
		t.Fatalf("%+v", app)
	}
	if !IsGame("acc") || !IsGame("lmu") || IsGame("obs") {
		t.Fatal("juegos")
	}
}

func TestAFullDocumentFromBeforeAccStillOpensAndSaves(t *testing.T) {
	full := DefaultDocument()
	full.Apps = slices.DeleteFunc(full.Apps, func(a App) bool { return a.ID == "acc" })
	executable := `C:\QA\a.exe`
	for n := len(full.Apps); n < 256; n++ {
		full.Apps = append(full.Apps, App{ID: fmt.Sprintf("custom:%d", n), Name: "QA", Executable: &executable})
	}
	data, err := full.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	document, err := DocumentFromBytes(data)
	if err != nil {
		t.Fatal("con 256 aplicaciones no abre", err)
	}
	document.Profiles = append(document.Profiles, NewProfile("p", "P"))
	document.Profiles[0].Steps = []Step{{AppID: "acc"}}
	if err := document.Validate(); err != nil {
		t.Fatal("no se puede guardar con ACC", err)
	}
	if data, err = document.Bytes(); err != nil {
		t.Fatal(err)
	}
	if _, err := DocumentFromBytes(data); err != nil {
		t.Fatal("lo guardado no vuelve a abrir", err)
	}
	document.Apps = append(document.Apps, App{ID: "custom:999", Name: "QA", Executable: &executable})
	if document.Validate() == nil {
		t.Fatal("el tope ha dejado de existir")
	}
}
