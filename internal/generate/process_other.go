//go:build !unix

package main

import "os/exec"

func configureProcessGroup(_ *exec.Cmd) {}
