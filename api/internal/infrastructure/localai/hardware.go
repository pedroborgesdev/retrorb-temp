package localai

import (
	"runtime"

	"github.com/klauspost/cpuid/v2"

	"retrorb/api/internal/domain"
)

func DetectHardware() domain.LocalAIHardware {
	total, available := memoryInfo()
	_, supported := PinnedArtifacts().Runtimes[platformKey()]
	h := domain.LocalAIHardware{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), AVX2: cpuid.CPU.Supports(cpuid.AVX2), TotalMemoryBytes: total, AvailableMemoryBytes: available, Compatible: supported}
	if !supported {
		h.Reason = "unsupported_platform"
	} else if total == 0 {
		h.Compatible = false
		h.Reason = "memory_unknown"
	} else if total < 2500<<20 {
		h.Compatible = false
		h.Reason = "low_total_memory"
	}
	return h
}
