package main

// volcar: con LMU abierto de verdad, apunta los campos crudos que las
// grabaciones no resuelven.

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"vantare/core/internal/lmu"
)

func volcar(argv []string) error {
	f := flag.NewFlagSet("volcar", flag.ContinueOnError)
	salida := f.String("salida", "lmu-crudo.csv", "archivo nuevo donde escribir")
	duracion := f.Duration("duracion", 3*time.Minute, "cuánto apuntar")
	if err := f.Parse(argv); err != nil {
		return err
	}
	archivo, err := os.OpenFile(*salida, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ctx, soltar := signal.NotifyContext(context.Background(), os.Interrupt)
	defer soltar()
	ctx, cancelar := context.WithTimeout(ctx, *duracion)
	defer cancelar()
	fmt.Printf("apuntando %v en %s (Ctrl+C para antes)\n", *duracion, *salida)
	buffer := bufio.NewWriter(archivo)
	n, err := lmu.Dump(ctx, buffer)
	err = errors.Join(err, buffer.Flush(), archivo.Close())
	fmt.Printf("%d refrescos de clasificación apuntados\n", n)
	return err
}
