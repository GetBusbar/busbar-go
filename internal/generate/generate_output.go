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

// Stage the diagnostic beside its destination so publishing it replaces one
// directory entry atomically, even when the destination is a symlink.
func exportDerived(output string, data []byte, protected ...string) error {
	dir, name := filepath.Split(output)
	// Resolve before joining paths so symlinks followed by ".." retain their
	// meaning in the parent lookup, staging, and rename.
	dir, err := filepath.EvalSymlinks(dir + ".")
	if err != nil {
		return err
	}
	// Validate and publish through the same resolved parent, even if the
	// original path names a directory symlink that changes during export.
	output = filepath.Join(dir, name)
	parent, err := os.Stat(dir)
	if err != nil {
		return err
	}
	target, err := os.Stat(output)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	entry, err := os.Lstat(output)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	staging, err := os.MkdirTemp(dir, ".busbar-derived-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	// Keep the requested basename so the filesystem can compare alternate
	// spellings even when the live protected file does not exist yet.
	staged := filepath.Join(staging, name)
	file, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	for _, path := range protected {
		alias, err := aliasesDiagnostic(path, parent, entry, target, staging)
		if err != nil {
			file.Close()
			return err
		}
		if alias {
			file.Close()
			return fmt.Errorf("derived schema output aliases protected file %s", path)
		}
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(staged, output)
}

func aliasesDiagnostic(path string, parent, entry, target os.FileInfo, staging string) (bool, error) {
	// Protect each entry in a link chain and its eventual target, including
	// one that generation has yet to create.
	for hops := 0; hops < 255; hops++ {
		dir, name := filepath.Split(path)
		protectedParent, err := os.Stat(dir + ".")
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if os.SameFile(parent, protectedParent) {
			_, err := os.Lstat(filepath.Join(staging, name))
			if err == nil {
				return true, nil
			}
			if !os.IsNotExist(err) {
				return false, err
			}
		}
		link, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if os.SameFile(entry, link) || os.SameFile(target, link) {
			return true, nil
		}
		if link.Mode()&os.ModeSymlink == 0 {
			return false, nil
		}
		path, err = os.Readlink(path)
		if err != nil {
			return false, err
		}
		if !filepath.IsAbs(path) {
			// Preserve the order of symlinks and ".." in relative targets.
			path = dir + path
		}
	}
	return false, fmt.Errorf("too many symbolic links at %s", path)
}
