package main

// Test hygiene: a test that prints instead of asserting is not a test.
//
// Debug leftovers are easy to spot in review and easy to miss in a tree that
// runs thousands of tests every day. This walks the repository's test files
// with go/parser rather than a text grep, so a `fmt.Println` inside a fixture
// string (a Go source snippet that a test feeds to a formatter or an LSP) is
// not confused with a print statement in the test itself.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTestsDoNotPrintDebugOutput(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var offenders []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "dist" || name == "tmp" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return nil
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			pos := fset.Position(call.Pos())
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				id, ok := fun.X.(*ast.Ident)
				if !ok || id.Name != "fmt" {
					return true
				}
				switch fun.Sel.Name {
				case "Print", "Printf", "Println":
					rel, _ := filepath.Rel(root, path)
					offenders = append(offenders,
						filepath.ToSlash(rel)+":"+itoa(pos.Line)+": fmt."+fun.Sel.Name)
				}
			case *ast.Ident:
				if fun.Name == "println" || fun.Name == "print" {
					rel, _ := filepath.Rel(root, path)
					offenders = append(offenders, filepath.ToSlash(rel)+":"+itoa(pos.Line)+": "+fun.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Errorf("debug prints left in tests; use t.Logf or an assertion instead:\n%s",
			strings.Join(offenders, "\n"))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
