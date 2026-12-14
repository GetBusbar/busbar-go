package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type generatorRunner func(context.Context, string, string) error

func generatorEnv(cmd *exec.Cmd, extra ...string) []string {
	env := slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "GOWORK")
	})
	return append(append(env, extra...), "GOWORK=off")
}

func runGenerator(ctx context.Context, input, output string) error {
	staging := filepath.Dir(input)
	work := filepath.Join(staging, "gotmp")
	if err := os.Mkdir(work, 0700); err != nil {
		return err
	}
	tempEnv := []string{"GOTMPDIR=" + work, "TMPDIR=" + work}

	target, err := os.CreateTemp(staging, "go-host-*")
	if err != nil {
		return err
	}
	host := exec.CommandContext(ctx, "go", "env", "GOHOSTOS", "GOHOSTARCH")
	host.Env = generatorEnv(host, tempEnv...)
	// A file lets Wait return when the parent exits even if a descendant
	// inherited stdout.
	host.Stdout, host.Stderr = target, os.Stderr
	runErr := runSubprocess(ctx, host)
	if err := errors.Join(runErr, target.Close()); err != nil {
		return err
	}
	hostOutput, err := os.ReadFile(target.Name())
	if err != nil {
		return err
	}
	platform := strings.Fields(string(hostOutput))
	if len(platform) != 2 {
		return fmt.Errorf("invalid Go host platform %q", hostOutput)
	}

	executable := filepath.Join(staging, "oapi-codegen")
	if platform[0] == "windows" {
		executable += ".exe"
	}
	build := exec.CommandContext(ctx, "go", "build", "-o", executable, "github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen")
	build.Env = generatorEnv(build, tempEnv...)
	build.Env = append(build.Env, "GOOS="+platform[0], "GOARCH="+platform[1])
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := runSubprocess(ctx, build); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, executable, "--config=oapi-codegen.yaml", "-o", output, input)
	cmd.Env = generatorEnv(cmd, tempEnv...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return runSubprocess(ctx, cmd)
}

// Stage every invocation beside the destination so publishing is one atomic
// rename. Failed generation, rewriting and cancellation leave the client intact.
func generateOutput(ctx context.Context, dir string, schemaDigest [sha256.Size]byte, derived []byte, run generatorRunner) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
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
		return errors.Join(ctx.Err(), err)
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
	unlock, err := lockPublication(ctx, dir)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := os.ReadFile(filepath.Join(dir, "openapi.json"))
	if err != nil {
		return err
	}
	if sha256.Sum256(current) != schemaDigest {
		return fmt.Errorf("openapi.json changed during generation")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(output, filepath.Join(dir, "client.gen.go"))
}

const publicationLockName = ".busbar-go-publication.lock"

var publishLockTimeout = 30 * time.Second

// Hold this lock across the schema check and client rename. A schema refresh
// that replaces openapi.json concurrently must use the same lock.
func lockPublication(ctx context.Context, dir string) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, publishLockTimeout)
	defer cancel()
	path := filepath.Join(dir, publicationLockName)
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("could not acquire publication lock %s: %w; see RELEASING.md for stale lock recovery", path, err)
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			return func() {
				_ = file.Close()
				_ = os.Remove(path)
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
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
