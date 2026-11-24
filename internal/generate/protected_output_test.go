package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
