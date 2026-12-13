//go:build !unix && !windows

package main

import (
	"context"
	"os/exec"
)

func runSubprocess(_ context.Context, cmd *exec.Cmd) error {
	return cmd.Run()
}
