package downloader

import (
	"sort"
	"sync"
	"time"
)

type segmentWork struct {
	ID         int
	Start      int64
	End        int64
	Downloaded int64
	Reserved   int64
	Active     bool
	Completed  bool
}

// segmentAssignment gives a worker a snapshot of the byte segment it owns when starting an HTTP Range request.
type segmentAssignment struct {
	ID         int
	Start      int64
	End        int64
	Downloaded int64
}

// segmentScheduler coordinates lock-safe segment allocation, non-overlapping WriteAt bounds, and dynamic chunk splitting.
type segmentScheduler struct {
	mu           sync.Mutex
	totalSize    int64
	minChunkSize int64
	segments     []segmentWork
	totalDone    int64
}

func newSegmentScheduler(totalSize int64, initialSegments int, minChunkSize int64) *segmentScheduler {
	if minChunkSize < 1 {
		minChunkSize = 1
	}
	if initialSegments < 1 {
		initialSegments = 1
	}
	maxSegsBySize := int(totalSize / minChunkSize)
	if maxSegsBySize < 1 {
		maxSegsBySize = 1
	}
	if initialSegments > maxSegsBySize {
		initialSegments = maxSegsBySize
	}
	if int64(initialSegments) > totalSize {
		initialSegments = int(totalSize)
	}

	chunkSize := totalSize / int64(initialSegments)
	remainder := totalSize % int64(initialSegments)
	segments := make([]segmentWork, 0, initialSegments)

	var cursor int64
	for i := 0; i < initialSegments; i++ {
		sz := chunkSize
		if int64(i) < remainder {
			sz++
		}
		end := cursor + sz - 1
		segments = append(segments, segmentWork{
			ID:    i,
			Start: cursor,
			End:   end,
		})
		cursor = end + 1
	}

	return &segmentScheduler{
		totalSize:    totalSize,
		minChunkSize: minChunkSize,
		segments:     segments,
	}
}

func newSegmentSchedulerFromState(state DownloadState, minChunkSize int64) *segmentScheduler {
	if minChunkSize < 1 {
		minChunkSize = 1
	}
	segments := make([]segmentWork, 0, len(state.Segments))
	var totalDone int64
	for i, seg := range state.Segments {
		segLen := seg.End - seg.Start + 1
		completed := seg.Completed || seg.Downloaded >= segLen
		downloaded := seg.Downloaded
		if completed {
			downloaded = segLen
		}
		totalDone += downloaded
		segments = append(segments, segmentWork{
			ID:         i,
			Start:      seg.Start,
			End:        seg.End,
			Downloaded: downloaded,
			Reserved:   downloaded,
			Completed:  completed,
		})
	}
	return &segmentScheduler{
		totalSize:    state.TotalSize,
		minChunkSize: minChunkSize,
		segments:     segments,
		totalDone:    totalDone,
	}
}

// ClaimWork returns an unstarted/stalled segment first, or dynamically splits the largest remaining
// active segment in half when allowSplit is true and at least 2*minChunkSize unreserved bytes remain.
func (s *segmentScheduler) ClaimWork(allowSplit bool) (segmentAssignment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.segments {
		seg := &s.segments[i]
		if !seg.Completed && !seg.Active {
			seg.Active = true
			seg.Reserved = seg.Downloaded
			return segmentAssignment{
				ID:         seg.ID,
				Start:      seg.Start,
				End:        seg.End,
				Downloaded: seg.Downloaded,
			}, true
		}
	}

	if !allowSplit {
		return segmentAssignment{}, false
	}

	bestIdx := -1
	var bestRemaining int64
	for i := range s.segments {
		seg := &s.segments[i]
		if seg.Completed || !seg.Active {
			continue
		}
		used := seg.Reserved
		if seg.Downloaded > used {
			used = seg.Downloaded
		}
		nextUnreserved := seg.Start + used
		if nextUnreserved > seg.End {
			continue
		}
		remaining := seg.End - nextUnreserved + 1
		if remaining >= 2*s.minChunkSize && remaining > bestRemaining {
			bestRemaining = remaining
			bestIdx = i
		}
	}

	if bestIdx < 0 {
		return segmentAssignment{}, false
	}

	donor := &s.segments[bestIdx]
	used := donor.Reserved
	if donor.Downloaded > used {
		used = donor.Downloaded
	}
	nextUnreserved := donor.Start + used
	remaining := donor.End - nextUnreserved + 1
	splitPoint := nextUnreserved + (remaining / 2)
	if splitPoint <= nextUnreserved || splitPoint > donor.End {
		return segmentAssignment{}, false
	}

	oldEnd := donor.End
	donor.End = splitPoint - 1

	newID := len(s.segments)
	s.segments = append(s.segments, segmentWork{
		ID:     newID,
		Start:  splitPoint,
		End:    oldEnd,
		Active: true,
	})
	return segmentAssignment{
		ID:    newID,
		Start: splitPoint,
		End:   oldEnd,
	}, true
}

// BeginWrite reserves up to n bytes at the segment's current cursor, clamping to the latest
// segment End boundary so dynamic splits cannot cause overlapping writes.
func (s *segmentScheduler) BeginWrite(segID int, n int64) (offset int64, allowed int64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if segID < 0 || segID >= len(s.segments) || n <= 0 {
		return 0, 0, false
	}
	seg := &s.segments[segID]
	if seg.Completed {
		return 0, 0, false
	}
	offset = seg.Start + seg.Downloaded
	if offset > seg.End {
		seg.Completed = true
		seg.Active = false
		return 0, 0, false
	}
	maxRemaining := seg.End - offset + 1
	allowed = n
	if allowed > maxRemaining {
		allowed = maxRemaining
	}
	seg.Reserved = seg.Downloaded + allowed
	return offset, allowed, allowed > 0
}

// CommitWrite records written bytes after a successful WriteAt and marks completion if the segment end was reached.
func (s *segmentScheduler) CommitWrite(segID int, written int64) (segmentDone bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if segID < 0 || segID >= len(s.segments) {
		return true
	}
	seg := &s.segments[segID]
	if written > 0 {
		seg.Downloaded += written
		seg.Reserved = seg.Downloaded
		s.totalDone += written
	}
	if seg.Start+seg.Downloaded > seg.End {
		seg.Downloaded = seg.End - seg.Start + 1
		seg.Reserved = seg.Downloaded
		seg.Completed = true
		seg.Active = false
		return true
	}
	return false
}

// ReleaseSegment releases an incomplete active segment back to pending so another worker can resume it.
func (s *segmentScheduler) ReleaseSegment(segID int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if segID < 0 || segID >= len(s.segments) {
		return
	}
	seg := &s.segments[segID]
	seg.Active = false
	seg.Reserved = seg.Downloaded
	if seg.Start+seg.Downloaded > seg.End {
		seg.Completed = true
	}
}

func (s *segmentScheduler) TotalDownloaded() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.totalDone
}

func (s *segmentScheduler) AllCompleted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.segments {
		if !s.segments[i].Completed {
			return false
		}
	}
	return len(s.segments) > 0
}

func (s *segmentScheduler) HasWork(allowSplit bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.segments {
		seg := &s.segments[i]
		if !seg.Completed && !seg.Active {
			return true
		}
		if allowSplit && !seg.Completed && seg.Active {
			used := seg.Reserved
			if seg.Downloaded > used {
				used = seg.Downloaded
			}
			remaining := seg.End - (seg.Start + used) + 1
			if remaining >= 2*s.minChunkSize {
				return true
			}
		}
	}
	return false
}

func (s *segmentScheduler) SnapshotState(filename, url, etag, lastModified string) DownloadState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SegmentState, len(s.segments))
	for i, seg := range s.segments {
		out[i] = SegmentState{
			Start:      seg.Start,
			End:        seg.End,
			Downloaded: seg.Downloaded,
			Completed:  seg.Completed,
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Start < out[j].Start
	})
	return DownloadState{
		Filename:     filename,
		URL:          url,
		TotalSize:    s.totalSize,
		ETag:         etag,
		LastModified: lastModified,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
		Segments:     out,
	}
}
