// Package guard es la única forma de lanzar goroutines: un pánico en una se anota
// y degrada solo su parte, como en Rust cae solo su hilo. No depende de nada del
// módulo, para que lo use cualquier paquete.
package guard

import "log"

// Record anota un pánico recogido; diagnostics lo pone al cargarse.
var Record = func(value any) {}

// Go lanza fn en su goroutine.
func Go(name string, fn func()) {
	go func() {
		defer Catch(name, nil)
		fn()
	}()
}

// Catch se usa con defer directo: recoge el pánico y llama a down, que deja la
// parte marcada como caída antes de que corran los defer anteriores.
func Catch(name string, down func()) {
	value := recover()
	if value == nil {
		return
	}
	log.Printf("vantare: %s terminó con pánico: %v", name, value)
	// Primero se retira: anotar escribe en disco y puede tardar.
	defer Record(value)
	if down != nil {
		down()
	}
}
