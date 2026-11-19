package main

import (
	"errors"
	"syscall"
)

func linkPrivilegeUnavailable(err error) bool {
	return errors.Is(err, syscall.ERROR_PRIVILEGE_NOT_HELD)
}
