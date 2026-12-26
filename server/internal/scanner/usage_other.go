//go:build !linux && !windows

package scanner

// watch knows nothing here; the processor time comes with the end of the process.
func watch(int) func() Usage { return func() Usage { return Usage{} } }
