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
