//go:build unix

package main

import (
	"context"
	"errors"
	"os/exec"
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
	finished := make(chan struct{})
	groupDone := make(chan error, 1)
	go func() {
		select {
		case <-finished:
			groupDone <- nil
			return
		case <-ctx.Done():
		}
		select {
		case <-finished:
			groupDone <- nil
			return
		default:
		}
		err := syscall.Kill(-pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			err = nil
		}
		groupDone <- err
	}()

	waitErr := cmd.Wait()
	close(finished)
	return errors.Join(waitErr, <-groupDone, ctx.Err())
}
