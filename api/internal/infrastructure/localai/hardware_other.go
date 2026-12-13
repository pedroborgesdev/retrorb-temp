//go:build !linux && !windows

package localai

func memoryInfo() (uint64, uint64) { return 0, 0 }
