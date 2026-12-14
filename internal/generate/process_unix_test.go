//go:build unix

package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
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
}
