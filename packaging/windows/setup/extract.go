package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	uninstallerBinaryName = "Uninstall Retrorb.exe"
	installRecordFilename = ".retrorb-install.json"
)

type InstallRecord struct {
	Version           string   `json:"version"`
	InstallDir        string   `json:"installDir"`
	DesktopShortcut   bool     `json:"desktopShortcut"`
	StartMenuShortcut bool     `json:"startMenuShortcut"`
	Files             []string `json:"files"`
}

func LoadInstallRecord(installDir string) (InstallRecord, error) {
	raw, err := os.ReadFile(filepath.Join(installDir, installRecordFilename))
	if err != nil {
		return InstallRecord{}, err
	}
	var rec InstallRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return InstallRecord{}, err
	}
	return rec, nil
}

func SaveInstallRecord(installDir string, rec InstallRecord) error {
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(installDir, installRecordFilename+".tmp")
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return err
	}
	dest := filepath.Join(installDir, installRecordFilename)
	_ = os.Remove(dest)
	return os.Rename(tmpPath, dest)
}

func safeArchiveJoin(rootAbs, member string) (string, string, error) {
	cleaned := filepath.FromSlash(member)
	cleaned = strings.TrimLeft(cleaned, `/\`)
	if cleaned == "" || cleaned == "." {
		return "", "", fmt.Errorf("caminho de arquivo inválido no zip: %q", member)
	}
	joined := filepath.Join(rootAbs, cleaned)
	absDest, err := filepath.Abs(joined)
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(rootAbs, absDest)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("caminho fora do diretório alvo (zip slip): %q", member)
	}
	return absDest, filepath.ToSlash(rel), nil
}

func ExtractZip(
	ctx context.Context,
	zipPath string,
	targetDir string,
	previousFiles []string,
	onProgress func(done, total int, current string),
) ([]string, error) {
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absTarget, 0o755); err != nil {
		return nil, err
	}

	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("abrir pacote zip: %w", err)
	}
	defer reader.Close()

	var filesToExtract []*zip.File
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() || strings.HasSuffix(entry.Name, "/") {
			destDir, _, err := safeArchiveJoin(absTarget, entry.Name)
			if err != nil {
				return nil, err
			}
			if err := os.MkdirAll(destDir, 0o755); err != nil {
				return nil, err
			}
			continue
		}
		filesToExtract = append(filesToExtract, entry)
	}

	total := len(filesToExtract)
	extractedRel := make([]string, 0, total)
	extractedSet := make(map[string]struct{}, total)
	lastEmit := time.Time{}

	for idx, entry := range filesToExtract {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		destPath, relSlash, err := safeArchiveJoin(absTarget, entry.Name)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return nil, err
		}

		src, err := entry.Open()
		if err != nil {
			return nil, err
		}
		tmpDest := destPath + ".tmp"
		dst, err := os.OpenFile(tmpDest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, entry.Mode()|0o644)
		if err != nil {
			_ = src.Close()
			return nil, err
		}
		_, copyErr := io.Copy(dst, src)
		closeDstErr := dst.Close()
		_ = src.Close()
		if copyErr != nil {
			_ = os.Remove(tmpDest)
			return nil, copyErr
		}
		if closeDstErr != nil {
			_ = os.Remove(tmpDest)
			return nil, closeDstErr
		}

		_ = os.Remove(destPath)
		if err := os.Rename(tmpDest, destPath); err != nil {
			_ = os.Remove(tmpDest)
			return nil, err
		}

		extractedRel = append(extractedRel, relSlash)
		extractedSet[strings.ToLower(relSlash)] = struct{}{}

		if onProgress != nil && (lastEmit.IsZero() || idx == total-1 || time.Since(lastEmit) >= 40*time.Millisecond) {
			onProgress(idx+1, total, relSlash)
			lastEmit = time.Now()
		}
	}

	for _, prev := range previousFiles {
		norm := strings.ToLower(filepath.ToSlash(strings.TrimSpace(prev)))
		if norm == "" || norm == strings.ToLower(uninstallerBinaryName) || norm == strings.ToLower(installRecordFilename) {
			continue
		}
		if _, kept := extractedSet[norm]; kept {
			continue
		}
		stalePath, _, err := safeArchiveJoin(absTarget, prev)
		if err == nil {
			_ = os.Remove(stalePath)
		}
	}

	return extractedRel, nil
}

func computeDirectorySizeKB(root string) uint32 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, iErr := d.Info()
		if iErr == nil {
			total += info.Size()
		}
		return nil
	})
	kb := total / 1024
	if kb <= 0 {
		return 1
	}
	return uint32(kb)
}
