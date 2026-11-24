package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type generatorRunner func(context.Context, string, string) error

func runGenerator(ctx context.Context, input, output string) error {
	// Resolve the pinned tool for the Go host. A target-specific runner printed
	// by go tool -n would otherwise be indistinguishable from a path with spaces.
	host := exec.CommandContext(ctx, "go", "env", "GOHOSTOS", "GOHOSTARCH")
	host.Stderr = os.Stderr
	target, err := host.Output()
	if err != nil {
		return err
	}
	platform := strings.Fields(string(target))
	if len(platform) != 2 {
		return fmt.Errorf("invalid Go host platform %q", target)
	}
	resolve := exec.CommandContext(ctx, "go", "tool", "-n", "github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen")
	resolve.Env = append(resolve.Environ(), "GOOS="+platform[0], "GOARCH="+platform[1])
	resolve.Stderr = os.Stderr
	executable, err := resolve.Output()
	if err != nil {
		return err
	}
	// Start the actual writer as our child so cancellation joins it before
	// generateOutput removes its staging directory.
	cmd := exec.CommandContext(ctx, strings.TrimSpace(string(executable)), "--config=oapi-codegen.yaml", "-o", output, input)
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
	// Preserve directory components so a symlink followed by ".." has the same
	// meaning during the identity check, staging, and rename.
	outputDir, outputName := filepath.Split(output)
	outputDir += "."
	parent, err := os.Stat(outputDir)
	if err != nil {
		return err
	}
	for _, path := range protected {
		canonical, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if absolute == canonical {
			return fmt.Errorf("derived schema output aliases protected file %s", path)
		}
		dir, name := filepath.Split(path)
		if outputName == name {
			protectedParent, err := os.Stat(dir + ".")
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if protectedParent != nil && os.SameFile(parent, protectedParent) {
				return fmt.Errorf("derived schema output aliases protected file %s", path)
			}
		}
		info, statErr := os.Stat(path)
		if os.IsNotExist(statErr) {
			entry, err := os.Lstat(path)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if entry != nil && entry.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("protected path %s is a dangling symlink", path)
			}
		} else if statErr != nil {
			return statErr
		}
		if target != nil && info != nil && os.SameFile(target, info) {
			return fmt.Errorf("derived schema output aliases protected file %s", path)
		}
	}
	temp, err := os.CreateTemp(outputDir, ".busbar-derived-*")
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
