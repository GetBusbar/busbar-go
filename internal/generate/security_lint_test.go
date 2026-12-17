package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// bannedProcessMembers lists the functions that start or replace a process, by
// import path. An empty list bans the whole package.
var bannedProcessMembers = map[string][]string{
	"os/exec":                  nil,
	"golang.org/x/sys/unix":    nil,
	"golang.org/x/sys/windows": nil,
	"golang.org/x/sys/execabs": nil,
	"os":                       {"StartProcess"},
	"syscall": {
		"CreateProcess", "CreateProcessAsUser", "Exec", "ForkExec", "StartProcess",
		"RawSyscall", "RawSyscall6", "Syscall", "Syscall6", "Syscall9",
		"Syscall12", "Syscall15", "Syscall18", "SyscallN",
		"LoadDLL", "MustLoadDLL", "NewLazyDLL", "LoadLibrary", "GetProcAddress",
	},
}

func checkNoSubprocessInFile(fset *token.FileSet, name string, file *ast.File) []string {
	var errs []string
	imports := make(map[string]string)
	for _, imp := range file.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			errs = append(errs, name+": unquote import: "+err.Error())
			continue
		}
		members, restricted := bannedProcessMembers[importPath]
		if !restricted {
			continue
		}
		if len(members) == 0 {
			errs = append(errs, name+" imports banned package "+strconv.Quote(importPath)+"; invoke code generation libraries in-process instead of spawning subprocesses")
		}
		local := path.Base(importPath)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if local == "." {
			// Unqualified references cannot be attributed to the package.
			errs = append(errs, name+" dot-imports restricted package "+strconv.Quote(importPath))
			continue
		}
		imports[local] = importPath
	}
	// Check every reference, not only calls: a banned function assigned to a
	// variable or passed as an argument can be called under another name.
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		qualifier, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		importPath, ok := imports[qualifier.Name]
		if !ok {
			return true
		}
		if members := bannedProcessMembers[importPath]; len(members) == 0 || slices.Contains(members, sel.Sel.Name) {
			pos := fset.Position(sel.Pos())
			errs = append(errs, filepath.Base(pos.Filename)+":"+strconv.Itoa(pos.Line)+" references "+importPath+"."+sel.Sel.Name+"; subprocess execution is banned in internal/generate")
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

func TestNoSubprocessLintCatchesFunctionValues(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      int
	}{
		{"package variable", "package main\nimport \"os\"\nvar start = os.StartProcess\nfunc bad() { _, _ = start(\"/bin/sh\", nil, nil) }\n", 1},
		{"aliased import", "package main\nimport sys \"syscall\"\nfunc bad() { run := sys.ForkExec; _, _ = run(\"/bin/sh\", nil, nil) }\n", 1},
		{"argument", "package main\nimport \"syscall\"\nfunc bad() { use(syscall.Exec) }\n", 1},
		{"parenthesized call", "package main\nimport \"os\"\nfunc bad() { _, _ = (os.StartProcess)(\"/bin/sh\", nil, nil) }\n", 1},
		{"dot import", "package main\nimport . \"syscall\"\nvar run = ForkExec\n", 1},
		{"windows package", "package main\nimport \"golang.org/x/sys/windows\"\nvar _ = windows.CreateProcess\n", 2},
		{"lazy DLL", "package main\nimport \"syscall\"\nvar _ = syscall.NewLazyDLL(\"kernel32.dll\").NewProc(\"CreateProcessW\")\n", 1},
		{"variadic syscall", "package main\nimport \"syscall\"\nfunc bad(p uintptr) { _, _, _ = syscall.SyscallN(p) }\n", 1},
		{"DLL loader", "package main\nimport \"syscall\"\nvar _, _ = syscall.LoadDLL(\"kernel32.dll\")\n", 1},
		{"allowed members", "package main\nimport (\"os\"; \"syscall\")\nvar _ = os.ReadFile\nvar _ = syscall.SIGTERM\n", 0},
		{"unrelated selector", "package main\ntype cli struct{ Command string }\nfunc ok(c cli) string { return c.Command }\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "case.go", tc.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			if errs := checkNoSubprocessInFile(fset, "case.go", file); len(errs) != tc.want {
				t.Fatalf("got %d lint errors, want %d: %v", len(errs), tc.want, errs)
			}
		})
	}
}
