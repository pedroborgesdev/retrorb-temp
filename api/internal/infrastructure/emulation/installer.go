package emulation

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

const (
	maxArchiveExtractBytes int64 = 1024 * 1024 * 1024 // 1 GiB safety cap per extracted archive
)

// ArtifactInstaller downloads, verifies, virus-scans, and extracts RetroArch runtimes, cores, and assets.
type ArtifactInstaller struct {
	registry   *RegistryStore
	engine     ports.DownloadEngine
	httpClient ports.HTTPDoer
	antivirus  ports.AntivirusService
	broker     *EventBroker

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

// NewArtifactInstaller constructs an installer backed by the centralized registry and download/antivirus adapters.
func NewArtifactInstaller(
	registry *RegistryStore,
	engine ports.DownloadEngine,
	httpClient ports.HTTPDoer,
	antivirus ports.AntivirusService,
	broker *EventBroker,
) *ArtifactInstaller {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &ArtifactInstaller{
		registry:   registry,
		engine:     engine,
		httpClient: httpClient,
		antivirus:  antivirus,
		broker:     broker,
		locks:      make(map[string]*sync.Mutex),
	}
}

func (a *ArtifactInstaller) lockFor(key string) *sync.Mutex {
	a.locksMu.Lock()
	defer a.locksMu.Unlock()
	m, ok := a.locks[key]
	if !ok {
		m = &sync.Mutex{}
		a.locks[key] = m
	}
	return m
}

// DownloadAndInstallArtifact downloads rawURL to a temporary workspace, verifies integrity & antivirus,
// extracts it safely (preventing Zip Slip), validates binary magic bytes for runtimes/cores,
// and atomically installs into destDir. Incomplete downloads or errors clean up temp files and leave destDir untouched.
func (a *ArtifactInstaller) DownloadAndInstallArtifact(
	ctx context.Context,
	lockKey string,
	kind string, // "runtime" | "core" | "assets"
	componentID string,
	installKey string,
	rawURL string,
	expectedSHA256 string,
	expectedCRC32 string,
	destDir string,
	env domain.EmulationEnvironment,
	binaryFinder func(dir string) (string, error),
	onProgress func(percent int, received, total int64),
) (artifactSHA256 string, binaryPath string, binarySHA256 string, totalSize int64, err error) {
	mu := a.lockFor(lockKey)
	mu.Lock()
	defer mu.Unlock()

	if strings.TrimSpace(rawURL) == "" {
		return "", "", "", 0, domain.BadRequest("URL de download do componente não informada.")
	}
	parsedURL, parseErr := url.Parse(rawURL)
	if parseErr != nil || parsedURL.Hostname() == "" || (parsedURL.Scheme != "https" && parsedURL.Scheme != "http") {
		return "", "", "", 0, domain.BadRequest("URL de download inválida para componente de emulação.")
	}

	tmpStage, err := os.MkdirTemp(a.registry.TempDir(), "stage-*")
	if err != nil {
		return "", "", "", 0, fmt.Errorf("create temp staging dir: %w", err)
	}
	// Clean temporary staging on any failure; keep partial file in shared cache only on DownloadEngine resume state if paused/retrying.
	defer func() {
		if err != nil {
			_ = os.RemoveAll(tmpStage)
		}
	}()

	filename := filepath.Base(parsedURL.Path)
	if filename == "." || filename == "/" || filename == "" {
		filename = sanitizeToken(componentID) + ".bin"
	}
	archivePath := filepath.Join(tmpStage, filename)
	partialDir := filepath.Join(a.registry.TempDir(), "partials")
	_ = os.MkdirAll(partialDir, 0o755)
	partialKey := sanitizeToken(lockKey + "_" + installKey)
	partialPath := filepath.Join(partialDir, partialKey+".part")
	statePath := filepath.Join(partialDir, partialKey+".state.json")

	emitProgress := func(pct int, received, total int64, state, msg string) {
		if onProgress != nil {
			onProgress(pct, received, total)
		}
		if a.broker != nil {
			a.broker.Publish(domain.EmulationEvent{
				Type:            "install_progress",
				ComponentKind:   kind,
				ComponentID:     componentID,
				InstallKey:      installKey,
				State:           state,
				Message:         msg,
				ProgressPercent: pct,
				ReceivedBytes:   received,
				TotalBytes:      total,
			})
		}
	}

	emitProgress(5, 0, 0, "downloading", "Baixando pacote...")

	if a.engine != nil {
		allowedHosts := []string{
			parsedURL.Hostname(),
			"buildbot.libretro.com",
			"github.com",
			"objects.githubusercontent.com",
			"release-assets.githubusercontent.com",
		}
		dlReq := ports.DownloadEngineRequest{
			Target: domain.ResolvedDownloadTarget{
				URL:          rawURL,
				Filename:     filename,
				Method:       http.MethodGet,
				AllowedHosts: allowedHosts,
			},
			DestinationPath: archivePath,
			PartialPath:     partialPath,
			StatePath:       statePath,
			ExpectedSHA256:  expectedSHA256,
			OnProgress: func(p ports.DownloadProgress) {
				pct := 10
				total := int64(0)
				if p.TotalBytes != nil && *p.TotalBytes > 0 {
					total = *p.TotalBytes
					pct = int((p.ReceivedBytes * 70) / total)
					if pct > 75 {
						pct = 75
					}
					if pct < 5 {
						pct = 5
					}
				}
				emitProgress(pct, p.ReceivedBytes, total, "downloading", "Baixando pacote...")
			},
		}
		res, dlErr := a.engine.Download(ctx, dlReq)
		if dlErr != nil {
			return "", "", "", 0, fmt.Errorf("download componente: %w", dlErr)
		}
		archivePath = res.FinalPath
		artifactSHA256 = res.SHA256
	} else {
		var dlErr error
		artifactSHA256, dlErr = a.downloadSimpleWithResume(ctx, rawURL, partialPath, archivePath, func(rec, tot int64) {
			pct := 15
			if tot > 0 {
				pct = int((rec * 70) / tot)
				if pct < 5 {
					pct = 5
				}
				if pct > 75 {
					pct = 75
				}
			}
			emitProgress(pct, rec, tot, "downloading", "Baixando pacote...")
		})
		if dlErr != nil {
			return "", "", "", 0, dlErr
		}
	}

	// Verify archive hashes before extraction.
	computedSHA, computedCRC, err := hashFileSHA256AndCRC32(archivePath)
	if err != nil {
		return "", "", "", 0, err
	}
	artifactSHA256 = computedSHA
	if expectedSHA256 != "" && !strings.EqualFold(computedSHA, strings.TrimSpace(expectedSHA256)) {
		return "", "", "", 0, domain.BadGateway("Falha na validação SHA-256 do componente baixado.", nil)
	}
	if expectedCRC32 != "" && !strings.EqualFold(computedCRC, strings.TrimSpace(expectedCRC32)) {
		return "", "", "", 0, domain.BadGateway("Falha na validação CRC32 do componente baixado.", nil)
	}

	// Optional local antivirus scan (reusing Retrorb's antivirus integration).
	if a.antivirus != nil {
		emitProgress(78, 0, 0, "validating", "Verificando segurança do pacote...")
		rep, scanErr := a.antivirus.ScanNow(ctx, archivePath, componentID+"_"+installKey)
		if scanErr != nil {
			return "", "", "", 0, fmt.Errorf("scan componente: %w", scanErr)
		}
		if rep.Status == domain.AVStatusInfected || rep.Status == domain.AVStatusQuarantined {
			return "", "", "", 0, domain.BadRequest(fmt.Sprintf("Componente rejeitado pelo antivírus: %s", rep.Status))
		}
	}

	emitProgress(82, 0, 0, "extracting", "Extraindo arquivos...")
	extractDir := filepath.Join(tmpStage, "extracted")
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return "", "", "", 0, err
	}
	lowerName := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lowerName, ".zip"):
		if err := extractZipSafe(archivePath, extractDir); err != nil {
			return "", "", "", 0, err
		}
	case strings.HasSuffix(lowerName, ".7z"):
		if err := extract7zSafe(ctx, archivePath, extractDir); err != nil {
			return "", "", "", 0, err
		}
	default:
		targetRaw := filepath.Join(extractDir, filepath.Base(archivePath))
		if err := copyFileExact(archivePath, targetRaw, 0o755); err != nil {
			return "", "", "", 0, err
		}
	}

	// Find and validate primary executable/library when installing runtime or core.
	var relBin string
	if binaryFinder != nil {
		emitProgress(90, 0, 0, "validating", "Validando binário instalado...")
		foundBin, findErr := binaryFinder(extractDir)
		if findErr != nil {
			return "", "", "", 0, findErr
		}
		if env.Supported {
			if valErr := ValidateExecutableBinary(env, foundBin); valErr != nil {
				return "", "", "", 0, valErr
			}
		}
		if env.OS == "linux" {
			_ = os.Chmod(foundBin, 0o755)
		}
		binSHA, _, hashErr := hashFileSHA256AndCRC32(foundBin)
		if hashErr != nil {
			return "", "", "", 0, hashErr
		}
		binarySHA256 = binSHA
		rel, relErr := filepath.Rel(extractDir, foundBin)
		if relErr != nil {
			return "", "", "", 0, relErr
		}
		relBin = rel
	}

	// Atomically move extracted directory to final destination.
	if err := os.MkdirAll(filepath.Dir(destDir), 0o755); err != nil {
		return "", "", "", 0, err
	}
	backupExisting := ""
	if _, statErr := os.Stat(destDir); statErr == nil {
		backupExisting = destDir + ".old-tmp"
		_ = os.RemoveAll(backupExisting)
		if renErr := os.Rename(destDir, backupExisting); renErr != nil {
			return "", "", "", 0, fmt.Errorf("prepare destination dir: %w", renErr)
		}
	}
	if renErr := os.Rename(extractDir, destDir); renErr != nil {
		if copyErr := copyDirTree(extractDir, destDir); copyErr != nil {
			if backupExisting != "" {
				_ = os.Rename(backupExisting, destDir)
			}
			return "", "", "", 0, fmt.Errorf("install extracted files: %w", copyErr)
		}
	}
	if backupExisting != "" {
		_ = os.RemoveAll(backupExisting)
	}
	_ = os.RemoveAll(tmpStage)

	if relBin != "" {
		binaryPath = filepath.Join(destDir, relBin)
	}
	totalSize = dirDiskUsage(destDir)
	emitProgress(100, totalSize, totalSize, "done", "Instalação concluída.")
	return artifactSHA256, binaryPath, binarySHA256, totalSize, nil
}

func (a *ArtifactInstaller) downloadSimpleWithResume(
	ctx context.Context,
	rawURL, partialPath, finalPath string,
	onProgress func(received, total int64),
) (string, error) {
	var existingBytes int64
	if info, err := os.Stat(partialPath); err == nil && !info.IsDir() {
		existingBytes = info.Size()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	if existingBytes > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existingBytes))
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	appendMode := false
	if existingBytes > 0 && resp.StatusCode == http.StatusPartialContent {
		appendMode = true
	} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d ao baixar %s", resp.StatusCode, rawURL)
	} else {
		existingBytes = 0
	}

	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(partialPath, flags, 0o644)
	if err != nil {
		return "", err
	}

	totalBytes := resp.ContentLength
	if totalBytes > 0 && appendMode {
		totalBytes += existingBytes
	}
	received := existingBytes

	buf := make([]byte, 64*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				_ = f.Close()
				return "", wErr
			}
			received += int64(n)
			if onProgress != nil {
				onProgress(received, totalBytes)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = f.Close()
			return "", readErr
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(partialPath, finalPath); err != nil {
		if cErr := copyFileExact(partialPath, finalPath, 0o644); cErr != nil {
			return "", cErr
		}
		_ = os.Remove(partialPath)
	}
	shaHex, _, err := hashFileSHA256AndCRC32(finalPath)
	return shaHex, err
}

func extractZipSafe(archivePath, destDir string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("abrir zip %s: %w", filepath.Base(archivePath), err)
	}
	defer zr.Close()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	var totalWritten int64

	for _, f := range zr.File {
		// Reject Zip Slip paths, Windows-style traversal, absolute paths, and symlinks.
		if strings.Contains(f.Name, "..") || filepath.IsAbs(f.Name) {
			return fmt.Errorf("caminho inseguro detectado no zip (Zip Slip): %s", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("links simbólicos não são permitidos no arquivo: %s", f.Name)
		}
		cleaned := filepath.Clean(filepath.FromSlash(f.Name))
		if cleaned == "." || cleaned == "" {
			continue
		}
		targetPath := filepath.Join(absDest, cleaned)
		if !isWithinDir(absDest, targetPath) {
			return fmt.Errorf("caminho fora do diretório de destino (Zip Slip): %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			_ = rc.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, maxArchiveExtractBytes-totalWritten+1))
		_ = rc.Close()
		if closeErr := out.Close(); closeErr != nil && copyErr == nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			return copyErr
		}
		totalWritten += n
		if totalWritten > maxArchiveExtractBytes {
			return fmt.Errorf("arquivo compactado excede o limite seguro de extração")
		}
	}
	return nil
}

func extract7zSafe(ctx context.Context, archivePath, destDir string) error {
	for _, bin := range []string{"7z", "7za", "7zz"} {
		if p, err := exec.LookPath(bin); err == nil {
			cmd := exec.CommandContext(ctx, p, "x", "-y", "-snl", "-o"+destDir, "--", archivePath)
			out, runErr := cmd.CombinedOutput()
			if runErr != nil {
				return fmt.Errorf("extrair 7z com %s: %w (%s)", bin, runErr, strings.TrimSpace(string(out)))
			}
			return validateExtractedTree(destDir)
		}
	}
	for _, bin := range []string{"bsdtar", "tar"} {
		if p, err := exec.LookPath(bin); err == nil {
			cmd := exec.CommandContext(ctx, p, "-xf", archivePath, "-C", destDir)
			if _, runErr := cmd.CombinedOutput(); runErr != nil {
				continue
			}
			return validateExtractedTree(destDir)
		}
	}
	return domain.ServiceUnavailable("Nenhum extrator 7z (7z/7za/7zz/bsdtar) disponível no sistema para extrair o RetroArch.", nil)
}

func validateExtractedTree(destDir string) error {
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	return filepath.WalkDir(absDest, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("arquivo extraído contém link simbólico proibido: %s", filepath.Base(path))
		}
		if !isWithinDir(absDest, path) {
			return fmt.Errorf("arquivo extraído fora do destino seguro: %s", path)
		}
		return nil
	})
}

func hashFileSHA256AndCRC32(path string) (shaHex string, crcHex string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()

	hSHA := sha256.New()
	hCRC := crc32.NewIEEE()
	if _, err := io.Copy(io.MultiWriter(hSHA, hCRC), f); err != nil {
		return "", "", err
	}
	crcStr := strconv.FormatUint(uint64(hCRC.Sum32()), 16)
	for len(crcStr) < 8 {
		crcStr = "0" + crcStr
	}
	return hex.EncodeToString(hSHA.Sum(nil)), crcStr, nil
}

func copyFileExact(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyDirTree(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic link proibido: %s", path)
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFileExact(path, target, 0o755)
	})
}
