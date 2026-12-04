package emulation

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"retromancy/api/internal/domain"
)

var unsafeSegmentRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// DetectEnvironment inspects runtime.GOOS and runtime.GOARCH for Libretro/RetroArch compatibility.
func DetectEnvironment() domain.EmulationEnvironment {
	return EnvironmentFor(runtime.GOOS, runtime.GOARCH)
}

// EnvironmentFor resolves Libretro OS, architecture, binary extension, and support status for any os/arch pair.
func EnvironmentFor(goos, goarch string) domain.EmulationEnvironment {
	osLower := strings.ToLower(strings.TrimSpace(goos))
	archLower := strings.ToLower(strings.TrimSpace(goarch))

	env := domain.EmulationEnvironment{
		OS:   osLower,
		Arch: archLower,
	}

	switch osLower {
	case "linux":
		env.LibretroOS = "linux"
		env.CoreExtension = ".so"
		env.RuntimeArtifact = "RetroArch.7z"
		switch archLower {
		case "amd64", "x86_64":
			env.LibretroArch = "x86_64"
			env.Supported = true
		case "arm64", "aarch64":
			env.LibretroArch = "aarch64"
			env.Supported = true
		default:
			env.Supported = false
			env.UnsupportedNote = fmt.Sprintf("Arquitetura Linux não suportada para RetroArch automático: %s.", goarch)
		}
	case "windows":
		env.LibretroOS = "windows"
		env.CoreExtension = ".dll"
		env.RuntimeArtifact = "RetroArch.7z"
		switch archLower {
		case "amd64", "x86_64":
			env.LibretroArch = "x86_64"
			env.Supported = true
		case "arm64", "aarch64":
			env.LibretroArch = "arm64"
			env.Supported = true
		default:
			env.Supported = false
			env.UnsupportedNote = fmt.Sprintf("Arquitetura Windows não suportada para RetroArch automático: %s.", goarch)
		}
	case "darwin":
		env.Supported = false
		env.UnsupportedNote = "macOS ainda não é suportado nesta versão."
	default:
		env.Supported = false
		env.UnsupportedNote = fmt.Sprintf("Sistema operacional não suportado nesta versão: %s.", goos)
	}

	return env
}

// PlatformKey returns "<os>-<arch>" used to segregate shared runtimes and cores by platform.
func PlatformKey(env domain.EmulationEnvironment) string {
	osPart := sanitizeToken(env.OS)
	if osPart == "" {
		osPart = "unknown"
	}
	archPart := sanitizeToken(env.Arch)
	if archPart == "" {
		archPart = "unknown"
	}
	return osPart + "-" + archPart
}

func sanitizeToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	cleaned := unsafeSegmentRe.ReplaceAllString(trimmed, "_")
	cleaned = strings.Trim(cleaned, "._-")
	return cleaned
}

func makeInstallKey(version, buildID string) string {
	ver := sanitizeToken(version)
	if ver == "" {
		ver = "unknown"
	}
	bid := sanitizeToken(buildID)
	if bid == "" || bid == ver {
		return ver
	}
	return ver + "-" + bid
}

func makeProfileID(coreID, version, buildID string, hasCollision bool) string {
	cid := sanitizeToken(coreID)
	ver := sanitizeToken(version)
	if cid == "" {
		cid = "core"
	}
	if ver == "" {
		ver = "latest"
	}
	bid := sanitizeToken(buildID)
	if hasCollision && bid != "" && bid != ver {
		return fmt.Sprintf("%s_%s_%s", cid, ver, bid)
	}
	return fmt.Sprintf("%s_%s", cid, ver)
}

// ValidateExecutableBinary checks that the extracted binary matches ELF (Linux) or PE/MZ (Windows) headers.
func ValidateExecutableBinary(env domain.EmulationEnvironment, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat binary %s: %w", filepath.Base(path), err)
	}
	if info.IsDir() || info.Size() < 4 {
		return fmt.Errorf("arquivo binário inválido ou vazio: %s", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var hdr [4]byte
	n, err := f.Read(hdr[:])
	if err != nil || n < 2 {
		return fmt.Errorf("não foi possível ler o cabeçalho do executável %s", filepath.Base(path))
	}

	switch env.OS {
	case "linux":
		if n < 4 || !bytes.Equal(hdr[:4], []byte{0x7f, 'E', 'L', 'F'}) {
			return fmt.Errorf("binário Linux inválido (esperado ELF): %s", filepath.Base(path))
		}
	case "windows":
		if hdr[0] != 'M' || hdr[1] != 'Z' {
			return fmt.Errorf("binário Windows inválido (esperado cabeçalho PE/MZ): %s", filepath.Base(path))
		}
	}
	return nil
}

func isWithinDir(root, candidate string) bool {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(candidate) == "" {
		return false
	}
	absRoot, err1 := filepath.Abs(root)
	absCand, err2 := filepath.Abs(candidate)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absCand)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
