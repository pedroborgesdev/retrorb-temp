package handler

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"archive/tar"

	"retrorb/api/internal/infrastructure/antivirus"

	"github.com/gin-gonic/gin"
)

const (
	flareReleaseAPI = "https://api.github.com/repos/FlareSolverr/FlareSolverr/releases/latest"
	maxFlareArchive = 400 << 20
	maxFlareBinary  = 600 << 20
)

type ResourceHandler struct {
	dataDir   string
	logger    *slog.Logger
	client    *http.Client
	stopFlare func(context.Context) error
	dataDBDir string
	avManager *antivirus.Manager
}

type flareManifest struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

func NewResourceHandler(dataDir string, logger *slog.Logger, stopFlare func(context.Context) error, dataDBDir string, avManager *antivirus.Manager) *ResourceHandler {
	return &ResourceHandler{dataDir: dataDir, logger: logger, client: &http.Client{Timeout: 30 * time.Minute}, stopFlare: stopFlare, dataDBDir: dataDBDir, avManager: avManager}
}

func (h *ResourceHandler) flareDir() string {
	return filepath.Join(h.dataDir, "resources", "flaresolverr")
}
func (h *ResourceHandler) flareBinary() string {
	name := "flaresolverr"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(h.flareDir(), name)
}

func (h *ResourceHandler) FlareSolverrStatus(c *gin.Context) {
	manifest := flareManifest{}
	data, err := os.ReadFile(filepath.Join(h.flareDir(), "install.json"))
	if err == nil {
		_ = json.Unmarshal(data, &manifest)
	}
	info, statErr := os.Stat(h.flareBinary())
	c.JSON(http.StatusOK, gin.H{
		"installed": statErr == nil && !info.IsDir(),
		"version":   manifest.Version,
		"binary":    h.flareBinary(),
	})
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

type clamReleaseArtifact struct {
	Name        string
	DownloadURL string
	SHA256      string
	Version     string
}

// GitHub's unauthenticated API quota is shared by IP address. Keep a verified official
// release as a fallback so ClamAV setup still works after the 60-request hourly quota.
const clamFallbackVersion = "clamav-1.5.5"

var clamFallbackSHA256 = map[string]string{
	".linux.x86_64.deb": "fff17fb1f8917d1ea1308c9736dabe376077458aba000a5dadcce7193a8c538c",
	".win.x64.zip":      "90169f5e551010bfbd0208b50d9b2fa8988ef396cccbd46b0cc8cae03e22a4a4",
}

func lookupClamReleaseArtifact(ctx context.Context, client *http.Client, releaseURL, assetSuffix string) (clamReleaseArtifact, bool, error) {
	fallback := func() (clamReleaseArtifact, bool, error) {
		digest, ok := clamFallbackSHA256[assetSuffix]
		if !ok {
			return clamReleaseArtifact{}, false, fmt.Errorf("no pinned ClamAV release fallback for %s", assetSuffix)
		}
		name := "clamav-1.5.5" + assetSuffix
		return clamReleaseArtifact{
			Name:        name,
			DownloadURL: "https://github.com/Cisco-Talos/clamav/releases/download/" + clamFallbackVersion + "/" + name,
			SHA256:      digest,
			Version:     clamFallbackVersion,
		}, true, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
	if err != nil {
		return fallback()
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RetroOrb-Resources/1.0")
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return clamReleaseArtifact{}, false, ctx.Err()
		}
		return fallback()
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fallback()
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&release); err != nil {
		return fallback()
	}
	for _, asset := range release.Assets {
		if !strings.HasSuffix(asset.Name, assetSuffix) {
			continue
		}
		digest := strings.TrimPrefix(asset.Digest, "sha256:")
		if len(digest) != 64 || release.TagName == "" {
			break
		}
		return clamReleaseArtifact{
			Name:        asset.Name,
			DownloadURL: asset.BrowserDownloadURL,
			SHA256:      digest,
			Version:     release.TagName,
		}, false, nil
	}
	return fallback()
}

func (h *ResourceHandler) InstallFlareSolverr(c *gin.Context) {
	assetName, err := flareAssetName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		c.JSON(http.StatusNotImplemented, gin.H{"error": err.Error()})
		return
	}
	beginResourceStream(c)
	fail := func(message string) { writeResourceEvent(c, "error", gin.H{"error": message}) }
	writeResourceEvent(c, "progress", resourceProgress{Stage: "release"})
	ctx := c.Request.Context()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, flareReleaseAPI, nil)
	if err != nil {
		fail("Could not prepare release lookup.")
		return
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RetroOrb-Resources/1.0")
	res, err := h.client.Do(req)
	if err != nil {
		fail("Could not retrieve the official FlareSolverr release.")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fail("The official FlareSolverr release lookup failed.")
		return
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&release); err != nil {
		fail("The FlareSolverr release information was invalid.")
		return
	}
	var downloadURL, expectedDigest string
	for _, asset := range release.Assets {
		if asset.Name == assetName {
			downloadURL = asset.BrowserDownloadURL
			expectedDigest = strings.TrimPrefix(asset.Digest, "sha256:")
			break
		}
	}
	if downloadURL == "" || len(expectedDigest) != 64 {
		fail("The official release has no supported asset with a SHA-256 digest.")
		return
	}
	parsedDownloadURL, parseErr := url.Parse(downloadURL)
	if parseErr != nil || parsedDownloadURL.Hostname() != "github.com" || parsedDownloadURL.User != nil || !strings.HasPrefix(parsedDownloadURL.Path, "/FlareSolverr/FlareSolverr/releases/download/") {
		fail("The FlareSolverr release URL was not trusted.")
		return
	}
	parsedDownloadURL.Scheme = "https"
	downloadURL = parsedDownloadURL.String()

	if err := os.MkdirAll(filepath.Join(h.dataDir, "resources"), 0o755); err != nil {
		fail("Could not prepare the resources directory.")
		return
	}
	stage, err := os.MkdirTemp(filepath.Join(h.dataDir, "resources"), ".flaresolverr-stage-")
	if err != nil {
		fail("Could not create a temporary installation directory.")
		return
	}
	defer os.RemoveAll(stage)
	archivePath := filepath.Join(stage, assetName)
	if err := downloadBoundedProgress(ctx, h.client, downloadURL, archivePath, maxFlareArchive, func(received, total int64) {
		var percent *int
		if total > 0 {
			p := int(received * 100 / total)
			if p > 100 {
				p = 100
			}
			percent = &p
		}
		writeResourceEvent(c, "progress", resourceProgress{Stage: "download", ReceivedBytes: received, TotalBytes: total, Percent: percent})
	}); err != nil {
		message := "FlareSolverr download failed or exceeded its size limit."
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			message = "FlareSolverr download was cancelled or timed out."
		}
		fail(message)
		return
	}
	writeResourceEvent(c, "progress", resourceProgress{Stage: "verify"})
	actualDigest, err := hashFile(archivePath)
	if err != nil || !strings.EqualFold(actualDigest, expectedDigest) {
		fail("FlareSolverr archive failed SHA-256 verification.")
		return
	}
	writeResourceEvent(c, "progress", resourceProgress{Stage: "extract"})
	binaryPath := filepath.Join(stage, filepath.Base(h.flareBinary()))
	if err := extractFlareBinary(archivePath, assetName, binaryPath); err != nil {
		fail("FlareSolverr archive did not contain a valid executable.")
		return
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binaryPath, 0o755); err != nil {
			fail("Could not prepare the FlareSolverr executable.")
			return
		}
	}
	if err := os.WriteFile(filepath.Join(stage, "install.json"), fmt.Appendf(nil, "{\"version\":%q,\"sha256\":%q}\n", release.TagName, expectedDigest), 0o600); err != nil {
		fail("Could not write FlareSolverr installation metadata.")
		return
	}
	if h.stopFlare != nil {
		if err := h.stopFlare(ctx); err != nil {
			fail("Could not stop FlareSolverr before replacing it. Close active challenges and retry.")
			return
		}
	}
	if err := replaceDir(stage, h.flareDir()); err != nil {
		if h.logger != nil {
			h.logger.Warn("FlareSolverr install activation failed", "error", err)
		}
		fail("Could not activate the FlareSolverr installation. Restart the app if it is currently running.")
		return
	}
	writeResourceEvent(c, "done", gin.H{"stage": "complete", "installed": true, "version": release.TagName, "binary": h.flareBinary()})
}

func (h *ResourceHandler) RemoveFlareSolverr(c *gin.Context) {
	if h.stopFlare != nil {
		if err := h.stopFlare(c.Request.Context()); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "Could not stop FlareSolverr before removing it. Close active challenges and retry."})
			return
		}
	}
	if err := os.RemoveAll(h.flareDir()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not remove FlareSolverr. Stop it and restart the app before trying again."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"installed": false, "version": "", "binary": h.flareBinary()})
}

func (h *ResourceHandler) clamDir() string   { return filepath.Join(h.dataDir, "resources", "clamav") }
func (h *ResourceHandler) clamDBDir() string { return h.dataDBDir }

func (h *ResourceHandler) ClamAVStatus(c *gin.Context) {
	if h.avManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Antivirus service is not configured."})
		return
	}
	installed := false
	if h.dataDBDir != "" {
		engine := antivirus.NewCommandEngine(h.clamDir(), h.clamDBDir()).(*antivirus.CommandEngine)
		installed = engine.Installed()
	}
	status := h.avManager.Status()
	active := (status.Engine == "clamav" || status.Engine == "libclamav") && status.Available
	installed = installed || active
	c.JSON(http.StatusOK, gin.H{"installed": installed, "active": active, "version": status.EngineVersion, "database_version": status.DatabaseVersion, "binary": h.clamDir()})
}

func (h *ResourceHandler) InstallClamAV(c *gin.Context) {
	assetSuffix, err := clamAssetSuffix(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		c.JSON(http.StatusNotImplemented, gin.H{"error": err.Error()})
		return
	}
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("dpkg-deb"); err != nil {
			c.JSON(http.StatusNotImplemented, gin.H{"error": "ClamAV's official Linux DEB requires dpkg-deb on this system."})
			return
		}
	}
	if h.avManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Antivirus service is not configured."})
		return
	}
	beginResourceStream(c)
	fail := func(message string) { writeResourceEvent(c, "error", gin.H{"error": message}) }
	writeResourceEvent(c, "progress", resourceProgress{Stage: "release"})
	artifact, usedFallback, err := lookupClamReleaseArtifact(c.Request.Context(), h.client, clamReleaseAPI, assetSuffix)
	if err != nil {
		fail("Could not resolve a verified official ClamAV release for this platform.")
		return
	}
	if usedFallback && h.logger != nil {
		h.logger.Warn("using pinned ClamAV release because GitHub latest-release lookup was unavailable", "version", artifact.Version)
	}
	parsed, parseErr := url.Parse(artifact.DownloadURL)
	if parseErr != nil || parsed.Hostname() != "github.com" || parsed.User != nil || !strings.HasPrefix(parsed.Path, "/Cisco-Talos/clamav/releases/download/") {
		fail("The ClamAV release URL was not trusted.")
		return
	}
	parsed.Scheme = "https"
	downloadURL := parsed.String()
	if err := os.MkdirAll(filepath.Dir(h.clamDir()), 0o755); err != nil {
		fail("Could not prepare the resources directory.")
		return
	}
	stage, err := os.MkdirTemp(filepath.Dir(h.clamDir()), ".clamav-stage-")
	if err != nil {
		fail("Could not create a temporary ClamAV directory.")
		return
	}
	defer os.RemoveAll(stage)
	archive := stage + ".download"
	defer os.Remove(archive)
	if err := downloadBoundedProgress(c.Request.Context(), h.client, downloadURL, archive, 700<<20, func(received, total int64) {
		var percent *int
		if total > 0 {
			p := int(received * 100 / total)
			if p > 100 {
				p = 100
			}
			percent = &p
		}
		writeResourceEvent(c, "progress", resourceProgress{Stage: "download", ReceivedBytes: received, TotalBytes: total, Percent: percent})
	}); err != nil {
		fail("ClamAV download failed or exceeded its size limit.")
		return
	}
	writeResourceEvent(c, "progress", resourceProgress{Stage: "verify"})
	actual, err := hashFile(archive)
	if err != nil || !strings.EqualFold(actual, artifact.SHA256) {
		fail("ClamAV archive failed SHA-256 verification.")
		return
	}
	writeResourceEvent(c, "progress", resourceProgress{Stage: "extract"})
	if runtime.GOOS == "windows" {
		if err := extractZipSafely(archive, stage); err != nil {
			fail("ClamAV ZIP could not be safely extracted.")
			return
		}
	} else {
		dpkgDeb, _ := exec.LookPath("dpkg-deb")
		cmd := exec.CommandContext(c.Request.Context(), dpkgDeb, "-x", archive, stage)
		if output, err := cmd.CombinedOutput(); err != nil {
			if h.logger != nil {
				h.logger.Warn("ClamAV DEB extraction failed", "error", err, "output", strings.TrimSpace(string(output)))
			}
			fail("The official ClamAV DEB package could not be unpacked.")
			return
		}
	}
	if err := os.MkdirAll(h.clamDBDir(), 0o755); err != nil {
		fail("Could not create the ClamAV signature directory.")
		return
	}
	if err := h.avManager.ReplaceEngine(antivirus.NewBuiltinEngine(h.clamDBDir())); err != nil {
		fail("Could not pause ClamAV scans before updating signatures.")
		return
	}
	writeResourceEvent(c, "progress", resourceProgress{Stage: "signatures"})
	stagedEngine := antivirus.NewCommandEngine(stage, h.clamDBDir()).(*antivirus.CommandEngine)
	if err := runFreshclam(c.Request.Context(), stagedEngine, h.clamDBDir()); err != nil {
		fail("ClamAV signature download failed: " + err.Error())
		return
	}
	if err := stagedEngine.Initialize(c.Request.Context()); err != nil {
		fail("The ClamAV runtime could not start on this system: " + err.Error())
		return
	}
	version := stagedEngine.Version()
	_ = stagedEngine.Close()
	writeResourceEvent(c, "progress", resourceProgress{Stage: "activate"})
	if err := replaceDir(stage, h.clamDir()); err != nil {
		fail("Could not activate ClamAV. Close active scans and retry.")
		return
	}
	engine := antivirus.NewCommandEngine(h.clamDir(), h.clamDBDir())
	if err := h.avManager.ReplaceEngine(engine); err != nil {
		fail("ClamAV was installed but could not be activated: " + err.Error())
		return
	}
	writeResourceEvent(c, "done", gin.H{"stage": "complete", "installed": true, "active": true, "version": version})
}

func (h *ResourceHandler) RemoveClamAV(c *gin.Context) {
	if h.avManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Antivirus service is not configured."})
		return
	}
	if err := h.avManager.ReplaceEngine(antivirus.NewBuiltinEngine(h.clamDBDir())); err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "Could not switch away from ClamAV before removing it."})
		return
	}
	if err := os.RemoveAll(h.clamDir()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not remove ClamAV runtime."})
		return
	}
	if managedResourcePath(h.dataDir, h.clamDBDir()) {
		if entries, err := os.ReadDir(h.clamDBDir()); err == nil {
			for _, entry := range entries {
				name := strings.ToLower(entry.Name())
				if strings.HasSuffix(name, ".cvd") || strings.HasSuffix(name, ".cld") || name == "freshclam.conf" || name == "freshclam.log" {
					_ = os.Remove(filepath.Join(h.clamDBDir(), entry.Name()))
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"installed": false, "active": false, "version": "", "database_version": ""})
}

func managedResourcePath(dataDir, resourceDir string) bool {
	base, err := filepath.Abs(filepath.Clean(dataDir))
	if err != nil {
		return false
	}
	target, err := filepath.Abs(filepath.Clean(resourceDir))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func runFreshclam(ctx context.Context, engine *antivirus.CommandEngine, dbDir string) error {
	if _, err := os.Stat(engine.FreshclamPath()); err != nil {
		return fmt.Errorf("freshclam executable missing")
	}
	configPath := filepath.Join(dbDir, "freshclam.conf")
	config := fmt.Sprintf("DatabaseDirectory %s\nDatabaseMirror database.clamav.net\nForeground yes\nChecks 24\n", filepath.ToSlash(dbDir))
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		return fmt.Errorf("could not create FreshClam configuration")
	}
	cmd := exec.CommandContext(ctx, engine.FreshclamPath(), "--config-file="+configPath, "--datadir="+dbDir, "--stdout")
	cmd.Env = engine.Environment()
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("freshclam: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

const clamReleaseAPI = "https://api.github.com/repos/Cisco-Talos/clamav/releases/latest"

func clamAssetSuffix(goos, arch string) (string, error) {
	if arch != "amd64" {
		return "", fmt.Errorf("ClamAV resources currently support x64 only (this device is %s).", arch)
	}
	switch goos {
	case "linux":
		return ".linux.x86_64.deb", nil
	case "windows":
		return ".win.x64.zip", nil
	default:
		return "", fmt.Errorf("ClamAV release is not available for %s.", goos)
	}
}

func extractZipSafely(archive, target string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	root := filepath.Clean(target) + string(os.PathSeparator)
	var expanded uint64
	for _, entry := range zr.File {
		if entry.FileInfo().Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive contains a symbolic link")
		}
		name := filepath.FromSlash(entry.Name)
		path := filepath.Clean(filepath.Join(target, name))
		if !strings.HasPrefix(path, root) {
			return fmt.Errorf("archive entry escapes extraction directory")
		}
		if entry.UncompressedSize64 > (2<<30)-expanded {
			return fmt.Errorf("archive exceeds extraction limit")
		}
		expanded += entry.UncompressedSize64
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, entry.Mode().Perm()&0o755)
		if err != nil {
			r.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(r, int64(entry.UncompressedSize64)+1))
		closeOutErr, closeRErr := out.Close(), r.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		if closeRErr != nil {
			return closeRErr
		}
	}
	return nil
}

func flareAssetName(goos, arch string) (string, error) {
	if arch != "amd64" {
		return "", fmt.Errorf("FlareSolverr installer currently supports x64 only (this device is %s).", arch)
	}
	switch goos {
	case "linux":
		return "flaresolverr_linux_x64.tar.gz", nil
	case "windows":
		return "flaresolverr_windows_x64.zip", nil
	default:
		return "", fmt.Errorf("FlareSolverr installer is not available for %s.", goos)
	}
}

func downloadBounded(ctx context.Context, client *http.Client, url, target string, max int64) error {
	return downloadBoundedProgress(ctx, client, url, target, max, nil)
}

func downloadBoundedProgress(ctx context.Context, client *http.Client, url, target string, max int64, progress func(received, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RetroOrb-Resources/1.0")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > max {
		return fmt.Errorf("unexpected download response")
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	total := res.ContentLength
	if progress != nil {
		progress(0, total)
	}
	buf := make([]byte, 128*1024)
	var received int64
	lastReport := time.Now()
	var copyErr error
	for {
		if err := ctx.Err(); err != nil {
			copyErr = err
			break
		}
		n, readErr := res.Body.Read(buf)
		if n > 0 {
			if received+int64(n) > max {
				copyErr = fmt.Errorf("download exceeds size limit")
				break
			}
			written, writeErr := f.Write(buf[:n])
			received += int64(written)
			if writeErr != nil {
				copyErr = writeErr
				break
			}
			if written != n {
				copyErr = io.ErrShortWrite
				break
			}
			if progress != nil && (time.Since(lastReport) >= 150*time.Millisecond || (total > 0 && received >= total)) {
				progress(received, total)
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			copyErr = readErr
			break
		}
	}
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if info.Size() > max {
		return fmt.Errorf("download exceeds size limit")
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractFlareBinary(archivePath, assetName, target string) error {
	if strings.HasSuffix(assetName, ".zip") {
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return err
		}
		defer zr.Close()
		for _, f := range zr.File {
			if strings.EqualFold(filepath.Base(filepath.Clean(f.Name)), "flaresolverr.exe") && !f.FileInfo().IsDir() {
				r, err := f.Open()
				if err != nil {
					return err
				}
				return copyExecutable(r, target)
			}
		}
		return errors.New("binary missing")
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		if filepath.Base(filepath.Clean(header.Name)) == "flaresolverr" {
			if header.Size <= 0 || header.Size > maxFlareBinary {
				return errors.New("invalid executable size")
			}
			return copyExecutable(io.LimitReader(tr, maxFlareBinary+1), target)
		}
	}
	return errors.New("binary missing")
}

func copyExecutable(source io.Reader, target string) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(source, maxFlareBinary+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written <= 0 || written > maxFlareBinary {
		return errors.New("invalid executable size")
	}
	return nil
}

func replaceDir(stage, target string) error {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	backup := target + ".previous"
	_ = os.RemoveAll(backup)
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(stage, target); err != nil {
		_ = os.Rename(backup, target)
		return err
	}
	return os.RemoveAll(backup)
}
