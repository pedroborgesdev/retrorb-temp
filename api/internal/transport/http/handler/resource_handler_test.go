package handler

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFlareAssetName(t *testing.T) {
	tests := []struct {
		goos, arch, want string
		ok               bool
	}{
		{"linux", "amd64", "flaresolverr_linux_x64.tar.gz", true},
		{"windows", "amd64", "flaresolverr_windows_x64.zip", true},
		{"darwin", "amd64", "", false},
		{"linux", "arm64", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.goos+"-"+tt.arch, func(t *testing.T) {
			got, err := flareAssetName(tt.goos, tt.arch)
			if (err == nil) != tt.ok || got != tt.want {
				t.Fatalf("flareAssetName(%q, %q) = %q, %v; want %q, ok=%v", tt.goos, tt.arch, got, err, tt.want, tt.ok)
			}
		})
	}
}

func TestClamAssetSuffix(t *testing.T) {
	for _, test := range []struct {
		goos, arch, want string
		ok               bool
	}{
		{"linux", "amd64", ".linux.x86_64.deb", true},
		{"windows", "amd64", ".win.x64.zip", true},
		{"darwin", "amd64", "", false},
		{"linux", "arm64", "", false},
	} {
		got, err := clamAssetSuffix(test.goos, test.arch)
		if (err == nil) != test.ok || got != test.want {
			t.Fatalf("clamAssetSuffix(%q, %q) = %q, %v", test.goos, test.arch, got, err)
		}
	}
}

func TestLookupClamReleaseArtifactFallsBackOnGitHubRateLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
	}))
	defer server.Close()

	artifact, fallback, err := lookupClamReleaseArtifact(context.Background(), server.Client(), server.URL, ".linux.x86_64.deb")
	if err != nil {
		t.Fatal(err)
	}
	if !fallback || artifact.Version != clamFallbackVersion || artifact.Name != "clamav-1.5.5.linux.x86_64.deb" {
		t.Fatalf("unexpected fallback artifact: %+v fallback=%v", artifact, fallback)
	}
	if artifact.SHA256 != "fff17fb1f8917d1ea1308c9736dabe376077458aba000a5dadcce7193a8c538c" {
		t.Fatalf("unexpected fallback digest: %s", artifact.SHA256)
	}
}

func TestLookupClamReleaseArtifactUsesLatestWhenAvailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"clamav-9.9.9","assets":[{"name":"clamav-9.9.9.win.x64.zip","browser_download_url":"https://github.com/Cisco-Talos/clamav/releases/download/clamav-9.9.9/clamav-9.9.9.win.x64.zip","digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}]}`))
	}))
	defer server.Close()

	artifact, fallback, err := lookupClamReleaseArtifact(context.Background(), server.Client(), server.URL, ".win.x64.zip")
	if err != nil {
		t.Fatal(err)
	}
	if fallback || artifact.Version != "clamav-9.9.9" || artifact.SHA256 != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("did not select latest release artifact: %+v fallback=%v", artifact, fallback)
	}
}

func TestDownloadBoundedProgressReportsBytes(t *testing.T) {
	body := []byte("resource archive payload")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	defer server.Close()
	target := filepath.Join(t.TempDir(), "asset")
	var lastReceived, lastTotal int64
	err := downloadBoundedProgress(context.Background(), server.Client(), server.URL, target, 1024, func(received, total int64) {
		lastReceived, lastTotal = received, total
	})
	if err != nil {
		t.Fatal(err)
	}
	if lastReceived != int64(len(body)) || lastTotal != int64(len(body)) {
		t.Fatalf("progress=(%d,%d), want (%d,%d)", lastReceived, lastTotal, len(body), len(body))
	}
}

func TestExtractZipSafelyRejectsPathTraversal(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "unsafe.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	entry, err := zw.Create("../outside.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write([]byte("unsafe"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractZipSafely(archive, t.TempDir()); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
}

func TestExtractFlareBinary(t *testing.T) {
	t.Run("zip", func(t *testing.T) {
		archive := filepath.Join(t.TempDir(), "asset.zip")
		f, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		entry, err := zw.Create("package/flaresolverr.exe")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("test-exe")); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}

		target := filepath.Join(t.TempDir(), "flaresolverr.exe")
		if err := extractFlareBinary(archive, "flaresolverr_windows_x64.zip", target); err != nil {
			t.Fatal(err)
		}
		assertContent(t, target, "test-exe")
	})

	t.Run("tar gzip", func(t *testing.T) {
		archive := filepath.Join(t.TempDir(), "asset.tar.gz")
		f, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		payload := []byte("test-linux-binary")
		if err := tw.WriteHeader(&tar.Header{Name: "package/flaresolverr", Mode: 0o755, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}

		target := filepath.Join(t.TempDir(), "flaresolverr")
		if err := extractFlareBinary(archive, "flaresolverr_linux_x64.tar.gz", target); err != nil {
			t.Fatal(err)
		}
		assertContent(t, target, string(payload))
	})
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("file content = %q, want %q", got, want)
	}
}

func TestFlareBinaryNameMatchesPlatform(t *testing.T) {
	h := NewResourceHandler(t.TempDir(), nil, nil, t.TempDir(), nil)
	want := "flaresolverr"
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	if filepath.Base(h.flareBinary()) != want {
		t.Fatalf("flareBinary basename = %q, want %q", filepath.Base(h.flareBinary()), want)
	}
}
