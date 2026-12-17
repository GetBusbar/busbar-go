package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readCanonicalSchema(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func withStubGeneratorRunner(t *testing.T, fn generatorRunner) {
	t.Helper()
	prev := defaultGeneratorRunner
	defaultGeneratorRunner = fn
	t.Cleanup(func() { defaultGeneratorRunner = prev })
}

func TestGenerateRefusesProtectedDiagnosticAliases(t *testing.T) {
	input := readCanonicalSchema(t)
	for _, protected := range []string{"openapi.json", "custom-template.tmpl", "client.gen.go", publicationLockName} {
		for _, kind := range []string{"direct", "symlink", "hardlink"} {
			t.Run(protected+"/"+kind, func(t *testing.T) {
				t.Chdir(t.TempDir())
				writeDiagnosticFixtures(t, input)
				if protected == publicationLockName {
					if err := os.WriteFile(publicationLockName, []byte("lock fixture"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				called := false
				withStubGeneratorRunner(t, func(_ context.Context, _, _ string) error {
					called = true
					return errors.New("runner should not be called")
				})

				original, err := os.ReadFile(protected)
				if err != nil {
					t.Fatal(err)
				}
				output := protected
				if kind != "direct" {
					output = "diagnostic.json"
					if kind == "symlink" {
						err = os.Symlink(protected, output)
					} else {
						err = os.Link(protected, output)
					}
					requireAvailableLink(t, kind, err)
				}
				t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", output)
				if err := generate(); err == nil || !strings.Contains(err.Error(), "derived schema output aliases protected file "+protected) {
					t.Fatalf("expected alias rejection, got %v", err)
				}
				if called {
					t.Fatal("generator ran despite alias rejection")
				}
				got, err := os.ReadFile(protected)
				if err != nil || !bytes.Equal(got, original) {
					t.Fatalf("protected input changed: %q (%v)", got, err)
				}
			})
		}
	}
}

func TestGenerateExportsDerivedSchemaAndRunsInProcess(t *testing.T) {
	input := readCanonicalSchema(t)
	t.Chdir(t.TempDir())
	writeDiagnosticFixtures(t, input)
	if err := os.WriteFile("client.gen.go", []byte("stale client sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	withStubGeneratorRunner(t, func(_ context.Context, stagedInput, stagedOutput string) error {
		called = true
		if filepath.Dir(stagedInput) != filepath.Dir(stagedOutput) {
			return errors.New("staged input and output must share staging dir")
		}
		if _, err := os.Stat(stagedInput); err != nil {
			return err
		}
		if _, err := os.Stat("diagnostic.json"); err != nil {
			return err
		}
		return os.WriteFile(stagedOutput, []byte(generatedClientFixture), 0600)
	})
	t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", "diagnostic.json")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := generateContext(ctx); err != nil {
		t.Fatal(err)
	}
	want, err := deriveSchema(input)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("diagnostic.json")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("diagnostic = %q, want %q (%v)", got, want, err)
	}
	if !called {
		t.Fatal("generator runner was not called after exporting the derived schema")
	}
	client, err := os.ReadFile("client.gen.go")
	if err != nil || !bytes.Equal(client, []byte(publishedClientFixture)) {
		t.Fatalf("client.gen.go = %q, want published stub output %q (%v)", client, publishedClientFixture, err)
	}
	assertNoGenerationTemps(t, ".")
}

func writeDiagnosticFixtures(t *testing.T, input []byte) {
	t.Helper()
	for name, content := range map[string]string{
		"openapi.json":         string(input),
		"oapi-codegen.yaml":    "output-options:\n  user-templates:\n    client.tmpl: custom-template.tmpl\n",
		"custom-template.tmpl": "template fixture",
		"client.gen.go":        generatedClientFixture,
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
