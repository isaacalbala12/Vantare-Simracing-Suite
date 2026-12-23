package services

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// `-ldflags -X` calla si el nombre no existe o la variable no admite el valor: el
// binario saldría sin canal, URL o claves y el usuario perdería sesión y acceso.
func TestEveryLinkedVariableExists(t *testing.T) {
	script, err := os.ReadFile("../../compilar.sh")
	if err != nil {
		t.Fatal(err)
	}
	lines := regexp.MustCompile(`(?m)^set_value +(\S+)\.(\w+) `).FindAllStringSubmatch(string(script), -1)
	if calls := regexp.MustCompile(`(?m)^set_value `).FindAll(script, -1); len(lines) == 0 || len(lines) != len(calls) ||
		strings.Count(string(script), "-X ") != 1 {
		t.Fatal("compilar.sh ya no pone las variables solo con set_value: revisar esta prueba")
	}
	for _, line := range lines {
		pkg := strings.Replace(line[1], "$services", "vantare/core/internal/services", 1)
		dir, ok := strings.CutPrefix(pkg, "vantare/core/")
		if pkg == "main" { // los dos -X main.* son de vantare-engineer
			dir, ok = "cmd/vantare-engineer", true
		}
		if !ok {
			t.Errorf("%s.%s: paquete desconocido", pkg, line[2])
		} else if !linkable(t, filepath.Join("../..", dir), line[2]) {
			t.Errorf("%s.%s: no es una variable de texto que -X pueda escribir", pkg, line[2])
		}
	}
}

// linkable: declarada en el paquete como string sin valor o con un literal.
func linkable(t *testing.T, dir, name string) bool {
	t.Helper()
	pkg, err := build.ImportDir(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range pkg.GoFiles {
		parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, file), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.VAR {
				continue
			}
			for _, spec := range group.Specs {
				value := spec.(*ast.ValueSpec)
				for i, ident := range value.Names {
					if ident.Name != name {
						continue
					}
					if kind, typed := value.Type.(*ast.Ident); value.Type != nil && (!typed || kind.Name != "string") {
						return false
					}
					if len(value.Values) == 0 {
						return value.Type != nil
					}
					literal, ok := value.Values[i].(*ast.BasicLit)
					return ok && literal.Kind == token.STRING
				}
			}
		}
	}
	return false
}
