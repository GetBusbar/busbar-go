package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

type generatorRunner func(context.Context, string, string) error

func runGenerator(ctx context.Context, input, output string) error {
	cmd := exec.CommandContext(ctx, "go", "run", "github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen", "--config=oapi-codegen.yaml", "-o", output, input)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// Stage every invocation beside the destination so publishing is one atomic
// rename. Failed generation, rewriting and cancellation leave the client intact.
func generateOutput(ctx context.Context, dir string, derived []byte, run generatorRunner) error {
	staging, err := os.MkdirTemp(dir, ".busbar-go-generate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	input, output := filepath.Join(staging, "openapi.json"), filepath.Join(staging, "client.gen.go")
	if err := os.WriteFile(input, derived, 0600); err != nil {
		return err
	}
	if err := run(ctx, input, output); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := rewriteJSONDecoders(output); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(output, filepath.Join(dir, "client.gen.go"))
}

// Reject lexical and filesystem aliases before writing diagnostic output. The
// temporary file and rename also avoid truncating any existing linked file.
func exportDerived(output string, data []byte, protected ...string) error {
	absolute, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	target, err := os.Stat(output)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	resolved, resolveErr := filepath.EvalSymlinks(output)
	for _, path := range protected {
		canonical, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if absolute == canonical {
			return fmt.Errorf("derived schema output aliases protected file %s", path)
		}
		info, statErr := os.Stat(path)
		if statErr != nil && !os.IsNotExist(statErr) {
			return statErr
		}
		canonicalResolved, canonicalErr := filepath.EvalSymlinks(path)
		if (target != nil && info != nil && os.SameFile(target, info)) || (resolveErr == nil && canonicalErr == nil && resolved == canonicalResolved) {
			return fmt.Errorf("derived schema output aliases protected file %s", path)
		}
	}
	temp, err := os.CreateTemp(filepath.Dir(output), ".busbar-derived-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), output)
}
