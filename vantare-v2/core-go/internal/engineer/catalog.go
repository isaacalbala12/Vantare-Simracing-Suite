package engineer

import "time"

// Variants es cuántas grabaciones hay de cada aviso en español; dos pueden
// decir el mismo texto.
const Variants = 5

// Clases de aviso según lo que se pierde al callarlo. Las usan la pelea, los
// momentos de poca charla y el ajuste Poco/Normal/Mucho.
const (
	classCompany   uint8 = iota // charla: entrar y salir de boxes
	classMedium                 // medio depósito
	classImportant              // una decisión: quedan litros
	classSafety                 // coches al lado, banderas y limitador: nunca se calla
)

type intentSpec struct {
	key      string
	priority uint8
	class    uint8
	ttl      time.Duration
	es       [Variants]string // las grabadas, con su puntuación
	other    [3]string        // en, it, pt-BR: un texto y sin voz
}

var intents = [...]intentSpec{
	PitEntry: {"pitstops.entry", 0, classCompany, 10 * time.Second,
		[Variants]string{"Entrando en boxes", "Entrando en boxes", "Te vemos entrar", "Te vemos entrar", "Ya estás en boxes"},
		[3]string{"Entering the pits", "Ingresso ai box", "Entrando nos boxes"}},
	PitExit: {"pitstops.exit", 0, classCompany, 10 * time.Second,
		[Variants]string{"Fuera de boxes", "Fuera de boxes", "Ya estás fuera", "De vuelta en pista", "Venga vamos"},
		[3]string{"Leaving the pits", "Uscita dai box", "Saindo dos boxes"}},
	FuelOne: {"fuel.low_1l", 1, classImportant, 20 * time.Second,
		[Variants]string{"Te queda un litro", "Te queda un litro", "Queda un litro", "Solo te queda un litro", "Estás en el último litro"},
		[3]string{"One litre remaining", "Rimane un litro", "Resta um litro"}},
	FuelTwo: {"fuel.low_2l", 1, classImportant, 25 * time.Second,
		[Variants]string{"Te quedan dos litros", "Te quedan dos litros", "Quedan dos litros", "Vas con dos litros", "Ojo que te quedan dos litros"},
		[3]string{"Two litres remaining", "Rimangono due litri", "Restam dois litros"}},
	FuelHalf: {"fuel.low_half_tank", 1, classMedium, 30 * time.Second,
		[Variants]string{"Medio depósito", "Te queda medio depósito", "Vas por medio depósito", "Llevas medio depósito", "Ya estamos a mitad de depósito"},
		[3]string{"Half a tank remaining", "Rimane metà serbatoio", "Resta meio tanque"}},
	Yellow: {"flags.yellow", 2, classSafety, 10 * time.Second,
		[Variants]string{"Bandera amarilla", "Bandera amarilla", "Bandera amarilla", "Bandera amarilla", "Bandera amarilla"},
		[3]string{"Yellow flag", "Bandiera gialla", "Bandeira amarela"}},
	Blue: {"flags.blue", 2, classSafety, 10 * time.Second,
		[Variants]string{"Bandera azul", "Tienes bandera azul", "Bandera azul para ti", "Bandera azul déjale pasar", "Déjale pasar que tienes bandera azul"},
		[3]string{"Blue flag", "Bandiera blu", "Bandeira azul"}},
	CarLeft: {"spotter.car_left", 3, classSafety, 3 * time.Second,
		[Variants]string{"Coche a la izquierda", "Coche a la izquierda", "Coche a tu izquierda", "Coche por la izquierda", "Uno por la izquierda"},
		[3]string{"Car left", "Auto a sinistra", "Carro à esquerda"}},
	CarRight: {"spotter.car_right", 3, classSafety, 3 * time.Second,
		[Variants]string{"Coche a la derecha", "Coche a la derecha", "Coche a tu derecha", "Coche por la derecha", "Uno por la derecha"},
		[3]string{"Car right", "Auto a destra", "Carro à direita"}},
	ThreeWide: {"spotter.three_wide", 3, classSafety, 3 * time.Second,
		[Variants]string{"Uno a cada lado", "Uno a cada lado", "Vas en medio", "Vas en medio", "Coches a los dos lados"},
		[3]string{"Three wide", "Tre auto affiancate", "Três carros lado a lado"}},
	EngageLimiter: {"pitstops.engage_limiter", 2, classSafety, 10 * time.Second,
		[Variants]string{"Pon el limitador", "Dale al limitador", "Dale al limitador", "No llevas el limitador", "No llevas el limitador"},
		[3]string{"Engage the pit limiter", "Attiva il limitatore di velocità", "Ative o limitador de velocidade"}},
	DisengageLimiter: {"pitstops.disengage_limiter", 2, classSafety, 10 * time.Second,
		[Variants]string{"Quita el limitador", "Quita el limitador", "Llevas el limitador puesto", "Sigues con el limitador", "Te has dejado el limitador puesto"},
		[3]string{"Disengage the pit limiter", "Disattiva il limitatore di velocità", "Desative o limitador de velocidade"}},
	// Solo en español, y fuera de Intents: un paquete sin ella sigue completo.
	RadioCheck: {"radio.check", 0, classCompany, 10 * time.Second,
		[Variants]string{"Prueba de radio", "Prueba de radio", "Probando radio", "Comprobando radio", "Ya estoy contigo"},
		[3]string{}},
}

// Intents son los avisos de carrera.
var Intents = []Intent{PitEntry, PitExit, FuelOne, FuelTwo, FuelHalf, Yellow, Blue, CarLeft, CarRight, ThreeWide, EngageLimiter, DisengageLimiter}

func (i Intent) Key() string        { return intents[i].key }
func (i Intent) Priority() uint8    { return intents[i].priority }
func (i Intent) TTL() time.Duration { return intents[i].ttl }
func (i Intent) spotter() bool      { return i == CarLeft || i == CarRight || i == ThreeWide }
func (i Intent) fuel() bool         { return i == FuelOne || i == FuelTwo || i == FuelHalf }

// Text es el texto sin variante elegida: en español, el de la primera.
func (i Intent) Text(l Locale) string { return i.variantText(l, 1) }

// variantText es el de la variante, de 1 a Variants; solo el español tiene.
func (i Intent) variantText(l Locale, variant uint8) string {
	if l != LocaleEs {
		return intents[i].other[l-1]
	}
	if variant < 1 || variant > Variants {
		variant = 1
	}
	return intents[i].es[variant-1]
}
