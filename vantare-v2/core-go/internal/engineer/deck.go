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
	random *rand.Rand
	of     [len(intents)]deck
}

func newDecks(seed uint64) decks { return decks{random: rand.New(rand.NewPCG(seed, 0))} }

func (d *deck) first(skip uint8) (uint8, bool) {
	for _, v := range d.order[:d.n] {
		if skip&(1<<v) == 0 && v != d.last {
			return v, true
		}
	}
	return 0, false
}

// peek dice qué variante toca sin gastarla, fuera de las de skip (un bit por
// número); false si skip las quita todas. La respuesta no cambia hasta spend.
func (s *decks) peek(intent Intent, skip uint8) (uint8, bool) {
	d := &s.of[intent]
	if v, ok := d.first(skip); ok {
		return v, true
	}
	for i := range d.order {
		d.order[i] = uint8(i + 1)
	}
	s.random.Shuffle(Variants, func(i, j int) { d.order[i], d.order[j] = d.order[j], d.order[i] })
	d.n = Variants
	if v, ok := d.first(skip); ok {
		return v, true
	}
	// Solo queda la última: repetirla es mejor que callar.
	return d.last, d.last != 0 && skip&(1<<d.last) == 0
}

// left son las que quedan de la tanda y pueden salir ahora.
func (s *decks) left(intent Intent) (order [Variants]uint8, n int) {
	d := &s.of[intent]
	for _, v := range d.order[:d.n] {
		if v != d.last {
			order[n], n = v, n+1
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
