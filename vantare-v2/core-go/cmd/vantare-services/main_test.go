package main

import (
	"bytes"
	"strings"
	"testing"
)

// Órdenes directas y rechazos de arranque, sin abrir almacenes ni red.
func TestDirectOrdersAndRefusals(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	for _, c := range []struct {
		args, stdin, stdout string
		code                int
	}{
		{args: "--version", stdout: "Vantare Native 0.0.0 (development)\n"},
		{args: "--version resto", stdout: "Vantare Native 0.0.0 (development)\n"},
		{args: "--diagnostics", stdin: "lo que mande el supervisor"},
		{args: "--diagnostics otro", code: 1},
		{args: "", code: 1},
		{args: "tubería 12", code: 1},
		{args: "tubería no-es-pid hub.exe", code: 1},
		{args: "tubería 12 hub.exe raíz de-más", code: 1},
		{args: "--managed", code: 1},
		{args: "tubería 12 hub.exe --managed", code: 1}, // sin el enlace en stdin
		{args: "--verify-update", stdin: "{}", code: 1},
		{args: "--verify-update de-más", stdin: "{}", code: 1},
		{args: "--sign-update", stdin: "{}", code: 1},
	} {
		var stdout, stderr bytes.Buffer
		code := run(strings.Fields(c.args), strings.NewReader(c.stdin), &stdout, &stderr)
		if code != c.code || stdout.String() != c.stdout || (code == 0) != (stderr.Len() == 0) ||
			code != 0 && !strings.HasPrefix(stderr.String(), "vantare-services: ") {
			t.Errorf("%q: %d %q %q", c.args, code, stdout.String(), stderr.String())
		}
	}
}
