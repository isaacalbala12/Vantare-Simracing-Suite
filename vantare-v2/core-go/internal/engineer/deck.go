package engineer

import (
	"math/rand/v2"
	"slices"
)

// deck son las variantes que le quedan a un aviso antes de volver a barajar.
type deck struct {
	order [Variants]uint8
	n     uint8
	last  uint8 // la última gastada: no abre la tanda siguiente
}

// decks reparte las variantes: se agotan antes de repetir.
type decks struct {
	random            *rand.Rand
	windowRandom      *rand.Rand
	refuelRandom      *rand.Rand
	practiceRandom    *rand.Rand
	missedEntryRandom *rand.Rand
	of                [len(intents)]deck
}

func newDecks(seed uint64) decks {
	return decks{
		random: rand.New(rand.NewPCG(seed, 0)), windowRandom: rand.New(rand.NewPCG(seed, 1)),
		refuelRandom: rand.New(rand.NewPCG(seed, 2)), practiceRandom: rand.New(rand.NewPCG(seed, 3)),
		missedEntryRandom: rand.New(rand.NewPCG(seed, 4)),
	}
}

// first es la primera de la tanda que puede salir: ni fuera de skip ni la última,
// y si se puede con otro texto. Un texto que ocupa más de la mitad de lo que
// queda va ya, o acabaría saliendo dos veces seguidas.
func (d *deck) first(intent Intent, skip uint8) (uint8, bool) {
	texts := &intents[intent].es
	var last string
	if d.last != 0 {
		last = texts[d.last-1]
	}
	var other, same uint8
	for _, v := range d.order[:d.n] {
		switch {
		case skip&(1<<v) != 0 || v == d.last:
		case texts[v-1] == last:
			same = v
		default:
			takes := 0
			for _, w := range d.order[:d.n] {
				if texts[w-1] == texts[v-1] {
					takes++
				}
			}
			if 2*takes > int(d.n) {
				return v, true
			}
			if other == 0 {
				other = v
			}
		}
	}
	if other != 0 {
		return other, true
	}
	return same, same != 0
}

// peek dice qué variante toca sin gastarla, fuera de las de skip (un bit por
// número); false si skip las quita todas. La respuesta no cambia hasta spend.
func (s *decks) peek(intent Intent, skip uint8) (uint8, bool) {
	d := &s.of[intent]
	if v, ok := d.first(intent, skip); ok {
		return v, true
	}
	for i := range d.order {
		d.order[i] = uint8(i + 1)
	}
	random := s.random
	switch {
	case intent.windowAdvice():
		random = s.windowRandom
	case intent == PitExitNoRefuel:
		random = s.refuelRandom
	case intent.missedEntry():
		random = s.missedEntryRandom
	case intent.fuelEnergy():
		random = s.practiceRandom
	}
	random.Shuffle(int(intent.takes()), func(i, j int) { d.order[i], d.order[j] = d.order[j], d.order[i] })
	d.n = intent.takes()
	if v, ok := d.first(intent, skip); ok {
		return v, true
	}
	// Solo queda la última: repetirla es mejor que callar.
	return d.last, d.last != 0 && skip&(1<<d.last) == 0
}

// left son las que quedan de la tanda y pueden salir ahora; si las hay con otro
// texto que la última, solo esas.
func (s *decks) left(intent Intent) (order [Variants]uint8, n int) {
	d, texts := &s.of[intent], &intents[intent].es
	for _, repeat := range []bool{false, true} {
		for _, v := range d.order[:d.n] {
			if v != d.last && (repeat || d.last == 0 || texts[v-1] != texts[d.last-1]) {
				order[n], n = v, n+1
			}
		}
		if n > 0 {
			break
		}
	}
	return order, n
}

// spend gasta la variante que ha sonado o salido escrita.
func (s *decks) spend(intent Intent, variant uint8) {
	d := &s.of[intent]
	if i := slices.Index(d.order[:d.n], variant); i >= 0 {
		copy(d.order[i:d.n], d.order[i+1:d.n])
		d.n--
	}
	d.last = variant
}
