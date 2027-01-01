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
	// Los de Extra, solo en español. Sin ninguna toma, con la voz puesta no
	// salen; PackVoice solo los empaqueta con las cinco.
	StillThere: {"spotter.still_there", 1, classSafety, 3 * time.Second,
		[Variants]string{"Sigue ahí", "Sigue ahí", "Sigue ahí", "Sigue a tu lado", "Sigue a tu lado"}, [3]string{}},
	ClearLeft: {"spotter.clear_left", 1, classSafety, 2 * time.Second,
		[Variants]string{"Libre por la izquierda", "Libre por la izquierda", "Izquierda libre", "Izquierda libre", "Libre a la izquierda"}, [3]string{}},
	ClearRight: {"spotter.clear_right", 1, classSafety, 2 * time.Second,
		[Variants]string{"Libre por la derecha", "Libre por la derecha", "Derecha libre", "Derecha libre", "Libre a la derecha"}, [3]string{}},
	ClearAll: {"spotter.clear_all", 1, classSafety, 2 * time.Second,
		[Variants]string{"Libre", "Libre", "Ya estás libre", "Ya estás libre", "Libre por los dos lados"}, [3]string{}},
	YellowSector1: {"flags.yellow_sector_1", 2, classSafety, 10 * time.Second,
		five("Bandera amarilla en el sector uno"), [3]string{}},
	YellowSector2: {"flags.yellow_sector_2", 2, classSafety, 10 * time.Second,
		five("Bandera amarilla en el sector dos"), [3]string{}},
	YellowSector3: {"flags.yellow_sector_3", 2, classSafety, 10 * time.Second,
		five("Bandera amarilla en el sector tres"), [3]string{}},
	Green: {"flags.green", 2, classSafety, 10 * time.Second,
		[Variants]string{"Bandera verde", "Bandera verde", "Bandera verde", "Se acabó la amarilla", "Ya está verde"}, [3]string{}},
	BlueRepeat: {"flags.blue_repeat", 2, classSafety, 10 * time.Second,
		[Variants]string{"Sigue la bandera azul", "Sigue la bandera azul", "Sigues con bandera azul", "Todavía tienes bandera azul", "Te siguen sacando la bandera azul"}, [3]string{}},
	Red: {"flags.red", 2, classSafety, 10 * time.Second,
		[Variants]string{"Bandera roja", "Bandera roja", "Bandera roja", "Han sacado bandera roja", "Han parado la carrera"}, [3]string{}},
	Black: {"flags.black", 2, classSafety, 10 * time.Second,
		[Variants]string{"Bandera negra", "Bandera negra", "Te han sacado la bandera negra", "Te han sacado la bandera negra", "Nos han sacado la bandera negra"}, [3]string{}},
	SlowCar: {"flags.slow_car", 2, classSafety, 4 * time.Second,
		[Variants]string{"Coche lento delante", "Coche lento delante", "Hay un coche lento delante", "Hay un coche lento delante", "Tienes un coche lento delante"}, [3]string{}},
	StoppedCar: {"flags.stopped_car", 2, classSafety, 4 * time.Second,
		[Variants]string{"Coche parado delante", "Coche parado delante", "Hay un coche parado en pista", "Hay un coche parado en pista", "Ojo que hay un coche parado"}, [3]string{}},
	BoxNowOrNext: {"strategy.box_now_or_next", 3, classSafety, 5 * time.Second,
		[Variants]string{"Puedes entrar en esta o en la siguiente.", "Puedes entrar en esta o en la siguiente.", "Puedes parar ya o como muy tarde la siguiente.", "Si quieres paramos ya y si no la siguiente.", "Paramos en esta o en la próxima."}, [3]string{}},
	BoxNextLap: {"strategy.box_next_lap", 3, classSafety, 5 * time.Second,
		[Variants]string{"Paramos en la próxima vuelta.", "Paramos en la próxima vuelta.", "La próxima entras en boxes.", "En la próxima entramos.", "La que viene paramos."}, [3]string{}},
	BoxThisLap: {"strategy.box_this_lap", 3, classSafety, 5 * time.Second,
		[Variants]string{"Entra esta vuelta.", "Entra esta vuelta.", "Esta vuelta paramos.", "Entra en boxes esta vuelta.", "Esta vuelta entras en boxes."}, [3]string{}},
	BoxBox: {"strategy.box_box", 3, classSafety, 5 * time.Second, five("Box box."), [3]string{}},
	NoStopNeeded: {"strategy.no_stop_needed", 2, classSafety, 5 * time.Second,
		[Variants]string{"Ya llegas sin parar.", "Ya llegas sin parar.", "Ya no hace falta parar.", "Te da para acabar sin parar.", "Llegas al final sin parar."}, [3]string{}},
}

func five(text string) [Variants]string { return [Variants]string{text, text, text, text, text} }

// Extra son los avisos opcionales de banderas, pista y coches al lado.
// Las órdenes de estrategia también son opcionales; PackVoice las toma del catálogo.
var Extra = []Intent{StillThere, ClearLeft, ClearRight, ClearAll, YellowSector1, YellowSector2, YellowSector3,
	Green, BlueRepeat, Red, Black, SlowCar, StoppedCar}

// Intents son los avisos de carrera que toda voz tiene que traer.
var Intents = []Intent{PitEntry, PitExit, FuelOne, FuelTwo, FuelHalf, Yellow, Blue, CarLeft, CarRight, ThreeWide, EngageLimiter, DisengageLimiter}

func (i Intent) Key() string        { return intents[i].key }
func (i Intent) Priority() uint8    { return intents[i].priority }
func (i Intent) TTL() time.Duration { return intents[i].ttl }
func (i Intent) beside() bool       { return i == CarLeft || i == CarRight || i == ThreeWide }
func (i Intent) clears() bool       { return i == ClearLeft || i == ClearRight || i == ClearAll }
func (i Intent) spotter() bool      { return i.beside() || i.clears() || i == StillThere }

// flag es lo que sale de flags.*: va por delante de «sigue ahí» y de «libre».
func (i Intent) flag() bool {
	return i == Yellow || i == Blue || i >= YellowSector1 && i <= StoppedCar
}
func (i Intent) stopAdvice() bool { return i >= BoxNowOrNext && i <= NoStopNeeded }
func (i Intent) hazard() bool     { return i == SlowCar || i == StoppedCar }
func (i Intent) fuel() bool       { return i == FuelOne || i == FuelTwo || i == FuelHalf }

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
