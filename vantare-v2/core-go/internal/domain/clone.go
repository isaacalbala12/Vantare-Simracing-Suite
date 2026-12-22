package domain

import "slices"

// Clone copia en profundidad: la copia se puede modificar sin tocar el original
// (equivale a State::clone de Rust).
func (s *State) Clone() State {
	out := *s
	out.Flags.Value = slices.Clone(s.Flags.Value)
	out.Cars = slices.Clone(s.Cars)
	for i := range out.Cars {
		c := &out.Cars[i]
		if c.Class != nil {
			class := *c.Class
			c.Class = &class
		}
		c.LastSectorsS = slices.Clone(c.LastSectorsS)
		c.BestSectorsS = slices.Clone(c.BestSectorsS)
		c.CurrentSectorsS = slices.Clone(c.CurrentSectorsS)
	}
	if s.Player != nil {
		player := *s.Player
		out.Player = &player
	}
	return out
}

func (s *Snapshot) Clone() Snapshot {
	out := *s
	out.State = s.State.Clone()
	return out
}
