package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func requireAvailableLink(t *testing.T, kind string, err error) {
	t.Helper()
	if errors.Is(err, errors.ErrUnsupported) || linkPrivilegeUnavailable(err) ||
		(kind == "hardlink" && runtime.GOOS == "android" && errors.Is(err, os.ErrPermission)) {
		t.Skipf("%s fixture unavailable: %v", kind, err)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestDiagnosticRejectsDanglingClientLink(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "output")
	client := filepath.Join(dir, "client.gen.go")
	requireAvailableLink(t, "symlink", os.Symlink(output, client))
	if err := exportDerived(output, []byte("derived schema"), client); err == nil {
		t.Fatal("debug export overwrote the target of the generated client's dangling link")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("unexpected debug file: %v", err)
	}
}

func TestDiagnosticRejectsGeneratorConfig(t *testing.T) {
	schema := readCanonicalSchema(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "openapi.json"), schema, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "oapi-codegen.yaml")
	original := []byte("package: busbar\n")
	if err := os.WriteFile(cfg, original, 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", "oapi-codegen.yaml")
	err := generate()
	if err == nil || !strings.Contains(err.Error(), "derived schema output aliases protected file oapi-codegen.yaml") {
		t.Fatalf("expected protected config alias error, got %v", err)
	}
	got, err := os.ReadFile(cfg)
	if err != nil || string(got) != string(original) {
		t.Fatalf("oapi-codegen.yaml modified: %q, %v", got, err)
	}
}

func TestDiagnosticRejectsMissingClientThroughLinkedDirectory(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(dir, "linked")
	requireAvailableLink(t, "symlink", os.Symlink(root, linked))
	client := filepath.Join(root, "client.gen.go")
	output := filepath.Join(linked, "client.gen.go")
	if err := exportDerived(output, []byte("derived schema"), client); err == nil {
		t.Fatal("diagnostic export created the missing protected client through a directory alias")
	}
	if _, err := os.Stat(client); !os.IsNotExist(err) {
		t.Fatalf("unexpected client file: %v", err)
	}

	output = filepath.Join(linked, "derived.json")
	want := []byte("derived schema")
	if err := exportDerived(output, want, client); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "derived.json"))
	if err != nil || string(got) != string(want) {
		t.Fatalf("diagnostic export = %q, %v", got, err)
	}
}

func TestDiagnosticMissingClientCaseVariant(t *testing.T) {
	dir := t.TempDir()
	client := filepath.Join(dir, "client.gen.go")
	output := filepath.Join(dir, "CLIENT.GEN.GO")
	// Determine how the test directory actually resolves these names. Both
	// case-sensitive and case-insensitive volumes are used on supported OSes.
	if err := os.WriteFile(client, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(output)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	sameName := err == nil
	if err := os.Remove(client); err != nil {
		t.Fatal(err)
	}
	err = exportDerived(output, []byte("derived"), client)
	if sameName {
		if err == nil {
			t.Fatal("accepted an alternate spelling of the protected client")
		}
	} else {
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(output)
		if err != nil || string(got) != "derived" {
			t.Fatalf("diagnostic = %q, %v", got, err)
		}
	}
	if _, err := os.Stat(client); !os.IsNotExist(err) {
		t.Fatalf("unexpected client: %v", err)
	}
}

func TestDiagnosticWithDanglingClientChain(t *testing.T) {
	dir := t.TempDir()
	client := filepath.Join(dir, "client.gen.go")
	links := filepath.Join(dir, "links")
	if err := os.Mkdir(links, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(links, "next")
	missing := filepath.Join(dir, "missing.go")
	requireAvailableLink(t, "symlink", os.Symlink(filepath.Join("..", "missing.go"), link))
	requireAvailableLink(t, "symlink", os.Symlink(filepath.Join("links", "next"), client))
	for _, alias := range []string{client, link, missing} {
		if err := exportDerived(alias, []byte("derived"), client); err == nil {
			t.Fatalf("accepted protected entry %q", alias)
		}
	}
	diagnostic := filepath.Join(dir, "diagnostic.json")
	if err := exportDerived(diagnostic, []byte("derived"), client); err != nil {
		t.Fatal(err)
	}
	// Replacing an independent symlink is safe even while the client dangles.
	existing := filepath.Join(dir, "other")
	if err := os.WriteFile(existing, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(links, "diagnostic")
	requireAvailableLink(t, "symlink", os.Symlink(existing, output))
	if err := exportDerived(output, []byte("derived"), client); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{diagnostic: "derived", output: "derived", existing: "original"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("read %q = %q, %v", path, got, err)
		}
	}
	if _, err := os.Stat(client); !os.IsNotExist(err) {
		t.Fatalf("unexpected client target: %v", err)
	}
}

func TestDiagnosticRejectsModuleFiles(t *testing.T) {
	spec, err := os.ReadFile(filepath.Join("..", "..", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	for name, contents := range map[string][]byte{
		"openapi.json":      spec,
		"oapi-codegen.yaml": []byte("package: busbar\n"),
	} {
		if err := os.WriteFile(name, contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		t.Run(name, func(t *testing.T) {
			original := "original " + name
			if err := os.WriteFile(name, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			check := func(t *testing.T, destination string) {
				t.Helper()
				t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", destination)
				wantError := "derived schema output aliases protected file " + name
				if err := generate(); err == nil || err.Error() != wantError {
					t.Fatalf("generate with destination %q: got %v, want %q", destination, err, wantError)
				}
				got, err := os.ReadFile(destination)
				if err != nil || string(got) != original {
					t.Fatalf("read %q = %q, %v", destination, got, err)
				}
			}
			t.Run("direct", func(t *testing.T) {
				check(t, name)
			})
			t.Run("hardlink", func(t *testing.T) {
				alias := filepath.Join(dir, name+".alias")
				requireAvailableLink(t, "hardlink", os.Link(name, alias))
				check(t, alias)
			})
		})
	}
}
