package antivirus

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

const (
	builtinEngineVersion   = "retrorb-av-1.0"
	maxZipEntriesAllowed   = 10_000
	maxZipUncompressedSize = 512 << 20 // 512 MiB
	maxZipScanEntryBytes   = 64 << 20  // Cap per-entry stream EICAR inspection to keep latency fast
)

var dangerousExtensions = map[string]string{
	".exe": "Suspicious.Executable.PE",
	".dll": "Suspicious.Library.DLL",
	".scr": "Suspicious.Screensaver.Executable",
	".bat": "Suspicious.Script.Batch",
	".cmd": "Suspicious.Script.Batch",
	".ps1": "Suspicious.Script.PowerShell",
	".vbs": "Suspicious.Script.VBScript",
	".vbe": "Suspicious.Script.VBScript",
	".jse": "Suspicious.Script.JScript",
	".msi": "Suspicious.Installer.MSI",
	".hta": "Suspicious.Script.HTA",
	".com": "Suspicious.Executable.DOS",
	".pif": "Suspicious.Shortcut.PIF",
	".lnk": "Suspicious.Shortcut.LNK",
	".sh":  "Suspicious.Script.Shell",
	".elf": "Suspicious.Executable.ELF",
}

// BuiltinEngine provides zero-dependency streaming antivirus & archive inspection
// (EICAR detection, local SHA-256 hash blocklist, ZipSlip/ZipBomb checks, and disguised executables).
type BuiltinEngine struct {
	dbDir     string
	mu        sync.RWMutex
	badHashes map[string]string
	dbVersion string
}

// NewBuiltinEngine builds a pure-Go streaming antivirus engine loading optional local signature lists from dbDir.
func NewBuiltinEngine(dbDir string) ports.AntivirusEngine {
	return &BuiltinEngine{
		dbDir:     dbDir,
		badHashes: make(map[string]string),
		dbVersion: "builtin-1.0",
	}
}

func (e *BuiltinEngine) Name() string    { return "retrorb-av" }
func (e *BuiltinEngine) Version() string { return builtinEngineVersion }
func (e *BuiltinEngine) Available() bool { return true }

func (e *BuiltinEngine) DatabaseVersion() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.dbVersion
}

func (e *BuiltinEngine) Initialize(ctx context.Context) error {
	return e.ReloadDatabase(ctx)
}

func (e *BuiltinEngine) ReloadDatabase(_ context.Context) error {
	loaded := make(map[string]string)
	count := 0

	if strings.TrimSpace(e.dbDir) != "" {
		entries, err := os.ReadDir(e.dbDir)
		if err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					continue
				}
				lower := strings.ToLower(ent.Name())
				if !strings.HasSuffix(lower, ".sha256") && !strings.HasSuffix(lower, ".hdb") {
					continue
				}
				f, openErr := os.Open(filepath.Join(e.dbDir, ent.Name()))
				if openErr != nil {
					continue
				}
				sc := bufio.NewScanner(f)
				for sc.Scan() {
					line := strings.TrimSpace(sc.Text())
					if line == "" || strings.HasPrefix(line, "#") {
						continue
					}
					parts := strings.SplitN(line, ":", 3)
					hashHex := strings.ToLower(strings.TrimSpace(parts[0]))
					if len(hashHex) != 64 {
						continue
					}
					name := "Local.Signature.Match"
					if len(parts) >= 2 && strings.TrimSpace(parts[len(parts)-1]) != "" {
						name = strings.TrimSpace(parts[len(parts)-1])
					}
					loaded[hashHex] = name
					count++
				}
				_ = f.Close()
			}
		}
	}

	e.mu.Lock()
	e.badHashes = loaded
	e.dbVersion = fmt.Sprintf("builtin-1.0+sigs:%d", count)
	e.mu.Unlock()
	return nil
}

func (e *BuiltinEngine) ScanFile(ctx context.Context, path string) (domain.AntivirusReport, error) {
	start := time.Now()
	sha, head, containsEICAR, err := streamInspectFile(ctx, path)
	durMs := time.Since(start).Milliseconds()
	now := time.Now().UTC().Format(time.RFC3339)

	e.mu.RLock()
	dbVer := e.dbVersion
	matchedHashThreat := e.badHashes[sha]
	e.mu.RUnlock()

	if err != nil {
		errMsg := err.Error()
		status := domain.AVStatusError
		if ctx.Err() != nil {
			status = domain.AVStatusInconclusive
		}
		return domain.AntivirusReport{
			Status:          status,
			Engine:          e.Name(),
			EngineVersion:   e.Version(),
			DatabaseVersion: dbVer,
			SHA256:          sha,
			ScanDurationMs:  durMs,
			ScanComplete:    false,
			ScannedAt:       &now,
			Error:           &errMsg,
		}, err
	}

	threat := ""
	switch {
	case matchedHashThreat != "":
		threat = matchedHashThreat
	case containsEICAR:
		threat = "Eicar-Test-Signature"
	default:
		ext := strings.ToLower(filepath.Ext(path))
		if extThreat, badExt := dangerousExtensions[ext]; badExt {
			threat = extThreat
		} else if headerThreat := detectBinaryHeaderThreat(head); headerThreat != "" {
			threat = headerThreat
		} else if ext == ".zip" || bytes.HasPrefix(head, []byte("PK\x03\x04")) {
			zipThreat, zipErr := inspectZipArchive(ctx, path)
			if zipErr != nil {
				errMsg := zipErr.Error()
				return domain.AntivirusReport{
					Status:          domain.AVStatusInconclusive,
					Engine:          e.Name(),
					EngineVersion:   e.Version(),
					DatabaseVersion: dbVer,
					SHA256:          sha,
					ScanDurationMs:  time.Since(start).Milliseconds(),
					ScanComplete:    false,
					ScannedAt:       &now,
					Error:           &errMsg,
				}, zipErr
			}
			threat = zipThreat
		}
	}

	durMs = time.Since(start).Milliseconds()
	if threat != "" {
		return domain.AntivirusReport{
			Status:          domain.AVStatusInfected,
			ThreatName:      &threat,
			Engine:          e.Name(),
			EngineVersion:   e.Version(),
			DatabaseVersion: dbVer,
			SHA256:          sha,
			ScanDurationMs:  durMs,
			ScanComplete:    true,
			ScannedAt:       &now,
		}, nil
	}

	return domain.AntivirusReport{
		Status:          domain.AVStatusClean,
		Engine:          e.Name(),
		EngineVersion:   e.Version(),
		DatabaseVersion: dbVer,
		SHA256:          sha,
		ScanDurationMs:  durMs,
		ScanComplete:    true,
		ScannedAt:       &now,
	}, nil
}

func (e *BuiltinEngine) Close() error { return nil }

func streamInspectFile(ctx context.Context, path string) (sha string, head []byte, hasEicar bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil, false, err
	}
	defer f.Close()

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	eicarBytes := []byte(eicarSignature)
	overlapLen := len(eicarBytes) - 1
	var tail []byte
	headBuf := make([]byte, 0, 512)

	for {
		if ctx.Err() != nil {
			return "", headBuf, hasEicar, ctx.Err()
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, _ = hasher.Write(chunk)
			if len(headBuf) < 512 {
				take := min(512-len(headBuf), len(chunk))
				headBuf = append(headBuf, chunk[:take]...)
			}
			if !hasEicar {
				combined := make([]byte, 0, len(tail)+len(chunk))
				combined = append(combined, tail...)
				combined = append(combined, chunk...)
				if bytes.Contains(combined, eicarBytes) {
					hasEicar = true
				}
				if len(combined) > overlapLen {
					tail = append(tail[:0], combined[len(combined)-overlapLen:]...)
				} else {
					tail = append(tail[:0], combined...)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", headBuf, hasEicar, readErr
		}
	}

	return strings.ToLower(hex.EncodeToString(hasher.Sum(nil))), headBuf, hasEicar, nil
}

func inspectZipArchive(ctx context.Context, path string) (string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("não foi possível inspecionar arquivo zip: %w", err)
	}
	defer zr.Close()

	if len(zr.File) > maxZipEntriesAllowed {
		return "Suspicious.ZipBomb.TooManyEntries", nil
	}

	eicarBytes := []byte(eicarSignature)
	for _, f := range zr.File {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		normName := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(normName, "/") || strings.Contains(normName, "../") || normName == ".." {
			return "Suspicious.ZipSlip.PathTraversal", nil
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.CompressedSize64 > 0 && f.UncompressedSize64 > maxZipUncompressedSize && f.UncompressedSize64/f.CompressedSize64 > 100 {
			return "Suspicious.ZipBomb.HighRatio", nil
		}
		ext := strings.ToLower(filepath.Ext(normName))
		if threat, badExt := dangerousExtensions[ext]; badExt {
			return "Archive." + threat, nil
		}

		rc, openErr := f.Open()
		if openErr != nil {
			return "", fmt.Errorf("entrada zip ilegível (%s): %w", f.Name, openErr)
		}
		head, eicarFound, scanErr := scanReaderForEICARAndHeaders(ctx, io.LimitReader(rc, maxZipScanEntryBytes), eicarBytes)
		_ = rc.Close()
		if scanErr != nil {
			return "", scanErr
		}
		if eicarFound {
			return "Archive.Eicar-Test-Signature", nil
		}
		if headerThreat := detectBinaryHeaderThreat(head); headerThreat != "" {
			return "Archive." + headerThreat, nil
		}
	}
	return "", nil
}

func scanReaderForEICARAndHeaders(ctx context.Context, r io.Reader, needle []byte) (head []byte, found bool, err error) {
	buf := make([]byte, 32*1024)
	overlapLen := len(needle) - 1
	var tail []byte
	head = make([]byte, 0, 512)

	for {
		if ctx.Err() != nil {
			return head, false, ctx.Err()
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if len(head) < 512 {
				take := min(512-len(head), len(chunk))
				head = append(head, chunk[:take]...)
			}
			combined := make([]byte, 0, len(tail)+len(chunk))
			combined = append(combined, tail...)
			combined = append(combined, chunk...)
			if bytes.Contains(combined, needle) {
				return head, true, nil
			}
			if len(combined) > overlapLen {
				tail = append(tail[:0], combined[len(combined)-overlapLen:]...)
			} else {
				tail = append(tail[:0], combined...)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return head, false, readErr
		}
	}
	return head, false, nil
}

// detectBinaryHeaderThreat checks for genuine Windows PE or Linux ELF executables
// without triggering false positives on raw cartridge/disc ROM dumps starting with "MZ".
func detectBinaryHeaderThreat(head []byte) string {
	if len(head) >= 4 && head[0] == 0x7f && head[1] == 'E' && head[2] == 'L' && head[3] == 'F' {
		return "Suspicious.Executable.ELF"
	}
	if len(head) >= 64 && head[0] == 'M' && head[1] == 'Z' {
		peOff := int(binary.LittleEndian.Uint32(head[60:64]))
		if peOff > 0 && peOff+4 <= len(head) &&
			head[peOff] == 'P' && head[peOff+1] == 'E' && head[peOff+2] == 0 && head[peOff+3] == 0 {
			return "Suspicious.Executable.PE"
		}
	}
	return ""
}
