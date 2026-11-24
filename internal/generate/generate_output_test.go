package main

import (
	"context"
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
			target := original
			if kind != "direct" {
				target = filepath.Join(dir, name+kind)
				var err error
				if kind == "symlink" {
					err = os.Symlink(original, target)
				} else {
					err = os.Link(original, target)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := exportDerived(target, []byte("changed"), original); err == nil {
				t.Fatalf("accepted %s alias of %s", kind, name)
			}
			got, _ := os.ReadFile(original)
			if string(got) != "original" {
				t.Fatal("protected file changed")
			}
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

func TestConcurrentGenerationIsIsolated(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	ready := make(chan string, 2)
	release := make(chan struct{})
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- generateOutput(context.Background(), dir, []byte(`{}`), func(_ context.Context, input, output string) error {
				ready <- filepath.Dir(input)
				<-release
				const generated = `package busbar
func request() {
	operationPath := busbarOperationPath("./status")
	_ = operationPath
	_ = json.Unmarshal(nil, nil)
}`
				return os.WriteFile(output, []byte(generated), 0600)
			})
		}()
	}
	a, b := <-ready, <-ready
	close(release)
	wg.Wait()
	close(errs)
	if a == b {
		t.Fatal("shared generation directory")
	}
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	assertNoGenerationTemps(t, dir)
}

func TestCanceledGenerationPreservesClient(t *testing.T) {
	dir := t.TempDir()
	client := filepath.Join(dir, "client.gen.go")
	os.WriteFile(client, []byte("original"), 0600)
	ctx, cancel := context.WithCancel(context.Background())
	err := generateOutput(ctx, dir, []byte(`{}`), func(ctx context.Context, _, output string) error {
		os.WriteFile(output, []byte("package busbar\n"), 0600)
		cancel()
		return ctx.Err()
	})
	if err == nil {
		t.Fatal("expected cancellation")
	}
	got, _ := os.ReadFile(client)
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
