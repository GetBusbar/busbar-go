package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestDiagnosticProtectsInputsAndClientAliases(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"openapi.json", "client.gen.go"} {
		original := filepath.Join(dir, name)
		if err := os.WriteFile(original, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"direct", "symlink", "hardlink"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				target := original
				if kind != "direct" {
					target = filepath.Join(dir, name+kind)
					var err error
					if kind == "symlink" {
						err = os.Symlink(original, target)
					} else {
						err = os.Link(original, target)
					}
					requireAvailableLink(t, kind, err)
				}
				if err := exportDerived(target, []byte("changed"), original); err == nil {
					t.Fatalf("accepted %s alias of %s", kind, name)
				}
				got, _ := os.ReadFile(original)
				if string(got) != "original" {
					t.Fatal("protected file changed")
				}
			})
		}
	}
}

func TestGenerationFailurePreservesClient(t *testing.T) {
	dir := t.TempDir()
	client := filepath.Join(dir, "client.gen.go")
	os.WriteFile(client, []byte("original"), 0600)
	err := generateOutput(context.Background(), dir, []byte(`{}`), func(_ context.Context, _, output string) error {
		return os.WriteFile(output, []byte("invalid Go"), 0600)
	})
	if err == nil {
		t.Fatal("expected postprocess failure")
	}
	got, _ := os.ReadFile(client)
	if string(got) != "original" {
		t.Fatal("client changed on failure")
	}
	assertNoGenerationTemps(t, dir)
}

const generatedClientFixture = `package busbar
func request() {
	operationPath := busbarOperationPath("./status")
	_ = operationPath
	_ = json.Unmarshal(nil, nil)
}`

func TestConcurrentGenerationIsIsolated(t *testing.T) {
	dir := t.TempDir()
	const workers = 2
	var wg sync.WaitGroup
	defer wg.Wait()
	ready := make(chan string, workers)
	release := make(chan struct{})
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- generateOutput(context.Background(), dir, []byte(`{}`), func(_ context.Context, input, output string) error {
				ready <- filepath.Dir(input)
				<-release
				return os.WriteFile(output, []byte(generatedClientFixture), 0600)
			})
		}()
	}
	var staging [workers]string
	for i := range staging {
		select {
		case staging[i] = <-ready:
		case err := <-errs:
			close(release)
			t.Fatalf("generation finished before reaching the callback: %v", err)
		}
	}
	close(release)
	for range workers {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if staging[0] == staging[1] {
		t.Fatal("shared generation directory")
	}
	assertNoGenerationTemps(t, dir)
}

func TestCanceledGenerationPreservesClient(t *testing.T) {
	dir := t.TempDir()
	client := filepath.Join(dir, "client.gen.go")
	if err := os.WriteFile(client, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := generateOutput(ctx, dir, []byte(`{}`), func(_ context.Context, _, output string) error {
		if err := os.WriteFile(output, []byte(generatedClientFixture), 0600); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected generation cancellation, got %v", err)
	}
	got, err := os.ReadFile(client)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatal("client changed")
	}
	assertNoGenerationTemps(t, dir)
}

func assertNoGenerationTemps(t *testing.T, dir string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, ".busbar-go-generate-*"))
	if err != nil || len(paths) != 0 {
		t.Fatalf("generation files remain: %v (%v)", paths, err)
	}
}

func TestCanceledGenerationDoesNotExportDiagnostic(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("openapi.json", []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", "derived.json")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := generateContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if _, err := os.Stat("derived.json"); !os.IsNotExist(err) {
		t.Fatalf("unexpected diagnostic file: %v", err)
	}
}
