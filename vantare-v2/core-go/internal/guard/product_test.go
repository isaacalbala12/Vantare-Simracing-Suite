package guard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// unguarded son las goroutines que no pasan por aquí, y por qué.
var unguarded = map[string]string{
	"cmd/lmu-simulado": "herramienta de pruebas: no va en el producto",
}

// caught dice si la función recoge su pánico con un defer directo de Catch.
func caught(fn ast.Expr) bool {
	lit, ok := fn.(*ast.FuncLit)
	if !ok {
		return false
	}
	for _, statement := range lit.Body.List {
		if d, ok := statement.(*ast.DeferStmt); ok {
			switch name := d.Call.Fun.(type) {
			case *ast.Ident:
				if name.Name == "Catch" {
					return true
				}
			case *ast.SelectorExpr:
				if x, ok := name.X.(*ast.Ident); ok && x.Name == "guard" && name.Sel.Name == "Catch" {
					return true
				}
			}
		}
	}
	return false
}

// Un pánico en una goroutine sin recoger cierra el programa sin informe.
func TestEveryGoroutineOfTheProductIsCaught(t *testing.T) {
	files := token.NewFileSet()
	seen := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(files, path, nil, 0)
			if err != nil {
				return err
			}
			seen++
			if _, excused := unguarded[filepath.ToSlash(filepath.Dir(path))[len("../../"):]]; excused {
				return nil
			}
			ast.Inspect(file, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.GoStmt:
					if !caught(n.Call.Fun) {
						t.Errorf("%s: go sin guard", files.Position(n.Pos()))
					}
				case *ast.CallExpr:
					if method, ok := n.Fun.(*ast.SelectorExpr); ok && method.Sel.Name == "Go" && len(n.Args) > 0 {
						if x, ok := method.X.(*ast.Ident); !(ok && x.Name == "guard") && !caught(n.Args[len(n.Args)-1]) {
							t.Errorf("%s: .Go sin guard", files.Position(n.Pos()))
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 200 {
		t.Fatal("no se ha mirado el producto", seen)
	}
}
