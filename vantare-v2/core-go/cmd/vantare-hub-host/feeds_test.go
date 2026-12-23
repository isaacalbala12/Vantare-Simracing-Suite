//go:build windows

package main

import (
	"testing"

	"vantare/core/internal/guard"
)

// Los lectores de derechos y de cuenta viven en ipc: el anfitrión pone quien
// recoge su pánico.
func TestTheFeedReadersAreCaught(t *testing.T) {
	defer func() {
		if value := recover(); value != nil {
			t.Fatal("sin recoger:", value)
		}
	}()
	func() {
		defer guard.Catch("lector de prueba", nil)
		panic("lector")
	}()
}
