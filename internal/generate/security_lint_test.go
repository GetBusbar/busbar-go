package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestNoSubprocessOrShellInGenerator prevents command-injection regressions in
// internal/generate by banning os/exec and shell invocation in non-test code.
func TestNoSubprocessOrShellInGenerator(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			importPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", name, err)
			}
			if importPath == "os/exec" {
				t.Errorf("%s imports banned package %q; invoke code generation libraries in-process instead of spawning subprocesses", name, importPath)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext" || sel.Sel.Name == "StartProcess" {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d calls %s; subprocess execution is banned in internal/generate", filepath.Base(pos.Filename), pos.Line, sel.Sel.Name)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("expected at least one non-test Go file in internal/generate")
	}
}
