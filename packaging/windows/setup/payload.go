package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type EmbeddedPayloadInfo struct {
	Version     string
	StubSize    int64
	PayloadSize int64
	FileCount   int
	HasPayload  bool
}

func ResolveSetupMode(flagUninstall, flagUpdate bool, exePath string) string {
	if flagUninstall {
		return "uninstall"
	}
	if flagUpdate {
		return "update"
	}
	if strings.Contains(strings.ToLower(filepath.Base(exePath)), "uninstall") {
		return "uninstall"
	}
	return "install"
}

func ParsePayloadComment(comment string) (int64, string) {
	var stubSize int64
	var version string
	for _, part := range strings.Split(comment, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.TrimSpace(kv[0])
		val := strings.TrimSpace(kv[1])
		switch key {
		case "retrorb-stub-size":
			if parsed, err := strconv.ParseInt(val, 10, 64); err == nil && parsed > 0 {
				stubSize = parsed
			}
		case "version":
			version = val
		}
	}
	return stubSize, version
}

func InspectEmbeddedPayload(exePath string) (EmbeddedPayloadInfo, error) {
	info, err := os.Stat(exePath)
	if err != nil {
		return EmbeddedPayloadInfo{}, err
	}
	totalSize := info.Size()

	reader, err := zip.OpenReader(exePath)
	if err != nil {
		return EmbeddedPayloadInfo{HasPayload: false}, nil
	}
	defer reader.Close()

	fileCount := 0
	for _, entry := range reader.File {
		if !entry.FileInfo().IsDir() && !strings.HasSuffix(entry.Name, "/") {
			fileCount++
		}
	}
	if fileCount == 0 {
		return EmbeddedPayloadInfo{HasPayload: false}, nil
	}

	stubSize, version := ParsePayloadComment(reader.Comment)
	var payloadSize int64
	if stubSize > 0 && totalSize > stubSize {
		payloadSize = totalSize - stubSize
	} else {
		for _, entry := range reader.File {
			payloadSize += int64(entry.CompressedSize64)
		}
	}

	return EmbeddedPayloadInfo{
		Version:     version,
		StubSize:    stubSize,
		PayloadSize: payloadSize,
		FileCount:   fileCount,
		HasPayload:  true,
	}, nil
}

func CopyStubAsUninstaller(selfExe, targetDir string, stubSize int64) (string, error) {
	if strings.TrimSpace(selfExe) == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		selfExe = exe
	}
	absSelf, err := filepath.Abs(selfExe)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(targetDir, uninstallerBinaryName)
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(absSelf, absDest) {
		return absDest, nil
	}

	in, err := os.Open(absSelf)
	if err != nil {
		return "", err
	}
	defer in.Close()

	var reader io.Reader = in
	if stubSize > 0 {
		reader = io.LimitReader(in, stubSize)
	}

	if err := os.MkdirAll(filepath.Dir(absDest), 0o755); err != nil {
		return "", err
	}

	tmp := absDest + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, reader); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	_ = os.Remove(absDest)
	if err := os.Rename(tmp, absDest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return absDest, nil
}
