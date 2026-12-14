//go:build unix

package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCanceledToolCommandStopsChildProcess(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("requires the sleep command")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 10 & printf 'started\\n'; wait")

	// A child that survives cancellation would keep the output pipe open and
	// Run would still be waiting for the goroutine that copies its output.
	output, writer := io.Pipe()
	defer output.Close()
	cmd.Stdout = writer
	done := make(chan error, 1)
	go func() {
		err := runSubprocess(ctx, cmd)
		_ = writer.Close()
		done <- err
	}()
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || line != "started\n" {
		t.Fatalf("child start: %q (%v)", line, err)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled command succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("tool child survived cancellation")
	}
}

func TestSubprocessWithDescendantHoldingStdout(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("requires the sleep command")
	}

	t.Run("completion", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		defer writer.Close()
		childInput, inputWriter, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer childInput.Close()
		defer inputWriter.Close()
		cmd := exec.Command("/bin/sh", "-c", "(read -r line && printf '%s\\n' \"$line\") <&3 & exit 0")
		cmd.ExtraFiles = []*os.File{childInput}
		cmd.Stdout = writer
		runErr := runSubprocess(ctx, cmd)
		if err := errors.Join(runErr, writer.Close()); err != nil {
			t.Fatal(err)
		}
		if err := reader.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(inputWriter, "descendant running\n"); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(reader).ReadString('\n')
		if err != nil || line != "descendant running\n" {
			t.Fatalf("expected the descendant to survive normal exit, got %q (%v)", line, err)
		}
	})

	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		// Signal through inherited stdout only after the original parent
		// has exited and been reaped.
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `
parent=$$
(while kill -0 "$parent" 2>/dev/null; do sleep 1; done
 printf 'parent exited\n'
 exec sleep 20) &
exit 0
`)
		reader, writer := io.Pipe()
		defer reader.Close()
		cmd.Stdout = writer
		done := make(chan error, 1)
		go func() {
			err := runSubprocess(ctx, cmd)
			_ = writer.Close()
			done <- err
		}()
		line, err := bufio.NewReader(reader).ReadString('\n')
		if err != nil || line != "parent exited\n" {
			t.Fatalf("descendant output: %q (%v)", line, err)
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation, got %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("descendant kept stdout open after cancellation")
		}
	})

	t.Run("cancellation at parent exit with file-backed stdout", func(t *testing.T) {
		dir := t.TempDir()
		pidFile := filepath.Join(dir, "descendant.pid")
		readyFile := filepath.Join(dir, "ready")
		stdoutFile, err := os.Create(filepath.Join(dir, "stdout.log"))
		if err != nil {
			t.Fatal(err)
		}
		defer stdoutFile.Close()
		aliveReader, aliveWriter, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer aliveReader.Close()

		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		// A file-backed stdout lets cmd.Wait return as soon as the parent exits,
		// even while the background descendant still holds the descriptor.
		// The parent closes fd 3 after spawning sleep so aliveReader observes EOF
		// immediately when the descendant exits, even if it remains a zombie on Linux.
		cmd := exec.Command("/bin/sh", "-c", `
sleep 20 &
child=$!
exec 3>&-
printf '%d\n' "$child" > "$1"
: > "$2"
while [ -f "$2" ]; do sleep 0.01; done
exit 0
`, "sh", pidFile, readyFile)
		cmd.Stdout = stdoutFile
		cmd.ExtraFiles = []*os.File{aliveWriter}
		done := make(chan error, 1)
		go func() {
			done <- runSubprocess(ctx, cmd)
		}()

		deadline := time.Now().Add(3 * time.Second)
		for {
			if _, err := os.Stat(readyFile); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = aliveWriter.Close()
				t.Fatal("descendant did not start")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := aliveWriter.Close(); err != nil {
			t.Fatal(err)
		}
		rawPID, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatal(err)
		}
		childPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = syscall.Kill(childPID, syscall.SIGKILL) })

		// Cancel right as the parent is released to exit.
		cancel()
		_ = os.Remove(readyFile)
		err = <-done
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation error, got %v", err)
		}
		if err := aliveReader.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var buf [1]byte
		if n, err := aliveReader.Read(buf[:]); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("descendant %d survived canceled parent exit: n=%d err=%v", childPID, n, err)
		}
	})
}
