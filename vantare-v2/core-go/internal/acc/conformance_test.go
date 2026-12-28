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

// TestAdapterMatchesRust compara foto a foto. Con ACC_ORACULO=<fichero con un
// SHA-256 por observación de Rust> dice además cuáles difieren y las escribe.
func TestAdapterMatchesRust(t *testing.T) {
	var want *bufio.Scanner
	oracle := os.Getenv("ACC_ORACULO")
	if oracle != "" {
		file, err := os.Open(oracle)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		want = bufio.NewScanner(file)
	}
	replay := openCorpus(t)
	total := sha256.New()
	var line []byte
	count, different := 0, 0
	for _, more := replay.NextRecordedAt(); more; _, more = replay.NextRecordedAt() {
		o, ok, err := replay.Poll(121 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			continue
		}
		count++
		snapshot := domain.Snapshot{Origin: o.Origin, State: o.State}
		line = ipc.AppendSnapshot(line[:0], &snapshot, ipc.All())
		total.Write(line)
		total.Write([]byte{'\n'})
		if want != nil {
			sum := sha256.Sum256(line)
			if !want.Scan() || want.Text() != hex.EncodeToString(sum[:]) {
				different++
				if different <= 3 {
					path := oracle + ".go." + strconv.Itoa(count) + ".json"
					t.Errorf("observación %d distinta: %s", count, path)
					_ = os.WriteFile(path, line, 0o600)
				}
			}
		}
	}
	if want != nil {
		t.Logf("%d observaciones comparadas, %d distintas", count, different)
	}
	if count != observations || replay.Discarded() != 3 {
		t.Fatalf("observaciones %d, descartadas %d", count, replay.Discarded())
	}
	if got := hex.EncodeToString(total.Sum(nil)); got != rustAdapterSHA256 {
		t.Fatalf("SHA-256 de las observaciones: %s", got)
	}
}
