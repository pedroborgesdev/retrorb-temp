// Package localai owns the optional CPU description engine. It has no dependency
// on emulators, providers, HTTP handlers, or application services.
package localai

import (
	"embed"
	"encoding/json"
	"path/filepath"
	"runtime"
	"time"

	"retrorb/api/internal/domain"
)

const (
	PromptVersion          = "description-v5"
	MinimumAvailableMemory = 750 << 20
	GenerationTimeout      = 120 * time.Second
	maxDownloadBytes       = 512 << 20
	maxExtractedBytes      = 512 << 20
)

//go:embed artifacts.json
var artifactJSON []byte

//go:embed licenses/*
var licenseFiles embed.FS

type Artifact struct {
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
	Format   string `json:"format,omitempty"`
	Size     int64  `json:"size,omitempty"`
	ID       string `json:"id,omitempty"`
	Filename string `json:"filename,omitempty"`
	License  string `json:"license,omitempty"`
}

type Artifacts struct {
	RuntimeVersion string              `json:"runtime_version"`
	Model          Artifact            `json:"model"`
	Runtimes       map[string]Artifact `json:"runtimes"`
}

func PinnedArtifacts() Artifacts {
	var a Artifacts
	if err := json.Unmarshal(artifactJSON, &a); err != nil {
		panic(err)
	}
	return a
}

func platformKey() string { return runtime.GOOS + "/" + runtime.GOARCH }

type Config struct{ Dir string }

func DefaultConfig(dataDir string) Config { return Config{Dir: filepath.Join(dataDir, "ai")} }

func normalizeOptions(o domain.LocalAIOptions) domain.LocalAIOptions {
	if o.Threads < 1 {
		o.Threads = 2
	}
	if o.Threads > 8 {
		o.Threads = 8
	}
	if o.Threads > runtime.NumCPU() {
		o.Threads = runtime.NumCPU()
	}
	if o.IdleSeconds < 5 {
		o.IdleSeconds = 15
	}
	if o.IdleSeconds > 300 {
		o.IdleSeconds = 300
	}
	if o.PauseWhileGaming == nil {
		v := true
		o.PauseWhileGaming = &v
	}
	return o
}
