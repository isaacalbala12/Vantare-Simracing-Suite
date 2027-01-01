package acc

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

const corpus = "../../../testdata/acc/acc-sesion-udp-20260929.tar.gz"

// rustAdapterSHA256 son los DTO de todas las observaciones del adaptador de
// Rust, sin núcleo, cada uno con su salto de línea. Lo genera la referencia
// (native/runtime/src/adapter/acc) sobre la misma captura: open_acc_replay,
// Snapshot{origin, state} y vantare_ipc::snapshot_to_json.
const (
	rustAdapterSHA256 = "6ecd48cc21c71e864de656944fc367cc35eac95f291d43ac4639c5903c5330cc"
	observations      = 190_308
)

func openCorpus(t testing.TB) *Replay {
	t.Helper()
	r, err := OpenReplay(corpus)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// oracle son los SHA-256 por observación de la referencia Rust; vacío si no hay
// fichero.
type oracle struct {
	path string
	want *bufio.Scanner
}

func oracleLines(t testing.TB, variable string) oracle {
	t.Helper()
	path := os.Getenv(variable)
	if path == "" {
		return oracle{}
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return oracle{path, bufio.NewScanner(file)}
}

// check devuelve 1 si la observación difiere, y escribe las tres primeras.
func (o oracle) check(t testing.TB, count int, line []byte, before int) int {
	t.Helper()
	if o.want == nil {
		return 0
	}
	sum := sha256.Sum256(line)
	if o.want.Scan() && o.want.Text() == hex.EncodeToString(sum[:]) {
		return 0
	}
	if before < 3 {
		path := o.path + ".go." + strconv.Itoa(count) + ".json"
		t.Errorf("observación %d distinta: %s", count, path)
		_ = os.WriteFile(path, line, 0o600)
	}
	return 1
}

// withoutVehicle es la única diferencia declarada con Rust: allí el coche queda
// vacío y aquí lo pone el byte de modelo del broadcasting. Devuelve cuántos.
func withoutVehicle(t testing.TB, state *domain.State) int {
	t.Helper()
	named := 0
	for i := range state.Cars {
		if name := state.Cars[i].Vehicle; name != "" {
			if !isModel(name) {
				t.Fatalf("modelo fuera de la tabla: %q", name)
			}
			state.Cars[i].Vehicle = ""
			named++
		}
	}
	return named
}

// withoutTank es la segunda diferencia declarada: Rust no publicaba el
// depósito. En la captura real son 62 L de 120.
func withoutTank(t testing.TB, state *domain.State) {
	t.Helper()
	if state.Player == nil {
		return
	}
	f := &state.Player.Fuel
	if f.LevelL.Level != domain.QualityUnavailable && f.LevelL.Value != 62 ||
		f.CapacityL.Level != domain.QualityUnavailable && f.CapacityL.Value != 120 {
		t.Fatalf("depósito %+v de %+v", f.LevelL, f.CapacityL)
	}
	f.LevelL, f.CapacityL = domain.Quality[float64]{}, domain.Quality[float64]{}
}

func isModel(name string) bool {
	for _, known := range carModels {
		if known == name {
			return true
		}
	}
	return false
}

// TestAdapterMatchesRust compara foto a foto. Con ACC_ORACULO=<fichero con un
// SHA-256 por observación de Rust> dice además cuáles difieren y las escribe.
func TestAdapterMatchesRust(t *testing.T) {
	AsRust(t)
	want := oracleLines(t, "ACC_ORACULO")
	replay := openCorpus(t)
	total := sha256.New()
	var line []byte
	count, different, named := 0, 0, 0
	for _, more := replay.NextRecordedAt(); more; _, more = replay.NextRecordedAt() {
		o, ok, err := replay.Poll(121 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			continue
		}
		count++
		named += withoutVehicle(t, &o.State)
		withoutTank(t, &o.State)
		snapshot := domain.Snapshot{Origin: o.Origin, State: o.State}
		line = ipc.AppendSnapshot(line[:0], &snapshot, ipc.All())
		total.Write(line)
		total.Write([]byte{'\n'})
		different += want.check(t, count, line, different)
	}
	t.Logf("%d observaciones, %d distintas de Rust, %d coches con modelo", count, different, named)
	if named == 0 {
		t.Fatal("la captura trae modelos y ningún coche los lleva")
	}
	if count != observations || replay.Discarded() != 3 {
		t.Fatalf("observaciones %d, descartadas %d", count, replay.Discarded())
	}
	if got := hex.EncodeToString(total.Sum(nil)); got != rustAdapterSHA256 {
		t.Fatalf("SHA-256 de las observaciones: %s", got)
	}
}
