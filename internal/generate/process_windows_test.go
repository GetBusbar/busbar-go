//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestJobExtendedLimitsABI(t *testing.T) {
	var wantSize, wantOffset uintptr = 144, 64
	if unsafe.Sizeof(uintptr(0)) == 4 {
		wantSize, wantOffset = 112, 48
	}
	if size := unsafe.Sizeof(jobExtendedLimits{}); size != wantSize {
		t.Errorf("jobExtendedLimits size = %d, want %d", size, wantSize)
	}
	if offset := unsafe.Offsetof(jobExtendedLimits{}.ioCounters); offset != wantOffset {
		t.Errorf("ioCounters offset = %d, want %d", offset, wantOffset)
	}
}

func TestWindowsSubprocessCancellation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestWindowsSubprocessHelper$")
	cmd.Env = append(os.Environ(), "BUSBAR_WINDOWS_SUBPROCESS_HELPER=parent")
	// A pipe-drain timeout can be masked by the killed parent's ExitError.
	// Require completion before exec can close the pipe itself.
	cmd.WaitDelay = 10 * time.Second
	reader, writer := io.Pipe()
	defer reader.Close()
	cmd.Stdout, cmd.Stderr = writer, os.Stderr
	done := make(chan error, 1)
	go func() {
		err := runSubprocess(ctx, cmd)
		_ = writer.Close()
		done <- err
	}()

	var pid uint32
	if _, err := fmt.Fscanln(reader, &pid); err != nil {
		t.Fatalf("read descendant PID: %v", err)
	}
	descendant, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		t.Fatalf("open descendant process: %v", err)
	}
	defer syscall.CloseHandle(descendant)

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || errors.Is(err, exec.ErrWaitDelay) {
			t.Fatalf("expected cancellation without a pipe drain timeout, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subprocess did not return after cancellation")
	}
	if status, err := syscall.WaitForSingleObject(descendant, 1000); err != nil || status != syscall.WAIT_OBJECT_0 {
		t.Fatalf("descendant still running: wait status %d (%v)", status, err)
	}
}

func TestWindowsSubprocessHelper(t *testing.T) {
	switch os.Getenv("BUSBAR_WINDOWS_SUBPROCESS_HELPER") {
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^TestWindowsSubprocessHelper$")
		child.Env = append(os.Environ(), "BUSBAR_WINDOWS_SUBPROCESS_HELPER=descendant")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		fmt.Println(child.Process.Pid)
		if err := child.Wait(); err != nil {
			t.Fatal(err)
		}
	case "descendant":
		time.Sleep(30 * time.Second)
	}
}
