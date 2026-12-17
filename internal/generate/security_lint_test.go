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

func checkNoSubprocessInFile(fset *token.FileSet, name string, file *ast.File) []string {
	var errs []string
	for _, imp := range file.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			errs = append(errs, name+": unquote import: "+err.Error())
			continue
		}
		if importPath == "os/exec" || importPath == "golang.org/x/sys/unix" {
			errs = append(errs, name+" imports banned package "+strconv.Quote(importPath)+"; invoke code generation libraries in-process instead of spawning subprocesses")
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
		switch sel.Sel.Name {
		case "Command", "CommandContext", "StartProcess", "Exec", "ForkExec", "RawSyscall", "RawSyscall6":
			pos := fset.Position(call.Pos())
			errs = append(errs, filepath.Base(pos.Filename)+":"+strconv.Itoa(pos.Line)+" calls "+sel.Sel.Name+"; subprocess execution is banned in internal/generate")
		}
		return true
	})
	return errs
}

// TestNoSubprocessOrShellInGenerator prevents command-injection regressions in
// internal/generate by banning os/exec, unix exec wrappers, and shell invocation in non-test code.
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
		for _, msg := range checkNoSubprocessInFile(fset, name, file) {
			t.Error(msg)
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one non-test Go file in internal/generate")
	}
}

func TestNoSubprocessLintCatchesForkExecAndUnixImport(t *testing.T) {
	fset := token.NewFileSet()
	src := `package main
import (
	"syscall"
	"golang.org/x/sys/unix"
)
func bad() {
	_, _ = syscall.ForkExec("/bin/sh", nil, nil)
	_ = unix.Exec("/bin/sh", nil, nil)
}
`
	file, err := parser.ParseFile(fset, "bad.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	errs := checkNoSubprocessInFile(fset, "bad.go", file)
	if len(errs) < 3 {
		t.Fatalf("expected banned import + ForkExec + Exec errors, got %v", errs)
	}
}
