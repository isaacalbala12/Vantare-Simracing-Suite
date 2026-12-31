package engineer

import (
	"time"

	"vantare/core/internal/domain"
)

// maxFactAge es lo que puede haber pasado desde un hecho de boxes para que aún
// se diga. Se mide en tiempo: las fotos salen a 120 por segundo en LMU y cada
// 5 ms en ACC, y solo si hay cambios, así que contarlas no dice cuánto hace.
const (
	maxFactAge = 5 * time.Second
	markEvery  = 100 * time.Millisecond
	markCount  = 64 // 6,4 s: más que maxFactAge
)

type mark struct {
	sequence uint64
	received time.Duration
}

// marks apunta cuándo recibió el núcleo las fotos vistas. El hecho no trae hora,
// solo el número de su foto: es posterior a la última marca que no la supera.
type marks struct {
	epoch   uint64
	ring    [markCount]mark
	next, n int
}

func (m *marks) see(snapshot *domain.Snapshot) {
	if snapshot.Epoch != m.epoch {
		m.epoch, m.next, m.n = snapshot.Epoch, 0, 0
	}
	at := mark{snapshot.Sequence, snapshot.Origin.ReceivedAt}
	if m.n > 0 && at.received-m.ring[(m.next+markCount-1)%markCount].received < markEvery {
		return
	}
	m.ring[m.next] = at
	m.next, m.n = (m.next+1)%markCount, min(m.n+1, markCount)
}

// recent dice si lo de la foto sequence puede tener maxFactAge o menos vista
// desde snapshot. Sin ninguna marca anterior (la radio empieza, o el núcleo
// estrena época) no se sabe cuánto hace: se calla.
//
// Límite conocido: tras un corte de más de maxFactAge, un paso por boxes recién
// ocurrido se calla también, porque su edad cuenta desde la última foto de antes
// del corte. Para saberlo haría falta que el hecho trajera su hora.
func (m *marks) recent(sequence uint64, snapshot *domain.Snapshot) bool {
	if sequence >= snapshot.Sequence {
		return true
	}
	for i := 1; i <= m.n; i++ {
		if at := m.ring[(m.next+markCount-i)%markCount]; at.sequence <= sequence {
			return snapshot.Origin.ReceivedAt-at.received <= maxFactAge
		}
	}
	return false
}
