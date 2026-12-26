package main

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestExitCodesAndOutput(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	cases := []struct {
		argv           string
		stdin          string
		code           int
		stdout, stderr string
	}{
		{"--version", "", 0, "Vantare Native ", ""},
		{"--nada", "", 2, "", "uso: vantare-core"},
		{"--replay no-existe.tar.gz --pipe vantare-core-test-none", "", 1, "", "vantare-core:"},
		{"--replay x.tar.gz --managed-rights", "basura", 1, "", "vantare-core:"},
	}
	for _, c := range cases {
		var stdout, stderr bytes.Buffer
		code := run(strings.Fields(c.argv), strings.NewReader(c.stdin), &stdout, &stderr)
		if code != c.code || !strings.Contains(stdout.String(), c.stdout) || !strings.Contains(stderr.String(), c.stderr) {
			t.Errorf("%q: %d %q %q", c.argv, code, stdout.String(), stderr.String())
		}
	}
}

// El lanzador pide el cierre cerrando stdin.
func TestClosingStdinStopsTheCore(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	argv := []string{"--replay", "../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz",
		"--pipe", "vantare-core-stdin-" + strconv.Itoa(os.Getpid())}
	stdin, launcher := io.Pipe()
	code := make(chan int, 1)
	var stderr bytes.Buffer
	go func() { code <- run(argv, stdin, io.Discard, &stderr) }()
	select {
	case got := <-code:
		t.Fatalf("terminó solo: %d %s", got, stderr.String())
	case <-time.After(time.Second):
	}
	launcher.Close()
	select {
	case got := <-code:
		if got != 0 {
			t.Fatalf("salida %d: %s", got, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cerrar stdin no paró el núcleo")
	}
}
