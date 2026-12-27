//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installed es una instalación de mentira con su núcleo en marcha.
type installed struct {
	t                 *testing.T
	root, data, photo string
	generation        string
}

// run arranca el puente con un guion y devuelve el proceso.
func (i installed) run(script []step) (*exec.Cmd, chan error, *strings.Builder) {
	i.t.Helper()
	hub := filepath.Join(i.data, "VantareNative", "hub")
	encoded, err := json.Marshal(script)
	if err != nil {
		i.t.Fatal(err)
	}
	if err := os.MkdirAll(hub, 0o755); err != nil {
		i.t.Fatal(err)
	}
	for _, name := range []string{"cut", "answers.json"} {
		if err := os.Remove(filepath.Join(hub, name)); err != nil && !os.IsNotExist(err) {
			i.t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hub, "script.json"), encoded, 0o600); err != nil {
		i.t.Fatal(err)
	}
	host := exec.Command(filepath.Join(i.generation, "bin", "vantare-hub.exe"), "--control-stdin", "--pipe", i.photo,
		"--recordings-dir", filepath.Join(i.root, "recordings"))
	host.Env = append(os.Environ(), "VANTARE_NATIVE_DATA_ROOT="+i.data, "VANTARE_BOOT_TOKEN="+bootToken,
		"LOCALAPPDATA="+i.data, "APPDATA="+i.data)
	control, err := host.StdinPipe()
	if err != nil {
		i.t.Fatal(err)
	}
	i.t.Cleanup(func() { _ = control.Close() })
	stderr := &strings.Builder{}
	host.Stderr = stderr
	if err := host.Start(); err != nil {
		i.t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- host.Wait() }()
	return host, finished, stderr
}

func (i installed) answers() []answer {
	i.t.Helper()
	raw, err := os.ReadFile(filepath.Join(i.data, "VantareNative", "hub", "answers.json"))
	var answers []answer
	if err != nil || json.Unmarshal(raw, &answers) != nil {
		i.t.Fatal(err)
	}
	return answers
}

// Se mata el puente de verdad a mitad de una edición: al volver está todo menos,
// como mucho, el último instante.
func TestKillingTheBridgeKeepsTheStrategyDraft(t *testing.T) {
	if testing.Short() {
		t.Skip("compila el ejecutable")
	}
	root, generation := installation(t)
	i := installed{t: t, root: root, generation: generation, data: filepath.Join(generation, "data"),
		photo: fmt.Sprintf("vantare-cut-%d", os.Getpid())}
	core := exec.Command(filepath.Join(generation, "bin", coreImage), i.photo)
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = core.Process.Kill(); _ = core.Wait() }()

	fields := func(name string) string {
		return `{"class":"GT3","driverInitials":"PI","driverName":"Pilot","durationMinutes":"90",` +
			`"fuelCapacityLiters":"82","name":"` + name + `","pitTransitSeconds":"25","startAt":"","team":"",` +
			`"track":"Fuji","variantMode":"dry","variantName":"Base","variantNote":""}`
	}
	open := step{"strategy.open", json.RawMessage(`{"method":"strategy.open"}`)}
	create := step{"strategy.create", json.RawMessage(`{"method":"strategy.create","revision":"$REVISION",` +
		`"basePaceSeconds":"90.472","fuelPerLapLiters":"1.83","inputs":null,"fields":` + fields("Primera edicion") + `}`)}
	rename := step{"strategy.confirm", json.RawMessage(`{"method":"strategy.confirm","eventId":"$EVENT",` +
		`"strategyId":"$VARIANT","revision":"$REVISION","inputs":null,"fields":` + fields("Ultima edicion") + `}`)}
	draftsGlob := filepath.Join(i.data, "VantareNative", "hub", "strategy-draft-*.json")

	// Se mata nada más contestar, y con la última edición ya en disco.
	for _, settle := range []bool{false, true} {
		old, _ := filepath.Glob(draftsGlob)
		for _, path := range old {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		host, finished, stderr := i.run([]step{open, create, {"pause", json.RawMessage(`"Primera edicion"`)}, rename, {Method: "cut"}})
		cut := filepath.Join(i.data, "VantareNative", "hub", "cut")
		for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(time.Millisecond) {
			if _, err := os.Stat(cut); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("el guion no llega al corte", stderr.String())
			}
		}
		for _, a := range i.answers() {
			if strings.Contains(string(a.Body), `"kind":"failure"`) {
				t.Fatal(a.Method, string(a.Body))
			}
		}
		if settle {
			// Lo que tarda de verdad en estar en disco la última edición. El plazo
			// lo pone el disco (la escritura se vacía antes de darla por hecha).
			replied := time.Now()
			if !draftHolds(filepath.Join(i.data, "VantareNative", "hub"), "Ultima edicion", 30*time.Second) {
				t.Fatal("la última edición no llega al disco", stderr.String())
			}
			t.Log("la última edición está en disco a los", time.Since(replied))
		}
		if err := host.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		<-finished
		host, finished, stderr = i.run([]step{open})
		select {
		case err := <-finished:
			if err != nil {
				t.Fatal(err, stderr.String())
			}
		case <-time.After(60 * time.Second):
			_ = host.Process.Kill()
			t.Fatal("no se cierra", stderr.String())
		}
		answers := i.answers()
		got := string(answers[1].Body)
		last := strings.Contains(got, "Ultima edicion")
		t.Logf("con la última edición en disco=%v, recuperada=%v", settle, last)
		if !strings.Contains(got, `"dirty":true`) || !last && !strings.Contains(got, "Primera edicion") {
			t.Fatal("se ha perdido el borrador", settle, got)
		}
		if settle && !last {
			t.Error("estaba en disco y no vuelve")
		}
	}
}

// draftHolds espera a que el borrador en disco lleve text.
func draftHolds(hub, text string, limit time.Duration) bool {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		paths, _ := filepath.Glob(filepath.Join(hub, "strategy-draft-*.json"))
		for _, path := range paths {
			if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), text) {
				return true
			}
		}
	}
	return false
}
