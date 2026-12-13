package antivirus

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// QuarantineRecord persists origin and threat metadata alongside a quarantined payload.
type QuarantineRecord struct {
	ID              string `json:"id"`
	ROMCode         string `json:"rom_code,omitempty"`
	OriginalPath    string `json:"original_path"`
	QuarantinedPath string `json:"quarantined_path"`
	ThreatName      string `json:"threat_name"`
	SHA256          string `json:"sha256"`
	QuarantinedAt   string `json:"quarantined_at"`
}

// QuarantineVault isolates flagged files into a non-executable vault directory.
type QuarantineVault struct {
	dir string
}

// NewQuarantineVault returns a QuarantineVault storing files under dir.
func NewQuarantineVault(dir string) *QuarantineVault {
	cleaned := strings.TrimSpace(dir)
	if cleaned != "" {
		if abs, err := filepath.Abs(cleaned); err == nil {
			cleaned = abs
		}
	}
	return &QuarantineVault{dir: cleaned}
}

func (q *QuarantineVault) Dir() string { return q.dir }

// Isolate moves filePath into QuarantineDir with 0600 permissions and records metadata.
func (q *QuarantineVault) Isolate(filePath, threatName, sha256Hex, romCode string) (QuarantineRecord, error) {
	if q.dir == "" {
		return QuarantineRecord{}, errors.New("quarantine directory not configured")
	}
	if err := os.MkdirAll(q.dir, 0o700); err != nil {
		return QuarantineRecord{}, fmt.Errorf("create quarantine dir: %w", err)
	}

	id := newQuarantineID()
	vaultFile := filepath.Join(q.dir, id+".quarantine")
	metaFile := filepath.Join(q.dir, id+".meta.json")

	if err := moveFileSafe(filePath, vaultFile, 0o600); err != nil {
		return QuarantineRecord{}, fmt.Errorf("isolate file: %w", err)
	}

	rec := QuarantineRecord{
		ID:              id,
		ROMCode:         romCode,
		OriginalPath:    filePath,
		QuarantinedPath: vaultFile,
		ThreatName:      threatName,
		SHA256:          sha256Hex,
		QuarantinedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return QuarantineRecord{}, err
	}
	if err := os.WriteFile(metaFile, append(encoded, '\n'), 0o600); err != nil {
		return QuarantineRecord{}, err
	}
	return rec, nil
}

// Restore returns a quarantined file to destPath after verifying destPath remains inside allowedRoot.
func (q *QuarantineVault) Restore(quarantineID, destPath, allowedRoot string) error {
	cleanID, ok := sanitizeID(quarantineID)
	if !ok {
		return errors.New("invalid quarantine ID")
	}
	absRoot, err := filepath.Abs(allowedRoot)
	if err != nil {
		return err
	}
	absDest, err := filepath.Abs(destPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(absRoot, absDest)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("restore destination escapes ROMS root")
	}

	vaultFile := filepath.Join(q.dir, cleanID+".quarantine")
	metaFile := filepath.Join(q.dir, cleanID+".meta.json")
	if err := os.MkdirAll(filepath.Dir(absDest), 0o755); err != nil {
		return err
	}
	if err := moveFileSafe(vaultFile, absDest, 0o644); err != nil {
		return fmt.Errorf("restore quarantined file: %w", err)
	}
	_ = os.Remove(metaFile)
	return nil
}

// Delete permanently removes a quarantined payload and its metadata record.
func (q *QuarantineVault) Delete(quarantineID string) error {
	cleanID, ok := sanitizeID(quarantineID)
	if !ok {
		return nil
	}
	_ = os.Remove(filepath.Join(q.dir, cleanID+".quarantine"))
	_ = os.Remove(filepath.Join(q.dir, cleanID+".meta.json"))
	return nil
}

func moveFileSafe(src, dst string, mode os.FileMode) error {
	if err := os.Rename(src, dst); err == nil {
		_ = os.Chmod(dst, mode)
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		_ = in.Close()
		return err
	}
	buf := make([]byte, 64*1024)
	_, copyErr := io.CopyBuffer(out, in, buf)
	closeInErr := in.Close()
	closeOutErr := out.Close()
	if copyErr != nil || closeInErr != nil || closeOutErr != nil {
		_ = os.Remove(dst)
		if copyErr != nil {
			return copyErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		return closeInErr
	}
	return os.Remove(src)
}

func newQuarantineID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("q-%d", time.Now().UnixNano())
	}
	return "q-" + hex.EncodeToString(b[:])
}

func sanitizeID(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 64 {
		return "", false
	}
	for _, r := range trimmed {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return "", false
		}
	}
	return trimmed, true
}
