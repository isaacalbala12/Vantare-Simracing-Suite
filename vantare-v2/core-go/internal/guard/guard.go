// Package guard es la única forma de lanzar goroutines del núcleo: un pánico
// en una se anota en el diagnóstico local y degrada solo su parte, como en Rust
// cae solo su hilo; las fotos siguen.
package guard

import (
	"log"

	"vantare/core/internal/services/diagnostics"
)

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
	record(value)
	if down != nil {
		down()
	}
}

// record pasa el pánico por el diagnóstico local, que lo relanza tras anotarlo.
func record(value any) {
	defer func() { _ = recover() }()
	defer diagnostics.CapturePanic()
	panic(value)
}
