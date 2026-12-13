package localai

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type installedManifest struct {
	RuntimeVersion string            `json:"runtime_version"`
	ModelSHA256    string            `json:"model_sha256"`
	Binary         string            `json:"binary"`
	RuntimeHashes  map[string]string `json:"runtime_hashes"`
}

type installer struct {
	dir       string
	artifacts Artifacts
	client    *http.Client
}

func newInstaller(dir string) *installer {
	return &installer{dir: dir, artifacts: PinnedArtifacts(), client: &http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 8 {
			return fmt.Errorf("unsafe artifact redirect")
		}
		return nil
	}}}
}

func (i *installer) modelPath() string {
	return filepath.Join(i.dir, "models", i.artifacts.Model.Filename)
}
func (i *installer) manifestPath() string { return filepath.Join(i.dir, "manifests", "model.json") }

func (i *installer) installed() (installedManifest, bool) {
	var m installedManifest
	raw, err := os.ReadFile(i.manifestPath())
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return m, false
	}
	if m.RuntimeVersion != i.artifacts.RuntimeVersion || m.ModelSHA256 != i.artifacts.Model.SHA256 || !filepath.IsLocal(m.Binary) || len(m.RuntimeHashes) == 0 {
		return m, false
	}
	model, err := os.Stat(i.modelPath())
	if err != nil || model.Size() != i.artifacts.Model.Size {
		return m, false
	}
	binary, err := os.Stat(filepath.Join(i.dir, "runtime", m.Binary))
	return m, err == nil && binary.Mode().IsRegular()
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (i *installer) verify(ctx context.Context, m installedManifest) error {
	checks := map[string]string{i.modelPath(): i.artifacts.Model.SHA256}
	for name, sum := range m.RuntimeHashes {
		if !filepath.IsLocal(name) {
			return fmt.Errorf("invalid runtime manifest")
		}
		checks[filepath.Join(i.dir, "runtime", name)] = sum
	}
	for path, sum := range checks {
		if err := ctx.Err(); err != nil {
			return err
		}
		got, err := fileHash(path)
		if err != nil {
			return err
		}
		if got != sum {
			return fmt.Errorf("AI component integrity check failed: %s", filepath.Base(path))
		}
	}
	return nil
}

func (i *installer) install(ctx context.Context, progress func(string, int)) error {
	a, ok := i.artifacts.Runtimes[platformKey()]
	if !ok {
		return fmt.Errorf("no CPU runtime available for %s", platformKey())
	}
	if err := os.MkdirAll(i.dir, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(i.dir, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	archive := filepath.Join(stage, "runtime.archive")
	if err = i.download(ctx, a, archive, func(p int) { progress("runtime", p/5) }); err != nil {
		return err
	}
	runtimeDir := filepath.Join(stage, "runtime")
	if err = extractArchive(archive, a.Format, runtimeDir); err != nil {
		return err
	}
	m := installedManifest{RuntimeVersion: i.artifacts.RuntimeVersion, ModelSHA256: i.artifacts.Model.SHA256, RuntimeHashes: map[string]string{}}
	err = filepath.WalkDir(runtimeDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(runtimeDir, path)
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		sum, e := fileHash(path)
		if e != nil {
			return e
		}
		m.RuntimeHashes[rel] = sum
		if entry.Name() == "llama-server" || entry.Name() == "llama-server.exe" {
			m.Binary = rel
		}
		return nil
	})
	if err != nil {
		return err
	}
	if m.Binary == "" {
		return fmt.Errorf("official archive contains no llama-server")
	}
	if err = os.MkdirAll(filepath.Join(i.dir, "models"), 0o755); err != nil {
		return err
	}
	// A verified model from a previous runtime version can be reused offline.
	if sum, _ := fileHash(i.modelPath()); sum != i.artifacts.Model.SHA256 {
		model := filepath.Join(stage, "model.gguf")
		if err = i.download(ctx, i.artifacts.Model, model, func(p int) { progress("model", 20+p*75/100) }); err != nil {
			return err
		}
		if err = os.Rename(model, i.modelPath()); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	progress("verifying", 96)
	// Runtime version directories avoid replacing an in-use executable and make
	// interrupted upgrades recoverable without trusting partial downloads.
	versionDir := filepath.Join(i.dir, "runtime", i.artifacts.RuntimeVersion)
	if err = os.MkdirAll(filepath.Dir(versionDir), 0o755); err != nil {
		return err
	}
	if err = os.RemoveAll(versionDir); err != nil {
		return err
	}
	if err = os.Rename(runtimeDir, versionDir); err != nil {
		return err
	}
	m.Binary = filepath.Join(i.artifacts.RuntimeVersion, m.Binary)
	hashes := map[string]string{}
	for name, sum := range m.RuntimeHashes {
		hashes[filepath.Join(i.artifacts.RuntimeVersion, name)] = sum
	}
	m.RuntimeHashes = hashes
	if err = os.MkdirAll(filepath.Dir(i.manifestPath()), 0o755); err != nil {
		return err
	}
	for _, name := range []string{"llama.cpp-MIT.txt", "SmolLM2-APACHE-2.0.txt"} {
		license, err := licenseFiles.ReadFile("licenses/" + name)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(filepath.Dir(i.manifestPath()), name), license, 0o644); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	marker := filepath.Join(stage, "model.json")
	if err = os.WriteFile(marker, raw, 0o644); err != nil {
		return err
	}
	if err = os.Rename(marker, i.manifestPath()); err != nil {
		return err
	}
	progress("ready", 100)
	return nil
}

type progressWriter struct {
	written, total int64
	report         func(int)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.written += int64(len(b))
	if p.total > 0 {
		n := int(p.written * 100 / p.total)
		if n > 100 {
			n = 100
		}
		p.report(n)
	}
	return len(b), nil
}

func (i *installer) download(ctx context.Context, a Artifact, path string, report func(int)) error {
	if !strings.HasPrefix(a.URL, "https://") || len(a.SHA256) != 64 {
		return fmt.Errorf("invalid pinned artifact")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Retrorb-LocalAI/1")
	resp, err := i.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("AI download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadBytes {
		return fmt.Errorf("AI artifact exceeds download limit")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h, &progressWriter{total: resp.ContentLength, report: report}), io.LimitReader(resp.Body, maxDownloadBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n > maxDownloadBytes || (a.Size > 0 && n != a.Size) {
		return fmt.Errorf("AI artifact size mismatch")
	}
	if hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return fmt.Errorf("AI artifact SHA-256 mismatch")
	}
	return nil
}

func extractArchive(src, format, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	var total int64
	write := func(name string, mode os.FileMode, size int64, r io.Reader) error {
		name = filepath.FromSlash(name)
		if !filepath.IsLocal(name) || strings.Contains(name, "\\") {
			return fmt.Errorf("unsafe archive path")
		}
		if size < 0 || size > maxExtractedBytes-total {
			return fmt.Errorf("runtime archive exceeds extraction limit")
		}
		total += size
		path := filepath.Join(dst, name)
		if mode.IsDir() {
			return os.MkdirAll(path, 0o755)
		}
		if !mode.IsRegular() {
			return fmt.Errorf("unsupported archive entry")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm()&0o755|0o600)
		if err != nil {
			return err
		}
		n, e := io.Copy(f, io.LimitReader(r, size+1))
		ce := f.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
		if n != size {
			return fmt.Errorf("truncated archive entry")
		}
		return nil
	}
	if format == "zip" {
		z, err := zip.OpenReader(src)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				return err
			}
			err = write(f.Name, f.Mode(), int64(f.UncompressedSize64), r)
			r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	if format != "tar.gz" {
		return fmt.Errorf("unsupported archive format")
	}
	f, err := os.Open(src)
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
	type link struct{ name, target string }
	var links []link
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeSymlink {
			if !filepath.IsLocal(filepath.FromSlash(h.Name)) || filepath.IsAbs(h.Linkname) || strings.Contains(h.Linkname, "\\") {
				return fmt.Errorf("unsafe runtime symlink")
			}
			resolved := filepath.Join(filepath.Dir(filepath.FromSlash(h.Name)), filepath.FromSlash(h.Linkname))
			if !filepath.IsLocal(resolved) {
				return fmt.Errorf("unsafe runtime symlink")
			}
			links = append(links, link{h.Name, h.Linkname})
			continue
		}
		if err := write(h.Name, h.FileInfo().Mode(), h.Size, tr); err != nil {
			return err
		}
	}
	// Create links only after regular files: archive paths can never traverse one.
	for _, l := range links {
		if err := os.Symlink(l.target, filepath.Join(dst, filepath.FromSlash(l.name))); err != nil {
			return err
		}
	}
	return nil
}
