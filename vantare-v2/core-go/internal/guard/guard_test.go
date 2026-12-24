package guard

import "testing"

func TestAPanicOnlyTakesDownItsOwnPart(t *testing.T) {
	done := make(chan bool, 2)
	Go("lanzada", func() {
		defer func() { done <- true }() // los defer propios corren igual
		panic("lanzada")
	})
	<-done
	down := false
	func() {
		defer func() { done <- down }()
		defer Catch("con aviso", func() { down = true })
		panic("con aviso")
	}()
	if !<-done {
		t.Fatal("down no corrió antes que los defer anteriores")
	}
}

// Anotar puede tardar lo que tarde el disco: para entonces la parte ya está
// marcada como caída.
func TestTheFallIsMarkedBeforeItIsRecorded(t *testing.T) {
	previous := Record
	t.Cleanup(func() { Record = previous })
	down, recorded := false, false
	Record = func(any) { recorded = down }
	func() {
		defer Catch("prueba", func() { down = true })
		panic("caída")
	}()
	if !recorded {
		t.Fatal("se anotó antes de marcarla, o no se anotó")
	}
}
