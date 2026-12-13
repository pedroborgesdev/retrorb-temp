package downloader

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SegmentState tracks persisted byte progress for one contiguous range [Start, End].
type SegmentState struct {
	Start      int64 `json:"start"`
	End        int64 `json:"end"`
	Downloaded int64 `json:"downloaded"`
	Completed  bool  `json:"completed"`
}

// DownloadState persists download resume metadata next to the partial file on disk.
type DownloadState struct {
	Filename     string         `json:"filename"`
	URL          string         `json:"url"`
	TotalSize    int64          `json:"total_size"`
	ETag         string         `json:"etag,omitempty"`
	LastModified string         `json:"last_modified,omitempty"`
	UpdatedAt    string         `json:"updated_at"`
	Segments     []SegmentState `json:"segments"`
}

// LoadState reads and validates a persisted JSON download state file.
func LoadState(path string) (DownloadState, error) {
	if strings.TrimSpace(path) == "" {
		return DownloadState{}, os.ErrNotExist
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return DownloadState{}, err
	}
	var state DownloadState
	if err := json.Unmarshal(raw, &state); err != nil {
		return DownloadState{}, err
	}
	if state.TotalSize <= 0 || len(state.Segments) == 0 {
		return DownloadState{}, errors.New("invalid download state")
	}
	return state, nil
}

// SaveState writes state atomically using a temporary file rename.
func SaveState(path string, state DownloadState) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// CanResume verifies that saved state matches totalSize, validator headers (ETag/Last-Modified),
// and defines a valid non-overlapping cover of [0, totalSize-1].
func CanResume(state DownloadState, totalSize int64, etag, lastModified string) bool {
	if totalSize <= 0 || state.TotalSize != totalSize || len(state.Segments) == 0 {
		return false
	}
	if state.ETag != "" && etag != "" && state.ETag != etag {
		return false
	}
	if state.ETag == "" && etag != "" && state.LastModified != "" && lastModified != "" && state.LastModified != lastModified {
		return false
	}
	if state.LastModified != "" && lastModified != "" && state.ETag == "" && state.LastModified != lastModified {
		return false
	}

	ordered := append([]SegmentState(nil), state.Segments...)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].Start < ordered[j].Start
	})

	var expectedStart int64
	for _, seg := range ordered {
		if seg.Start != expectedStart || seg.End < seg.Start {
			return false
		}
		segLen := seg.End - seg.Start + 1
		if seg.Downloaded < 0 || seg.Downloaded > segLen {
			return false
		}
		expectedStart = seg.End + 1
	}
	return expectedStart == totalSize
}
