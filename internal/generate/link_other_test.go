//go:build !windows

package main

func linkPrivilegeUnavailable(error) bool {
	return false
}
