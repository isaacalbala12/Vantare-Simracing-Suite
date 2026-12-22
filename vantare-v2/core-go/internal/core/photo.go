package core

import "vantare/core/internal/domain"

// Photo es una copia de una foto con almacenamiento propio: rellenarla una y
// otra vez no reserva memoria cuando ya ha visto la parrilla más grande. Solo
// CopyFrom y su dueño escriben en ella.
type Photo struct {
	domain.Snapshot
	cars    []domain.Car // reserva de coches; cada plaza conserva sus listas
	classes []domain.Class
	player  domain.Player
	flags   []domain.Flag
}

// CopyFrom deja p igual que src sin compartir memoria modificable con él.
func (p *Photo) CopyFrom(src *domain.Snapshot) {
	p.Epoch, p.Sequence, p.Origin = src.Epoch, src.Sequence, src.Origin
	p.copyState(&src.State)
}

func (p *Photo) copyState(src *domain.State) {
	dst := &p.State
	dst.SourceState = src.SourceState
	dst.DrivingSituation = src.DrivingSituation
	dst.Capabilities = src.Capabilities
	dst.Session = src.Session

	dst.Flags.Level = src.Flags.Level
	dst.Flags.Value = keep(&p.flags, src.Flags.Value)

	n := len(src.Cars)
	if n > len(p.cars) {
		p.cars = append(p.cars, make([]domain.Car, n-len(p.cars))...)
		p.classes = append(p.classes, make([]domain.Class, n-len(p.classes))...)
	}
	for i := range src.Cars {
		from, to := &src.Cars[i], &p.cars[i]
		last, best, current := to.LastSectorsS, to.BestSectorsS, to.CurrentSectorsS
		*to = *from
		to.LastSectorsS = list(last, from.LastSectorsS)
		to.BestSectorsS = list(best, from.BestSectorsS)
		to.CurrentSectorsS = list(current, from.CurrentSectorsS)
		if from.Class != nil {
			p.classes[i] = *from.Class
			to.Class = &p.classes[i]
		}
	}
	dst.Cars = nil
	if src.Cars != nil {
		dst.Cars = p.cars[:n:n]
		if dst.Cars == nil {
			dst.Cars = []domain.Car{}
		}
	}

	dst.Player = nil
	if src.Player != nil {
		p.player = *src.Player
		dst.Player = &p.player
	}
}

// keep copia src en la reserva de buf y conserva la diferencia entre nil y
// lista vacía.
func keep[T any](buf *[]T, src []T) []T {
	*buf = list(*buf, src)
	if src == nil {
		return nil
	}
	return *buf
}

// list copia src sobre buf. Si src es nil devuelve buf vacía para no perder su
// capacidad (en el cable, nil y vacía se escriben igual dentro de un coche).
func list[T any](buf, src []T) []T {
	out := append(buf[:0], src...)
	if out == nil && src != nil {
		out = []T{}
	}
	return out
}
