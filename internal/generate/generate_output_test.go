package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGeneratorEnvDisablesInheritedWorkspace(t *testing.T) {
	t.Setenv("GOWORK", filepath.Join(t.TempDir(), "go.work"))
	t.Setenv("BUSBAR_GENERATOR_ENV_TEST", "preserved")
	build := exec.Command("go", "build")
	build.Env = generatorEnv(build, "GOOS=linux")
	var workspaceEntries []string
	for _, entry := range build.Env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, "GOWORK") {
			workspaceEntries = append(workspaceEntries, entry)
		}
	}
	if !slices.Equal(workspaceEntries, []string{"GOWORK=off"}) {
		t.Fatalf("workspace entries = %v, want only GOWORK=off", workspaceEntries)
	}
	for _, entry := range []string{"BUSBAR_GENERATOR_ENV_TEST=preserved", "GOOS=linux"} {
		if !slices.Contains(build.Env, entry) {
			t.Errorf("build environment missing %s", entry)
		}
	}
}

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
	digest := writeGenerationSchema(t, dir, `{}`)
	client := filepath.Join(dir, "client.gen.go")
	os.WriteFile(client, []byte("original"), 0600)
	err := generateOutput(context.Background(), dir, digest, []byte(`{}`), func(_ context.Context, _, output string) error {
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
	digest := writeGenerationSchema(t, dir, `{}`)
	client := filepath.Join(dir, "client.gen.go")
	if err := os.WriteFile(client, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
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
			errs <- generateOutput(context.Background(), dir, digest, []byte(`{}`), func(_ context.Context, input, output string) error {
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
	got, err := os.ReadFile(client)
	if err != nil {
		t.Fatal(err)
	}
	want := "package busbar\n\nfunc request() {\n\toperationPath := \"./status\"\n\t_ = operationPath\n\t_ = unmarshalJSONExact(nil, nil)\n}\n"
	if !bytes.Equal(got, []byte(want)) {
		t.Fatalf("published client = %q, want %q", got, want)
	}
	assertNoGenerationTemps(t, dir)
}

func TestCanceledGenerationPreservesClient(t *testing.T) {
	dir := t.TempDir()
	digest := writeGenerationSchema(t, dir, `{}`)
	client := filepath.Join(dir, "client.gen.go")
	if err := os.WriteFile(client, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := generateOutput(ctx, dir, digest, []byte(`{}`), func(_ context.Context, _, output string) error {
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
	for _, pattern := range []string{".busbar-go-generate-*", ".busbar-derived-*"} {
		paths, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil || len(paths) != 0 {
			t.Fatalf("generation files remain (%s): %v (%v)", pattern, paths, err)
		}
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

func writeGenerationSchema(t *testing.T, dir, schema string) [sha256.Size]byte {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "openapi.json"), []byte(schema), 0600); err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256([]byte(schema))
}

func TestStaleGenerationCannotReplaceNewClient(t *testing.T) {
	dir := t.TempDir()
	oldDigest := writeGenerationSchema(t, dir, `{"description":"old"}`)
	newFixture := strings.ReplaceAll(generatedClientFixture, "status", "updated")
	err := generateOutput(t.Context(), dir, oldDigest, []byte(`{}`), func(ctx context.Context, _, output string) error {
		newDigest := writeGenerationSchema(t, dir, `{"description":"new"}`)
		err := generateOutput(ctx, dir, newDigest, []byte(`{}`), func(_ context.Context, _, output string) error {
			return os.WriteFile(output, []byte(newFixture), 0600)
		})
		if err != nil {
			t.Fatal(err)
		}
		return os.WriteFile(output, []byte(generatedClientFixture), 0600)
	})
	if err == nil || !strings.Contains(err.Error(), "openapi.json changed") {
		t.Fatalf("stale generation error = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "client.gen.go"))
	if err != nil || !strings.Contains(string(got), `operationPath := "./updated"`) {
		t.Fatalf("new client was not kept: %s (%v)", got, err)
	}
	assertNoGenerationTemps(t, dir)
}

func TestGenerateOutputWaitsForPublicationLock(t *testing.T) {
	dir := t.TempDir()
	digest := writeGenerationSchema(t, dir, `{}`)
	client := filepath.Join(dir, "client.gen.go")
	original := []byte("original")
	if err := os.WriteFile(client, original, 0600); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockPublication(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	previousTimeout := publishLockTimeout
	publishLockTimeout = 25 * time.Millisecond
	t.Cleanup(func() { publishLockTimeout = previousTimeout })
	err = generateOutput(t.Context(), dir, digest, []byte(`{}`), func(_ context.Context, _, output string) error {
		return os.WriteFile(output, []byte(generatedClientFixture), 0600)
	})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), publicationLockName) {
		t.Fatalf("generateOutput error = %v, want publication lock deadline exceeded", err)
	}
	got, err := os.ReadFile(client)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("client = %q (%v), want %q", got, err, original)
	}
	assertNoGenerationTemps(t, dir)
}

func TestPublicationLockTimeoutReportsRecoveryAndLeavesExistingLock(t *testing.T) {
	dir := t.TempDir()
	unlock, err := lockPublication(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	path := filepath.Join(dir, publicationLockName)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("caller deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		defer cancel()
		_, err = lockPublication(ctx, dir)
		if !errors.Is(err, context.DeadlineExceeded) ||
			!strings.Contains(err.Error(), path) ||
			!strings.Contains(err.Error(), "RELEASING.md") {
			t.Fatalf("expected a timeout naming %s and RELEASING.md, got %v", path, err)
		}
	})
	t.Run("internal timeout", func(t *testing.T) {
		previousTimeout := publishLockTimeout
		publishLockTimeout = 25 * time.Millisecond
		t.Cleanup(func() { publishLockTimeout = previousTimeout })
		_, err = lockPublication(context.Background(), dir)
		if !errors.Is(err, context.DeadlineExceeded) ||
			!strings.Contains(err.Error(), path) ||
			!strings.Contains(err.Error(), "RELEASING.md") {
			t.Fatalf("expected internal timeout naming %s and RELEASING.md, got %v", path, err)
		}
	})
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("publication lock removed or replaced while held: %v", err)
	}
}
