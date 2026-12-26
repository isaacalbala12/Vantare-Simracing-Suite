package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoldenAndProgram(t *testing.T) {
	golden := filepath.Join("..", "..", "..", "native", "runtime", "tests", "golden", "lmu.jsonl.gz")
	var out, stderr bytes.Buffer
	if code := run([]string{"-rust", golden, "-go", golden}, &out, &stderr); code != 0 || out.String() != "0 diferencias en 10 fotos\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, &out, &stderr)
	}
	src, err := open(golden)
	if err != nil {
		t.Fatal(err)
	}
	recording := filepath.Join(t.TempDir(), "recording")
	file, err := os.Create(recording)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(file, src.reader); err != nil {
		t.Fatal(err)
	}
	if err := src.close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	goArgs := []string{"-go-programa", exe, "-go-arg=-test.run=^TestRecordingHelper$", "-go-arg=--", "-go-arg=compare-helper", "-grabacion", recording}
	for _, left := range [][]string{{"-rust", golden}, {"-rust-programa", exe, "-rust-arg=-test.run=^TestRecordingHelper$", "-rust-arg=--", "-rust-arg=compare-helper"}} {
		out.Reset()
		stderr.Reset()
		if code := run(append(left, goArgs...), &out, &stderr); code != 0 || out.String() != "0 diferencias en 10 fotos\n" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, &out, &stderr)
		}
	}
}

func TestRecordingHelper(t *testing.T) {
	if os.Args[len(os.Args)-1] != "compare-helper" {
		return
	}
	if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestCorpusMatchesGolden(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for name, photos := range map[string]string{"lmu": "10", "lmu47": "3839"} {
		var out, stderr bytes.Buffer
		golden := filepath.Join(root, "native", "runtime", "tests", "golden", name+".jsonl.gz")
		code := run([]string{"-rust", golden, "-corpus", name, "-testdata", filepath.Join(root, "testdata")}, &out, &stderr)
		t.Log(out.String())
		if code != 0 || !strings.HasSuffix(out.String(), "0 diferencias en "+photos+" fotos\n") {
			t.Fatalf("%s: code=%d stdout=%q stderr=%q", name, code, &out, &stderr)
		}
	}
}

func TestDifferences(t *testing.T) {
	cases := []struct {
		name, left, right string
		count             int
		first             difference
	}{
		{"fields", "{\"a/b\":[1.0,null],\"q\":true}\n42\n", "{\"a/b\":[1],\"z\":false}\n", 5, difference{1, "/a~1b/0", "1.0", "1"}},
		{"order", "{\"a\":1,\"b\":2}\n", "{\"b\":2,\"a\":1}\n", 1, difference{1, "/ (serialización)", `"{\"a\":1,\"b\":2}\n"`, `"{\"b\":2,\"a\":1}\n"`}},
		{"long integer", "9007199254740993\n", "9007199254740992\n", 1, difference{1, "/", "9007199254740993", "9007199254740992"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := compare(strings.NewReader(tc.left), strings.NewReader(tc.right), nil)
			if err != nil || got.differences != tc.count || got.first != tc.first {
				t.Fatalf("%+v %v", got, err)
			}
		})
	}
	for _, bad := range []string{"", "no JSON\n"} {
		if _, err := compare(strings.NewReader(bad), strings.NewReader(bad), nil); err == nil {
			t.Errorf("aceptó %q", bad)
		}
	}
}
