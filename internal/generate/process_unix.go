//go:build unix

package main

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"syscall"
)

func runSubprocess(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var attrs syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attrs = *cmd.SysProcAttr
	}
	attrs.Setpgid = true
	attrs.Pgid = 0
	cmd.SysProcAttr = &attrs
	cmd.Cancel = nil
	cmd.WaitDelay = 0
	if err := cmd.Start(); err != nil {
		return err
	}

	pid := cmd.Process.Pid
	killGroup := func() error {
		err := syscall.Kill(-pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}

	var (
		mu             sync.Mutex
		finished       bool
		watcherClaimed bool
		cancelErr      error
	)
	doneCh := make(chan struct{})
	groupDone := make(chan error, 1)
	go func() {
		select {
		case <-doneCh:
			groupDone <- nil
			return
		case <-ctx.Done():
		}
		mu.Lock()
		if finished {
			mu.Unlock()
			groupDone <- nil
			return
		}
		watcherClaimed = true
		cancelErr = ctx.Err()
		mu.Unlock()
		groupDone <- killGroup()
	}()

	waitErr := cmd.Wait()
	mu.Lock()
	var needKill bool
	if !watcherClaimed {
		finished = true
		if err := ctx.Err(); err != nil {
			cancelErr = err
			needKill = true
		}
	}
	finalCancelErr := cancelErr
	mu.Unlock()
	close(doneCh)
	killErr := <-groupDone
	if needKill {
		killErr = errors.Join(killErr, killGroup())
	}
	return errors.Join(waitErr, killErr, finalCancelErr)
}
