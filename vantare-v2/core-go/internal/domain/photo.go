package domain

// Photo es una copia de una foto con almacenamiento propio: rellenarla una y
// otra vez no reserva memoria cuando ya ha visto la parrilla más grande. Solo
// CopyFrom y su dueño escriben en ella.
type Photo struct {
	Snapshot
	cars    []Car // reserva de coches; cada plaza conserva sus listas
	classes []Class
	player  Player
	flags   []Flag
}

// CopyFrom deja p igual que src sin compartir memoria modificable con él.
func (p *Photo) CopyFrom(src *Snapshot) {
	p.Epoch, p.Sequence, p.Origin = src.Epoch, src.Sequence, src.Origin
	p.CopyState(&src.State)
}

// CopyState copia solo el estado; la revisión y el origen los pone el dueño.
func (p *Photo) CopyState(src *State) {
	dst := &p.State
	dst.SourceState = src.SourceState
	dst.DrivingSituation = src.DrivingSituation
	dst.Capabilities = src.Capabilities
	dst.Session = src.Session

	dst.Flags.Level = src.Flags.Level
	dst.Flags.Value = keepCopy(&p.flags, src.Flags.Value)

	n := len(src.Cars)
	if n > len(p.cars) {
		p.cars = append(p.cars, make([]Car, n-len(p.cars))...)
		p.classes = append(p.classes, make([]Class, n-len(p.classes))...)
	}
	for i := range src.Cars {
		from, to := &src.Cars[i], &p.cars[i]
		last, best, current := to.LastSectorsS, to.BestSectorsS, to.CurrentSectorsS
		*to = *from
		to.LastSectorsS = copyList(last, from.LastSectorsS)
		to.BestSectorsS = copyList(best, from.BestSectorsS)
		to.CurrentSectorsS = copyList(current, from.CurrentSectorsS)
		if from.Class != nil {
			p.classes[i] = *from.Class
			to.Class = &p.classes[i]
		}
	}
	dst.Cars = nil
	if src.Cars != nil {
		dst.Cars = p.cars[:n:n]
		if dst.Cars == nil {
			dst.Cars = []Car{}
		}
	}

	p.SetPlayer(src.Player)
}

// SetPlayer guarda en p una copia del jugador; sus listas siguen siendo las de src.
func (p *Photo) SetPlayer(src *Player) {
	p.State.Player = nil
	if src != nil {
		p.player = *src
		p.State.Player = &p.player
	}
}

// keepCopy copia src en la reserva de buf y conserva la diferencia entre nil y
// lista vacía.
func keepCopy[T any](buf *[]T, src []T) []T {
	*buf = copyList(*buf, src)
	if src == nil {
		return nil
	}
	return *buf
}

// copyList copia src sobre buf. Si src es nil devuelve buf vacía para no perder su
// capacidad (en el cable, nil y vacía se escriben igual dentro de un coche).
func copyList[T any](buf, src []T) []T {
	out := append(buf[:0], src...)
	if out == nil && src != nil {
		out = []T{}
	}
	return out
}
