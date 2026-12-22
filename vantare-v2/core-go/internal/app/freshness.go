// Registro local de transiciones de frescura (ipc/src/freshness.rs): una línea
// por cambio, sin telemetría ni identidad del piloto. Fallar al escribirlo nunca
// cambia la frescura ni detiene la adquisición.

package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

type freshness struct {
	source            domain.SourceState
	inputs, positions domain.Capability
}

func freshnessState(s *domain.Snapshot) freshness {
	return freshness{s.State.SourceState, s.State.Capabilities.DriverInputs, s.State.Capabilities.Positions}
}

var (
	sourceStates = [...]string{"Waiting", "Live", "Paused", "Stale", "Lost"}
	capabilities = [...]string{"Unsupported", "Supported", "WithData", "Fresh"}
	sourceKinds  = [...]string{"Live", "Replay"}
)

func logTransition(component string, previous freshness, s *domain.Snapshot, reason, detail string) {
	current := freshnessState(s)
	if current.source == domain.SourceStateLive && domain.PlayerClockFrozen(s) && previous.inputs != current.inputs {
		reason = domain.ReasonPlayerClockFrozen.Text()
	}
	if detail == "" {
		detail = "sin detalle del adaptador"
	}
	sourceTime := "None"
	if s.Origin.HasSourceTime {
		sourceTime = s.Origin.SourceTime.String()
	}
	line := fmt.Sprintf("%d pid=%d %s %s->%s inputs=%s->%s positions=%s->%s epoch=%d seq=%d source=%s/%s source_time=%s received_at=%s reason=%s detail=%s\n",
		time.Now().Unix(), os.Getpid(), component,
		sourceStates[previous.source], sourceStates[current.source],
		capabilities[previous.inputs], capabilities[current.inputs],
		capabilities[previous.positions], capabilities[current.positions],
		s.Epoch, s.Sequence, s.Origin.Source.Simulator, sourceKinds[s.Origin.Source.Kind],
		sourceTime, s.Origin.ReceivedAt, reason, detail)
	_, _ = io.WriteString(os.Stderr, line) // sin consola no hay donde avisar
	if err := appendLog(line); err != nil {
		fmt.Fprintln(os.Stderr, "registro de frescura:", err)
	}
}

func logRoot() (string, error) {
	if os.Getenv("VANTARE_NATIVE_DATA_ROOT") == "" && os.Getenv("LOCALAPPDATA") == "" {
		return filepath.Join(os.TempDir(), "Vantare", "native", "logs"), nil
	}
	root, err := ipc.RootFromEnv()
	if err != nil {
		return "", err
	}
	return root.Logs(), nil
}

func appendLog(line string) error {
	dir, err := logRoot()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, "freshness.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(line)
	return errors.Join(err, file.Close())
}
