//go:build !linux && !darwin && !windows

package health

func diskFree(string) int64 { return 0 }
