package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Uses the original entrypoint so this regression compiles before the fix.
func TestGenerateRefusesCanonicalDiagnosticAlias(t *testing.T) {
	for _, kind := range []string{"direct", "symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			original := []byte(`{"openapi":"3.0.0","info":{"title":"test","version":"1"},"paths":{}}`)
			if err := os.WriteFile("openapi.json", original, 0600); err != nil {
				t.Fatal(err)
			}
			// A failed fake generator avoids downloading or executing a real compiler.
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			output := "openapi.json"
			if kind != "direct" {
				output = "diagnostic.json"
				var err error
				if kind == "symlink" {
					err = os.Symlink("openapi.json", output)
				} else {
					err = os.Link("openapi.json", output)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", output)
			if err := generate(); err == nil {
				t.Fatal("expected protected output rejection")
			}
			got, err := os.ReadFile("openapi.json")
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(original) {
				t.Fatal("diagnostic export overwrote canonical schema")
			}
		})
	}
}
