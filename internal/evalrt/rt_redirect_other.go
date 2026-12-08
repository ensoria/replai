//go:build !linux

package evalrt

import "syscall"

func replaiRedirectFD(from, to int) {
	_ = syscall.Dup2(from, to)
}
