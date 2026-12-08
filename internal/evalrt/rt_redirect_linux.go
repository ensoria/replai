package evalrt

import "syscall"

func replaiRedirectFD(from, to int) {
	// Dup3 is available on Linux architectures that lack Dup2.
	_ = syscall.Dup3(from, to, 0)
}
