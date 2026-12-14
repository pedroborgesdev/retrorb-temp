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
	flareReleaseAPI  = "https://api.github.com/repos/FlareSolverr/FlareSolverr/releases/latest"
	maxFlareArchive  = 400 << 20
	maxFlareBinary   = 600 << 20
	maxFlareExpanded = 2 << 30
	maxFlareEntries  = 16384
)

type ResourceHandler struct {
	dataDir     string
	logger      *slog.Logger
	client      *http.Client
	stopFlare   func(context.Context) error
	dataDBDir   string
	avManager   *antivirus.Manager
	githubToken string
}

type flareManifest struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

func NewResourceHandler(dataDir string, logger *slog.Logger, stopFlare func(context.Context) error, dataDBDir string, avManager *antivirus.Manager) *ResourceHandler {
	return &ResourceHandler{dataDir: dataDir, logger: logger, client: &http.Client{Timeout: 30 * time.Minute}, stopFlare: stopFlare, dataDBDir: dataDBDir, avManager: avManager}
}

func (h *ResourceHandler) WithGitHubToken(token string) *ResourceHandler {
	h.githubToken = strings.TrimSpace(token)
	return h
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

type flareReleaseArtifact struct {
	Name        string
	DownloadURL string
	SHA256      string
	Version     string
}

const flareFallbackVersion = "v3.5.2"

var flareFallbackSHA256 = map[string]string{
	"flaresolverr_linux_x64.tar.gz": "84f6df48849b2e1742692841805c4f284118fe4e2798b49d3a78159e89a46a91",
	"flaresolverr_windows_x64.zip":  "309abd7c821546325ae6c509b40d969c5e39034be2314d21b3f5e0517feda7a7",
}

func lookupFlareReleaseArtifact(ctx context.Context, client *http.Client, releaseURL, assetName, githubToken string) (flareReleaseArtifact, bool, error) {
	fallback := func() (flareReleaseArtifact, bool, error) {
		digest, ok := flareFallbackSHA256[assetName]
		if !ok {
			return flareReleaseArtifact{}, false, fmt.Errorf("no pinned FlareSolverr release fallback for %s", assetName)
		}
		return flareReleaseArtifact{
			Name:        assetName,
			DownloadURL: "https://github.com/FlareSolverr/FlareSolverr/releases/download/" + flareFallbackVersion + "/" + assetName,
			SHA256:      digest,
			Version:     flareFallbackVersion,
		}, true, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
	if err != nil {
		return fallback()
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RetroOrb-Resources/1.0")
	if token := strings.TrimSpace(githubToken); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return flareReleaseArtifact{}, false, ctx.Err()
		}
		return fallback()
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fallback()
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&release); err != nil {
		return fallback()
	}
	for _, asset := range release.Assets {
		if asset.Name != assetName {
			continue
		}
		digest := strings.TrimPrefix(asset.Digest, "sha256:")
		if len(digest) != 64 || release.TagName == "" {
			return fallback()
		}
		return flareReleaseArtifact{
			Name:        asset.Name,
			DownloadURL: asset.BrowserDownloadURL,
			SHA256:      digest,
			Version:     release.TagName,
		}, false, nil
	}
	return fallback()
}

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
	artifact, fallback, err := lookupFlareReleaseArtifact(ctx, h.client, flareReleaseAPI, assetName, h.githubToken)
	if err != nil {
		fail("Could not retrieve the official FlareSolverr release.")
		return
	}
	if fallback && h.logger != nil {
		h.logger.Warn("GitHub release lookup unavailable; using pinned FlareSolverr fallback", "version", artifact.Version, "asset", artifact.Name)
	}
	downloadURL, expectedDigest := artifact.DownloadURL, artifact.SHA256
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
		fail("FlareSolverr archive did not contain a valid application bundle.")
		return
	}
	if err := os.Remove(archivePath); err != nil {
		fail("Could not finalize the FlareSolverr application bundle.")
		return
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binaryPath, 0o755); err != nil {
			fail("Could not prepare the FlareSolverr executable.")
			return
		}
	}
	if err := os.WriteFile(filepath.Join(stage, "install.json"), fmt.Appendf(nil, "{\"version\":%q,\"sha256\":%q}\n", artifact.Version, expectedDigest), 0o600); err != nil {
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
	writeResourceEvent(c, "done", gin.H{"stage": "complete", "installed": true, "version": artifact.Version, "binary": h.flareBinary()})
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

// extractFlareBinary keeps the complete application bundle. Recent official
// releases are PyInstaller onedir builds: the launcher needs the sibling
// _internal directory (including Chromium and shared libraries) at runtime.
func extractFlareBinary(archivePath, assetName, target string) error {
	targetDir := filepath.Dir(target)
	unpackDir, err := os.MkdirTemp(targetDir, ".flaresolverr-unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(unpackDir)

	if strings.HasSuffix(assetName, ".zip") {
		err = extractFlareZip(archivePath, unpackDir)
	} else {
		err = extractFlareTarGzip(archivePath, unpackDir)
	}
	if err != nil {
		return err
	}

	binaryName := "flaresolverr"
	if strings.HasSuffix(assetName, ".zip") {
		binaryName += ".exe"
	}
	binary, err := findSingleFlareBinary(unpackDir, binaryName)
	if err != nil {
		return err
	}
	info, err := os.Stat(binary)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxFlareBinary {
		return errors.New("invalid executable size")
	}

	bundleDir := filepath.Dir(binary)
	entries, err := os.ReadDir(bundleDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		destination := filepath.Join(targetDir, entry.Name())
		if _, statErr := os.Lstat(destination); !errors.Is(statErr, os.ErrNotExist) {
			if statErr != nil {
				return statErr
			}
			return fmt.Errorf("bundle entry %q conflicts with installer staging", entry.Name())
		}
		if err := os.Rename(filepath.Join(bundleDir, entry.Name()), destination); err != nil {
			return err
		}
	}
	if _, err := os.Stat(target); err != nil {
		return errors.New("binary missing after bundle extraction")
	}
	return nil
}

func safeFlareArchivePath(root, name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') {
		return "", errors.New("archive contains an invalid path")
	}
	normalized := filepath.FromSlash(name)
	if filepath.IsAbs(normalized) {
		return "", errors.New("archive entry escapes extraction directory")
	}
	path := filepath.Clean(filepath.Join(root, normalized))
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", errors.New("archive entry escapes extraction directory")
	}
	return path, nil
}

func extractFlareZip(archivePath, target string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	if len(zr.File) > maxFlareEntries {
		return errors.New("archive contains too many entries")
	}
	var expanded uint64
	for _, entry := range zr.File {
		if entry.FileInfo().Mode()&os.ModeType != 0 && !entry.FileInfo().IsDir() {
			return errors.New("archive contains a non-regular entry")
		}
		if entry.UncompressedSize64 > uint64(maxFlareExpanded)-expanded {
			return errors.New("archive exceeds extraction limit")
		}
		expanded += entry.UncompressedSize64
		path, err := safeFlareArchivePath(target, entry.Name)
		if err != nil {
			return err
		}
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
		mode := entry.Mode().Perm()
		if mode == 0 {
			mode = 0o600
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			r.Close()
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(r, int64(entry.UncompressedSize64)+1))
		closeOutErr, closeRErr := out.Close(), r.Close()
		if copyErr != nil || written != int64(entry.UncompressedSize64) {
			return errors.New("archive entry could not be extracted completely")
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

func extractFlareTarGzip(archivePath, target string) error {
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
	var expanded int64
	entries := 0
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		entries++
		if entries > maxFlareEntries {
			return errors.New("archive contains too many entries")
		}
		path, err := safeFlareArchivePath(target, header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if header.Size < 0 || header.Size > maxFlareExpanded-expanded {
				return errors.New("archive exceeds extraction limit")
			}
			expanded += header.Size
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(header.Mode).Perm()
			if mode == 0 {
				mode = 0o600
			}
			out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			written, copyErr := io.Copy(out, io.LimitReader(tr, header.Size+1))
			closeErr := out.Close()
			if copyErr != nil || written != header.Size {
				return errors.New("archive entry could not be extracted completely")
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return errors.New("archive contains a non-regular entry")
		}
	}
}

func findSingleFlareBinary(root, name string) (string, error) {
	var found string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type().IsRegular() && strings.EqualFold(entry.Name(), name) {
			if found != "" {
				return errors.New("archive contains multiple FlareSolverr executables")
			}
			found = path
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("binary missing")
	}
	return found, nil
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
