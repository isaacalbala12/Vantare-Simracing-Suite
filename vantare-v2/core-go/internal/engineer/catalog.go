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
	MissedEntry: {"strategy.missed_entry", 3, classSafety, 5 * time.Second,
		[Variants]string{"Te has pasado la entrada de boxes.", "Te has pasado la entrada de boxes.", "Se te ha pasado la entrada de boxes.", "Te has saltado la entrada de boxes.", "Te has pasado boxes."}, [3]string{}},
	MissedEntryOneMoreLap: {"strategy.missed_entry_one_more_lap", 3, classSafety, 5 * time.Second,
		[Variants]string{"Te da para una vuelta más.", "Te da para una vuelta más.", "Te da para otra vuelta.", "Llegas a la próxima vuelta.", "Entra la próxima que te da."}, [3]string{}},
	MissedEntryNotEnough: {"strategy.missed_entry_not_enough", 3, classSafety, 5 * time.Second,
		[Variants]string{"No llegas a otra vuelta.", "No llegas a otra vuelta.", "No te da para otra vuelta.", "No llegas a la próxima vuelta.", "Con esto no llegas a otra vuelta."}, [3]string{}},
	PitExitNoRefuel: {"pitstops.exit_no_refuel", 1, classImportant, 10 * time.Second,
		[Variants]string{"No has repostado.", "No has repostado.", "Has salido sin repostar.", "Has salido sin repostar.", "No te han echado combustible."}, [3]string{}},
	FuelLaps5: {"fuel.laps_5", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda combustible para cinco vueltas.", "Te queda combustible para cinco vueltas.", "Tienes combustible para cinco vueltas.", "Queda combustible para cinco vueltas.", "Combustible para cinco vueltas."}, [3]string{}},
	FuelLaps3: {"fuel.laps_3", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda combustible para tres vueltas.", "Te queda combustible para tres vueltas.", "Tienes combustible para tres vueltas.", "Queda combustible para tres vueltas.", "Combustible para tres vueltas."}, [3]string{}},
	FuelLaps2: {"fuel.laps_2", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda combustible para dos vueltas.", "Te queda combustible para dos vueltas.", "Tienes combustible para dos vueltas.", "Queda combustible para dos vueltas.", "Combustible para dos vueltas."}, [3]string{}},
	FuelLaps1: {"fuel.laps_1", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda combustible para una vuelta.", "Te queda combustible para una vuelta.", "Tienes combustible para una vuelta.", "Queda combustible para una vuelta.", "Solo te queda combustible para una vuelta."}, [3]string{}},
	EnergyLaps5: {"energy.laps_5", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda energía para cinco vueltas.", "Te queda energía para cinco vueltas.", "Tienes energía para cinco vueltas.", "Queda energía para cinco vueltas.", "Energía para cinco vueltas."}, [3]string{}},
	EnergyLaps3: {"energy.laps_3", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda energía para tres vueltas.", "Te queda energía para tres vueltas.", "Tienes energía para tres vueltas.", "Queda energía para tres vueltas.", "Energía para tres vueltas."}, [3]string{}},
	EnergyLaps2: {"energy.laps_2", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda energía para dos vueltas.", "Te queda energía para dos vueltas.", "Tienes energía para dos vueltas.", "Queda energía para dos vueltas.", "Energía para dos vueltas."}, [3]string{}},
	EnergyLaps1: {"energy.laps_1", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda energía para una vuelta.", "Te queda energía para una vuelta.", "Tienes energía para una vuelta.", "Queda energía para una vuelta.", "Solo te queda energía para una vuelta."}, [3]string{}},
	EnergyHalf: {"energy.half", 1, classMedium, 30 * time.Second,
		[Variants]string{"Te queda la mitad de la energía.", "Te queda la mitad de la energía.", "Vas por la mitad de la energía.", "Queda media energía.", "Ya has gastado la mitad de la energía."}, [3]string{}},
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
		[Variants]string{"Coche parado delante.", "Coche parado delante.", "Coche parado delante.", "Hay un coche parado en pista.", "Hay un coche parado en pista."}, [3]string{}},
	BoxNowOrNext: {"strategy.box_now_or_next", 3, classSafety, 5 * time.Second,
		[Variants]string{"Puedes entrar en esta o en la siguiente.", "Puedes entrar en esta o en la siguiente.", "Puedes parar ya o como muy tarde la siguiente.", "Si quieres paramos ya y si no la siguiente.", "Paramos en esta o en la próxima."}, [3]string{}},
	BoxNextLap: {"strategy.box_next_lap", 3, classSafety, 5 * time.Second,
		[Variants]string{"Paramos en la próxima vuelta.", "Paramos en la próxima vuelta.", "La próxima entras en boxes.", "En la próxima entramos.", "La que viene paramos."}, [3]string{}},
	BoxThisLap: {"strategy.box_this_lap", 3, classSafety, 5 * time.Second,
		[Variants]string{"Entra esta vuelta.", "Entra esta vuelta.", "Esta vuelta paramos.", "Entra en boxes esta vuelta.", "Esta vuelta entras en boxes."}, [3]string{}},
	BoxBox: {"strategy.box_box", 3, classSafety, 5 * time.Second, five("Box box."), [3]string{}},
	NoStopNeeded: {"strategy.no_stop_needed", 2, classSafety, 5 * time.Second,
		[Variants]string{"Ya llegas sin parar.", "Ya llegas sin parar.", "Ya no hace falta parar.", "Te da para acabar sin parar.", "Llegas al final sin parar."}, [3]string{}},
	PitInFive: {"strategy.pit_in_5", 1, classMedium, 10 * time.Second,
		[Variants]string{"Quedan cinco vueltas para parar.", "Quedan cinco vueltas para parar.", "Paramos en cinco vueltas.", "Faltan cinco vueltas para boxes.", "Cinco vueltas y paramos."}, [3]string{}},
	PitInThree: {"strategy.pit_in_3", 1, classMedium, 10 * time.Second,
		[Variants]string{"Quedan tres vueltas para parar.", "Quedan tres vueltas para parar.", "Paramos en tres vueltas.", "Faltan tres vueltas para boxes.", "Tres vueltas y paramos."}, [3]string{}},
	WindowOpens + 0: {"strategy.window_opens.3", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la tres.", "Podemos parar a partir de la tres."}, [3]string{}},
	WindowOpens + 1: {"strategy.window_opens.4", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuatro.", "Podemos parar a partir de la cuatro."}, [3]string{}},
	WindowOpens + 2: {"strategy.window_opens.5", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cinco.", "Podemos parar a partir de la cinco."}, [3]string{}},
	WindowOpens + 3: {"strategy.window_opens.6", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la seis.", "Podemos parar a partir de la seis."}, [3]string{}},
	WindowOpens + 4: {"strategy.window_opens.7", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la siete.", "Podemos parar a partir de la siete."}, [3]string{}},
	WindowOpens + 5: {"strategy.window_opens.8", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la ocho.", "Podemos parar a partir de la ocho."}, [3]string{}},
	WindowOpens + 6: {"strategy.window_opens.9", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la nueve.", "Podemos parar a partir de la nueve."}, [3]string{}},
	WindowOpens + 7: {"strategy.window_opens.10", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la diez.", "Podemos parar a partir de la diez."}, [3]string{}},
	WindowOpens + 8: {"strategy.window_opens.11", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la once.", "Podemos parar a partir de la once."}, [3]string{}},
	WindowOpens + 9: {"strategy.window_opens.12", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la doce.", "Podemos parar a partir de la doce."}, [3]string{}},
	WindowOpens + 10: {"strategy.window_opens.13", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la trece.", "Podemos parar a partir de la trece."}, [3]string{}},
	WindowOpens + 11: {"strategy.window_opens.14", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la catorce.", "Podemos parar a partir de la catorce."}, [3]string{}},
	WindowOpens + 12: {"strategy.window_opens.15", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la quince.", "Podemos parar a partir de la quince."}, [3]string{}},
	WindowOpens + 13: {"strategy.window_opens.16", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la dieciséis.", "Podemos parar a partir de la dieciséis."}, [3]string{}},
	WindowOpens + 14: {"strategy.window_opens.17", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la diecisiete.", "Podemos parar a partir de la diecisiete."}, [3]string{}},
	WindowOpens + 15: {"strategy.window_opens.18", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la dieciocho.", "Podemos parar a partir de la dieciocho."}, [3]string{}},
	WindowOpens + 16: {"strategy.window_opens.19", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la diecinueve.", "Podemos parar a partir de la diecinueve."}, [3]string{}},
	WindowOpens + 17: {"strategy.window_opens.20", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veinte.", "Podemos parar a partir de la veinte."}, [3]string{}},
	WindowOpens + 18: {"strategy.window_opens.21", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veintiuna.", "Podemos parar a partir de la veintiuna."}, [3]string{}},
	WindowOpens + 19: {"strategy.window_opens.22", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veintidós.", "Podemos parar a partir de la veintidós."}, [3]string{}},
	WindowOpens + 20: {"strategy.window_opens.23", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veintitrés.", "Podemos parar a partir de la veintitrés."}, [3]string{}},
	WindowOpens + 21: {"strategy.window_opens.24", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veinticuatro.", "Podemos parar a partir de la veinticuatro."}, [3]string{}},
	WindowOpens + 22: {"strategy.window_opens.25", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veinticinco.", "Podemos parar a partir de la veinticinco."}, [3]string{}},
	WindowOpens + 23: {"strategy.window_opens.26", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veintiséis.", "Podemos parar a partir de la veintiséis."}, [3]string{}},
	WindowOpens + 24: {"strategy.window_opens.27", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veintisiete.", "Podemos parar a partir de la veintisiete."}, [3]string{}},
	WindowOpens + 25: {"strategy.window_opens.28", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veintiocho.", "Podemos parar a partir de la veintiocho."}, [3]string{}},
	WindowOpens + 26: {"strategy.window_opens.29", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la veintinueve.", "Podemos parar a partir de la veintinueve."}, [3]string{}},
	WindowOpens + 27: {"strategy.window_opens.30", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta.", "Podemos parar a partir de la treinta."}, [3]string{}},
	WindowOpens + 28: {"strategy.window_opens.31", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y una.", "Podemos parar a partir de la treinta y una."}, [3]string{}},
	WindowOpens + 29: {"strategy.window_opens.32", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y dos.", "Podemos parar a partir de la treinta y dos."}, [3]string{}},
	WindowOpens + 30: {"strategy.window_opens.33", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y tres.", "Podemos parar a partir de la treinta y tres."}, [3]string{}},
	WindowOpens + 31: {"strategy.window_opens.34", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y cuatro.", "Podemos parar a partir de la treinta y cuatro."}, [3]string{}},
	WindowOpens + 32: {"strategy.window_opens.35", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y cinco.", "Podemos parar a partir de la treinta y cinco."}, [3]string{}},
	WindowOpens + 33: {"strategy.window_opens.36", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y seis.", "Podemos parar a partir de la treinta y seis."}, [3]string{}},
	WindowOpens + 34: {"strategy.window_opens.37", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y siete.", "Podemos parar a partir de la treinta y siete."}, [3]string{}},
	WindowOpens + 35: {"strategy.window_opens.38", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y ocho.", "Podemos parar a partir de la treinta y ocho."}, [3]string{}},
	WindowOpens + 36: {"strategy.window_opens.39", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la treinta y nueve.", "Podemos parar a partir de la treinta y nueve."}, [3]string{}},
	WindowOpens + 37: {"strategy.window_opens.40", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta.", "Podemos parar a partir de la cuarenta."}, [3]string{}},
	WindowOpens + 38: {"strategy.window_opens.41", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y una.", "Podemos parar a partir de la cuarenta y una."}, [3]string{}},
	WindowOpens + 39: {"strategy.window_opens.42", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y dos.", "Podemos parar a partir de la cuarenta y dos."}, [3]string{}},
	WindowOpens + 40: {"strategy.window_opens.43", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y tres.", "Podemos parar a partir de la cuarenta y tres."}, [3]string{}},
	WindowOpens + 41: {"strategy.window_opens.44", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y cuatro.", "Podemos parar a partir de la cuarenta y cuatro."}, [3]string{}},
	WindowOpens + 42: {"strategy.window_opens.45", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y cinco.", "Podemos parar a partir de la cuarenta y cinco."}, [3]string{}},
	WindowOpens + 43: {"strategy.window_opens.46", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y seis.", "Podemos parar a partir de la cuarenta y seis."}, [3]string{}},
	WindowOpens + 44: {"strategy.window_opens.47", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y siete.", "Podemos parar a partir de la cuarenta y siete."}, [3]string{}},
	WindowOpens + 45: {"strategy.window_opens.48", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y ocho.", "Podemos parar a partir de la cuarenta y ocho."}, [3]string{}},
	WindowOpens + 46: {"strategy.window_opens.49", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cuarenta y nueve.", "Podemos parar a partir de la cuarenta y nueve."}, [3]string{}},
	WindowOpens + 47: {"strategy.window_opens.50", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta.", "Podemos parar a partir de la cincuenta."}, [3]string{}},
	WindowOpens + 48: {"strategy.window_opens.51", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y una.", "Podemos parar a partir de la cincuenta y una."}, [3]string{}},
	WindowOpens + 49: {"strategy.window_opens.52", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y dos.", "Podemos parar a partir de la cincuenta y dos."}, [3]string{}},
	WindowOpens + 50: {"strategy.window_opens.53", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y tres.", "Podemos parar a partir de la cincuenta y tres."}, [3]string{}},
	WindowOpens + 51: {"strategy.window_opens.54", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y cuatro.", "Podemos parar a partir de la cincuenta y cuatro."}, [3]string{}},
	WindowOpens + 52: {"strategy.window_opens.55", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y cinco.", "Podemos parar a partir de la cincuenta y cinco."}, [3]string{}},
	WindowOpens + 53: {"strategy.window_opens.56", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y seis.", "Podemos parar a partir de la cincuenta y seis."}, [3]string{}},
	WindowOpens + 54: {"strategy.window_opens.57", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y siete.", "Podemos parar a partir de la cincuenta y siete."}, [3]string{}},
	WindowOpens + 55: {"strategy.window_opens.58", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y ocho.", "Podemos parar a partir de la cincuenta y ocho."}, [3]string{}},
	WindowOpens + 56: {"strategy.window_opens.59", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la cincuenta y nueve.", "Podemos parar a partir de la cincuenta y nueve."}, [3]string{}},
	WindowOpens + 57: {"strategy.window_opens.60", 1, classMedium, 10 * time.Second,
		[Variants]string{"La ventana se abre en la sesenta.", "Podemos parar a partir de la sesenta."}, [3]string{}},
	WindowLast + 0: {"strategy.window_last.3", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la tres.", "La última vuelta para parar es la tres."}, [3]string{}},
	WindowLast + 1: {"strategy.window_last.4", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuatro.", "La última vuelta para parar es la cuatro."}, [3]string{}},
	WindowLast + 2: {"strategy.window_last.5", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cinco.", "La última vuelta para parar es la cinco."}, [3]string{}},
	WindowLast + 3: {"strategy.window_last.6", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la seis.", "La última vuelta para parar es la seis."}, [3]string{}},
	WindowLast + 4: {"strategy.window_last.7", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la siete.", "La última vuelta para parar es la siete."}, [3]string{}},
	WindowLast + 5: {"strategy.window_last.8", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la ocho.", "La última vuelta para parar es la ocho."}, [3]string{}},
	WindowLast + 6: {"strategy.window_last.9", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la nueve.", "La última vuelta para parar es la nueve."}, [3]string{}},
	WindowLast + 7: {"strategy.window_last.10", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la diez.", "La última vuelta para parar es la diez."}, [3]string{}},
	WindowLast + 8: {"strategy.window_last.11", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la once.", "La última vuelta para parar es la once."}, [3]string{}},
	WindowLast + 9: {"strategy.window_last.12", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la doce.", "La última vuelta para parar es la doce."}, [3]string{}},
	WindowLast + 10: {"strategy.window_last.13", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la trece.", "La última vuelta para parar es la trece."}, [3]string{}},
	WindowLast + 11: {"strategy.window_last.14", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la catorce.", "La última vuelta para parar es la catorce."}, [3]string{}},
	WindowLast + 12: {"strategy.window_last.15", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la quince.", "La última vuelta para parar es la quince."}, [3]string{}},
	WindowLast + 13: {"strategy.window_last.16", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la dieciséis.", "La última vuelta para parar es la dieciséis."}, [3]string{}},
	WindowLast + 14: {"strategy.window_last.17", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la diecisiete.", "La última vuelta para parar es la diecisiete."}, [3]string{}},
	WindowLast + 15: {"strategy.window_last.18", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la dieciocho.", "La última vuelta para parar es la dieciocho."}, [3]string{}},
	WindowLast + 16: {"strategy.window_last.19", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la diecinueve.", "La última vuelta para parar es la diecinueve."}, [3]string{}},
	WindowLast + 17: {"strategy.window_last.20", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veinte.", "La última vuelta para parar es la veinte."}, [3]string{}},
	WindowLast + 18: {"strategy.window_last.21", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veintiuna.", "La última vuelta para parar es la veintiuna."}, [3]string{}},
	WindowLast + 19: {"strategy.window_last.22", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veintidós.", "La última vuelta para parar es la veintidós."}, [3]string{}},
	WindowLast + 20: {"strategy.window_last.23", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veintitrés.", "La última vuelta para parar es la veintitrés."}, [3]string{}},
	WindowLast + 21: {"strategy.window_last.24", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veinticuatro.", "La última vuelta para parar es la veinticuatro."}, [3]string{}},
	WindowLast + 22: {"strategy.window_last.25", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veinticinco.", "La última vuelta para parar es la veinticinco."}, [3]string{}},
	WindowLast + 23: {"strategy.window_last.26", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veintiséis.", "La última vuelta para parar es la veintiséis."}, [3]string{}},
	WindowLast + 24: {"strategy.window_last.27", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veintisiete.", "La última vuelta para parar es la veintisiete."}, [3]string{}},
	WindowLast + 25: {"strategy.window_last.28", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veintiocho.", "La última vuelta para parar es la veintiocho."}, [3]string{}},
	WindowLast + 26: {"strategy.window_last.29", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la veintinueve.", "La última vuelta para parar es la veintinueve."}, [3]string{}},
	WindowLast + 27: {"strategy.window_last.30", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta.", "La última vuelta para parar es la treinta."}, [3]string{}},
	WindowLast + 28: {"strategy.window_last.31", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y una.", "La última vuelta para parar es la treinta y una."}, [3]string{}},
	WindowLast + 29: {"strategy.window_last.32", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y dos.", "La última vuelta para parar es la treinta y dos."}, [3]string{}},
	WindowLast + 30: {"strategy.window_last.33", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y tres.", "La última vuelta para parar es la treinta y tres."}, [3]string{}},
	WindowLast + 31: {"strategy.window_last.34", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y cuatro.", "La última vuelta para parar es la treinta y cuatro."}, [3]string{}},
	WindowLast + 32: {"strategy.window_last.35", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y cinco.", "La última vuelta para parar es la treinta y cinco."}, [3]string{}},
	WindowLast + 33: {"strategy.window_last.36", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y seis.", "La última vuelta para parar es la treinta y seis."}, [3]string{}},
	WindowLast + 34: {"strategy.window_last.37", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y siete.", "La última vuelta para parar es la treinta y siete."}, [3]string{}},
	WindowLast + 35: {"strategy.window_last.38", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y ocho.", "La última vuelta para parar es la treinta y ocho."}, [3]string{}},
	WindowLast + 36: {"strategy.window_last.39", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la treinta y nueve.", "La última vuelta para parar es la treinta y nueve."}, [3]string{}},
	WindowLast + 37: {"strategy.window_last.40", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta.", "La última vuelta para parar es la cuarenta."}, [3]string{}},
	WindowLast + 38: {"strategy.window_last.41", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y una.", "La última vuelta para parar es la cuarenta y una."}, [3]string{}},
	WindowLast + 39: {"strategy.window_last.42", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y dos.", "La última vuelta para parar es la cuarenta y dos."}, [3]string{}},
	WindowLast + 40: {"strategy.window_last.43", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y tres.", "La última vuelta para parar es la cuarenta y tres."}, [3]string{}},
	WindowLast + 41: {"strategy.window_last.44", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y cuatro.", "La última vuelta para parar es la cuarenta y cuatro."}, [3]string{}},
	WindowLast + 42: {"strategy.window_last.45", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y cinco.", "La última vuelta para parar es la cuarenta y cinco."}, [3]string{}},
	WindowLast + 43: {"strategy.window_last.46", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y seis.", "La última vuelta para parar es la cuarenta y seis."}, [3]string{}},
	WindowLast + 44: {"strategy.window_last.47", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y siete.", "La última vuelta para parar es la cuarenta y siete."}, [3]string{}},
	WindowLast + 45: {"strategy.window_last.48", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y ocho.", "La última vuelta para parar es la cuarenta y ocho."}, [3]string{}},
	WindowLast + 46: {"strategy.window_last.49", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cuarenta y nueve.", "La última vuelta para parar es la cuarenta y nueve."}, [3]string{}},
	WindowLast + 47: {"strategy.window_last.50", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta.", "La última vuelta para parar es la cincuenta."}, [3]string{}},
	WindowLast + 48: {"strategy.window_last.51", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y una.", "La última vuelta para parar es la cincuenta y una."}, [3]string{}},
	WindowLast + 49: {"strategy.window_last.52", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y dos.", "La última vuelta para parar es la cincuenta y dos."}, [3]string{}},
	WindowLast + 50: {"strategy.window_last.53", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y tres.", "La última vuelta para parar es la cincuenta y tres."}, [3]string{}},
	WindowLast + 51: {"strategy.window_last.54", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y cuatro.", "La última vuelta para parar es la cincuenta y cuatro."}, [3]string{}},
	WindowLast + 52: {"strategy.window_last.55", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y cinco.", "La última vuelta para parar es la cincuenta y cinco."}, [3]string{}},
	WindowLast + 53: {"strategy.window_last.56", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y seis.", "La última vuelta para parar es la cincuenta y seis."}, [3]string{}},
	WindowLast + 54: {"strategy.window_last.57", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y siete.", "La última vuelta para parar es la cincuenta y siete."}, [3]string{}},
	WindowLast + 55: {"strategy.window_last.58", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y ocho.", "La última vuelta para parar es la cincuenta y ocho."}, [3]string{}},
	WindowLast + 56: {"strategy.window_last.59", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la cincuenta y nueve.", "La última vuelta para parar es la cincuenta y nueve."}, [3]string{}},
	WindowLast + 57: {"strategy.window_last.60", 1, classMedium, 10 * time.Second,
		[Variants]string{"Como muy tarde paramos en la sesenta.", "La última vuelta para parar es la sesenta."}, [3]string{}},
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
func (i Intent) stopAdvice() bool   { return i >= BoxNowOrNext && i <= NoStopNeeded || i.missedEntry() }
func (i Intent) missedEntry() bool  { return i >= MissedEntry && i <= MissedEntryNotEnough }
func (i Intent) windowAdvice() bool { return i >= PitInFive && i < WindowLast+windowClipCount }
func (i Intent) fuelEnergy() bool   { return i >= FuelLaps5 && i <= EnergyHalf }
func (i Intent) requiresClip() bool {
	return i.stopAdvice() || i.windowAdvice() || i == PitExitNoRefuel || i.fuelEnergy()
}

// Takes devuelve la cantidad de tomas por aviso grabado.
func (i Intent) Takes() uint8 {
	if i >= WindowOpens && i < WindowLast+windowClipCount {
		return 2
	}
	return Variants
}

func (i Intent) hazard() bool { return i == SlowCar || i == StoppedCar }
func (i Intent) fuel() bool   { return i == FuelOne || i == FuelTwo || i == FuelHalf }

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
