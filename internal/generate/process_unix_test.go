//go:build unix

package main

import (
	"bufio"
	"context"
	"io"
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
	configureProcessGroup(cmd)

	// A child that survives cancellation would keep the output pipe open and
	// Run would still be waiting for the goroutine that copies its output.
	output, writer := io.Pipe()
	defer output.Close()
	cmd.Stdout = writer
	done := make(chan error, 1)
	go func() {
		err := cmd.Run()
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
