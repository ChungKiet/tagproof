package main

import "syscall"

// closeToNeighbours keeps the browsers, which run as the same user, from reading the environment and the memory of this
// process under /proc: the token and the mail password are there. Without a sandbox (Docker's default) a page that
// breaks out of its browser would only have to open a file.
func closeToNeighbours() error {
	const setDumpable = 4 // PR_SET_DUMPABLE
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, setDumpable, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
