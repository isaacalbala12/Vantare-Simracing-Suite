// Package crt da las funciones trascendentes de la CRT de Windows, las que usa
// el núcleo Rust: las de math difieren en el último bit.
package crt

import (
	"math"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	ucrt  = windows.NewLazySystemDLL("ucrtbase.dll") // solo desde System32
	atan2 = ucrt.NewProc("atan2")
	sin   = ucrt.NewProc("sin")
	cos   = ucrt.NewProc("cos")
	hypot = ucrt.NewProc("_hypot")
)

func Atan2(y, x float64) float64 { return call2(atan2, y, x) }
func Hypot(x, y float64) float64 { return call2(hypot, x, y) }
func Sin(x float64) float64      { return call1(sin, x) }
func Cos(x float64) float64      { return call1(cos, x) }

// En Windows amd64 SyscallN carga los argumentos también en los registros XMM y
// devuelve XMM0 en el segundo resultado.
func call1(proc *windows.LazyProc, x float64) float64 {
	_, r, _ := syscall.SyscallN(proc.Addr(), uintptr(math.Float64bits(x)))
	return math.Float64frombits(uint64(r))
}

func call2(proc *windows.LazyProc, x, y float64) float64 {
	_, r, _ := syscall.SyscallN(proc.Addr(), uintptr(math.Float64bits(x)), uintptr(math.Float64bits(y)))
	return math.Float64frombits(uint64(r))
}
