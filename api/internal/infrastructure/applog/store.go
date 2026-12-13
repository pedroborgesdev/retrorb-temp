package applog

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultLogFilename   = "retrorb.log"
	defaultMaxFileBytes  = 10 << 20 // 10 MiB
	defaultRingCapacity  = 2000
	defaultQueryLimit    = 500
	maxQueryLimit        = 2000
	maxLoadScanLineBytes = 1024 * 1024
)

// Options configures file rotation and ring buffer sizing for Store.
type Options struct {
	Filename     string
	MaxFileBytes int64
	RingCapacity int
}

// DefaultOptions returns standard file rotation and buffer defaults.
func DefaultOptions() Options {
	return Options{
		Filename:     defaultLogFilename,
		MaxFileBytes: defaultMaxFileBytes,
		RingCapacity: defaultRingCapacity,
	}
}

// Store persists INFO and ERROR entries as JSON lines in a rotating .log file
// while keeping a bounded recent slice in memory for fast queries.
type Store struct {
	mu           sync.Mutex
	logsDir      string
	filePath     string
	maxFileBytes int64
	ringCap      int

	file     *os.File
	fileSize int64
	nextID   int64
	ring     []Entry
	closed   bool
}

// Open initializes a rotating .log store inside logsDir, pre-loading existing buffered entries.
func Open(logsDir string, opts Options) (*Store, error) {
	cleanedDir := strings.TrimSpace(logsDir)
	if cleanedDir == "" {
		return nil, errors.New("logs directory cannot be empty")
	}
	if abs, err := filepath.Abs(cleanedDir); err == nil {
		cleanedDir = abs
	}
	if err := os.MkdirAll(cleanedDir, 0o755); err != nil {
		return nil, fmt.Errorf("create logs dir: %w", err)
	}

	filename := strings.TrimSpace(opts.Filename)
	if filename == "" {
		filename = defaultLogFilename
	}
	maxFileBytes := opts.MaxFileBytes
	if maxFileBytes <= 0 {
		maxFileBytes = defaultMaxFileBytes
	}
	ringCap := opts.RingCapacity
	if ringCap <= 0 {
		ringCap = defaultRingCapacity
	}

	filePath := filepath.Join(cleanedDir, filename)
	s := &Store{
		logsDir:      cleanedDir,
		filePath:     filePath,
		maxFileBytes: maxFileBytes,
		ringCap:      ringCap,
		nextID:       1,
		ring:         make([]Entry, 0, min(ringCap, 256)),
	}

	if err := s.loadExisting(); err != nil {
		return nil, err
	}
	if err := s.openAppendFile(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadExisting() error {
	f, err := os.Open(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("open existing log file: %w", err)
	}
	defer func() { _ = f.Close() }()

	if info, statErr := f.Stat(); statErr == nil {
		s.fileSize = info.Size()
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLoadScanLineBytes)
	var maxID int64
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry Entry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		entry.Level = NormalizeLevel(entry.Level)
		entry.Source = NormalizeSource(entry.Source)
		if entry.ID > maxID {
			maxID = entry.ID
		}
		if entry.ID == 0 {
			maxID++
			entry.ID = maxID
		}
		s.appendRingLocked(entry)
	}
	if maxID >= s.nextID {
		s.nextID = maxID + 1
	}
	return nil
}

func (s *Store) openAppendFile() error {
	f, err := os.OpenFile(s.filePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open log file for append: %w", err)
	}
	if info, err := f.Stat(); err == nil {
		s.fileSize = info.Size()
	}
	s.file = f
	return nil
}

func (s *Store) appendRingLocked(entry Entry) {
	if len(s.ring) < s.ringCap {
		s.ring = append(s.ring, entry)
		return
	}
	copy(s.ring, s.ring[1:])
	s.ring[len(s.ring)-1] = entry
}

func (s *Store) rotateLocked() error {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	backupPath := s.filePath + ".1"
	_ = os.Remove(backupPath)
	if err := os.Rename(s.filePath, backupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Fall back to truncating in place if rename fails (e.g., Windows file lock).
		f, openErr := os.OpenFile(s.filePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if openErr != nil {
			return fmt.Errorf("rotate log fallback open: %w", openErr)
		}
		s.file = f
		s.fileSize = 0
		return nil
	}
	s.fileSize = 0
	return s.openAppendFile()
}

// Record sanitizes, assigns ID/timestamp if needed, writes JSONL to disk, and stores entry in memory.
func (s *Store) Record(entry Entry) Entry {
	if s == nil {
		return entry
	}
	entry.Level = NormalizeLevel(entry.Level)
	entry.Source = NormalizeSource(entry.Source)
	entry.Category = truncateRunes(strings.TrimSpace(entry.Category), 80)
	entry.Message = truncateRunes(strings.TrimSpace(entry.Message), 1000)
	if isSensitiveStringValue(entry.Message) {
		entry.Message = redactedMask
	}
	entry.Attrs = SanitizeAttrs(entry.Attrs)
	if strings.TrimSpace(entry.Timestamp) == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if entry.ID <= 0 {
		entry.ID = s.nextID
		s.nextID++
	} else if entry.ID >= s.nextID {
		s.nextID = entry.ID + 1
	}

	s.appendRingLocked(entry)

	if s.closed || s.file == nil {
		return entry
	}

	encoded, err := json.Marshal(entry)
	if err != nil {
		return entry
	}
	line := append(encoded, '\n')

	if s.fileSize+int64(len(line)) > s.maxFileBytes && s.fileSize > 0 {
		_ = s.rotateLocked()
	}
	if s.file != nil {
		if n, writeErr := s.file.Write(line); writeErr == nil {
			s.fileSize += int64(n)
		}
	}
	return entry
}

// Query filters buffered entries newest-first and reports overall counts and file metadata.
func (s *Store) Query(params QueryParams) QueryResult {
	if s == nil {
		return QueryResult{Entries: []Entry{}}
	}

	levelFilter := ""
	if trimmed := strings.ToUpper(strings.TrimSpace(params.Level)); trimmed != "" && trimmed != "ALL" {
		levelFilter = NormalizeLevel(trimmed)
	}
	sourceFilter := ""
	if trimmed := strings.ToLower(strings.TrimSpace(params.Source)); trimmed != "" && trimmed != "all" {
		sourceFilter = NormalizeSource(trimmed)
	}
	searchFilter := strings.ToLower(strings.TrimSpace(params.Query))

	limit := params.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}

	s.mu.Lock()
	snapshot := make([]Entry, len(s.ring))
	copy(snapshot, s.ring)
	filePath := s.filePath
	logsDir := s.logsDir
	fileSize := s.fileSize
	if info, err := os.Stat(filePath); err == nil {
		fileSize = info.Size()
	}
	s.mu.Unlock()

	var counts Counts
	entries := make([]Entry, 0, min(len(snapshot), limit))
	matchedTotal := 0

	for i := len(snapshot) - 1; i >= 0; i-- {
		entry := snapshot[i]
		if entry.Level == "ERROR" {
			counts.Error++
		} else {
			counts.Info++
		}

		if params.SinceID > 0 && entry.ID <= params.SinceID {
			continue
		}
		if levelFilter != "" && entry.Level != levelFilter {
			continue
		}
		if sourceFilter != "" && entry.Source != sourceFilter {
			continue
		}
		if searchFilter != "" && !entryMatchesQuery(entry, searchFilter) {
			continue
		}
		matchedTotal++
		if len(entries) < limit {
			entries = append(entries, entry)
		}
	}

	return QueryResult{
		Entries:       entries,
		Total:         matchedTotal,
		Counts:        counts,
		LogFile:       filePath,
		LogsDir:       logsDir,
		FileSizeBytes: fileSize,
	}
}

func entryMatchesQuery(entry Entry, lowerQuery string) bool {
	if strings.Contains(strings.ToLower(entry.Message), lowerQuery) ||
		strings.Contains(strings.ToLower(entry.Category), lowerQuery) ||
		strings.Contains(strings.ToLower(entry.Source), lowerQuery) ||
		strings.Contains(strings.ToLower(entry.Level), lowerQuery) {
		return true
	}
	if len(entry.Attrs) > 0 {
		if encoded, err := json.Marshal(entry.Attrs); err == nil {
			if strings.Contains(strings.ToLower(string(encoded)), lowerQuery) {
				return true
			}
		}
	}
	return false
}

// Clear truncates the active log file, deletes any rotated backup, resets memory,
// and writes a fresh INFO marker indicating the log was cleared.
func (s *Store) Clear() error {
	if s == nil {
		return nil
	}

	s.mu.Lock()
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	_ = os.Remove(s.filePath + ".1")
	s.ring = s.ring[:0]
	s.fileSize = 0

	if !s.closed {
		f, err := os.OpenFile(s.filePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			s.mu.Unlock()
			return fmt.Errorf("truncate log file: %w", err)
		}
		s.file = f
	}
	s.mu.Unlock()

	s.Record(Entry{
		Level:    "INFO",
		Source:   "api",
		Category: "logs",
		Message:  "Log history cleared",
	})
	return nil
}

// FilePath returns the absolute path to the active .log file.
func (s *Store) FilePath() string {
	if s == nil {
		return ""
	}
	return s.filePath
}

// LogsDir returns the directory containing the .log file.
func (s *Store) LogsDir() string {
	if s == nil {
		return ""
	}
	return s.logsDir
}

// Close flushes and closes the underlying file descriptor.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}
