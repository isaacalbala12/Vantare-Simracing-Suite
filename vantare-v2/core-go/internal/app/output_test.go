package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Con un stderr que nadie lee, el bucle sigue: informa del fallo y se cierra.
func TestNobodyReadingStderrDoesNotStopTheLoop(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	capture := filepath.Join(t.TempDir(), "corta.bin")
	if err := os.WriteFile(capture, []byte("corta"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = writer.Write(make([]byte, 4<<20)) }() // tubería llena
	previous, logged := os.Stderr, log.Writer()
	os.Stderr = writer
	log.SetOutput(writer)
	defer func() {
		os.Stderr = previous
		log.SetOutput(logged)
		reader.Close() // suelta a los escritores atascados
		writer.Close()
	}()
	time.Sleep(100 * time.Millisecond)

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, Args{Simulator: "lmu", Replay: capture, Build: "1.4.2.0", HasBuild: true, Speed: 1,
			Pipe: "vantare-app-stderr-" + strconv.Itoa(os.Getpid())}, nil)
	}()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("el bucle quedó esperando a stderr")
	}
}

func TestFreshnessLogNeverGrowsPastItsCap(t *testing.T) {
	root := t.TempDir()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", root)
	line := strings.Repeat("x", 1023) + "\n"
	for range 3 * maxFreshnessLog / len(line) {
		if err := appendLog(line); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := logRoot()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("archivos: %v", entries)
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err != nil || info.Size() > maxFreshnessLog {
			t.Errorf("%s: %d bytes, %v", entry.Name(), info.Size(), err)
		}
	}
}
