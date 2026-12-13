package antivirus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

var clamFindingPattern = regexp.MustCompile(`: (.+) FOUND$`)

func ptrString(value string) *string { return &value }

// CommandEngine uses the official ClamAV clamscan/freshclam executables installed per-user.
type CommandEngine struct {
	runtimeDir string
	dbDir      string
	binary     string
	version    string
	dbVersion  string
	available  bool
}

func NewCommandEngine(runtimeDir, dbDir string) ports.AntivirusEngine {
	return &CommandEngine{runtimeDir: runtimeDir, dbDir: dbDir}
}

func (e *CommandEngine) Name() string            { return "clamav" }
func (e *CommandEngine) Version() string         { return e.version }
func (e *CommandEngine) DatabaseVersion() string { return e.dbVersion }
func (e *CommandEngine) Available() bool         { return e.available }
func (e *CommandEngine) Close() error            { e.available = false; return nil }

func (e *CommandEngine) Initialize(ctx context.Context) error {
	e.binary = e.ScannerPath()
	if _, err := os.Stat(e.binary); err != nil {
		return fmt.Errorf("ClamAV scanner is not installed: %w", err)
	}
	if !hasClamDatabase(e.dbDir) {
		return errors.New("ClamAV signatures are missing; update the database first")
	}
	cmd := e.command(ctx, e.binary, "--database="+e.dbDir, "--version")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ClamAV could not start: %s", strings.TrimSpace(string(output)))
	}
	line := strings.TrimSpace(string(output))
	parts := strings.SplitN(line, "/", 3)
	e.version = strings.TrimSpace(strings.TrimPrefix(parts[0], "ClamAV "))
	e.dbVersion = "loaded"
	if len(parts) > 1 && parts[1] != "" {
		e.dbVersion = "daily " + parts[1]
	}
	e.available = true
	return nil
}

func (e *CommandEngine) ReloadDatabase(ctx context.Context) error {
	return e.Initialize(ctx)
}

func (e *CommandEngine) ScanFile(ctx context.Context, path string) (domain.AntivirusReport, error) {
	started := time.Now()
	sha, _, shaErr := computeFileSHA256(path)
	now := time.Now().UTC().Format(time.RFC3339)
	if shaErr != nil {
		return e.errorReport(sha, now, started, shaErr)
	}
	if !e.available {
		return e.errorReport(sha, now, started, errors.New("ClamAV is not ready"))
	}
	cmd := e.command(ctx, e.binary, "--no-summary", "--database="+e.dbDir, path)
	output, err := cmd.CombinedOutput()
	duration := time.Since(started).Milliseconds()
	if ctx.Err() != nil {
		return domain.AntivirusReport{Status: domain.AVStatusInconclusive, Engine: e.Name(), EngineVersion: e.Version(), DatabaseVersion: e.DatabaseVersion(), SHA256: sha, ScanDurationMs: duration, ScanComplete: false, ScannedAt: &now, Error: ptrString(ctx.Err().Error())}, ctx.Err()
	}
	if err == nil {
		return domain.AntivirusReport{Status: domain.AVStatusClean, Engine: e.Name(), EngineVersion: e.Version(), DatabaseVersion: e.DatabaseVersion(), SHA256: sha, ScanDurationMs: duration, ScanComplete: true, ScannedAt: &now}, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
			match := clamFindingPattern.FindStringSubmatch(strings.TrimSpace(line))
			if len(match) == 2 {
				threat := match[1]
				return domain.AntivirusReport{Status: domain.AVStatusInfected, ThreatName: &threat, Engine: e.Name(), EngineVersion: e.Version(), DatabaseVersion: e.DatabaseVersion(), SHA256: sha, ScanDurationMs: duration, ScanComplete: true, ScannedAt: &now}, nil
			}
		}
	}
	return e.errorReport(sha, now, started, fmt.Errorf("ClamAV scan failed: %s", strings.TrimSpace(string(output))))
}

func (e *CommandEngine) errorReport(sha, now string, started time.Time, err error) (domain.AntivirusReport, error) {
	message := err.Error()
	return domain.AntivirusReport{Status: domain.AVStatusError, Engine: e.Name(), EngineVersion: e.Version(), DatabaseVersion: e.DatabaseVersion(), SHA256: sha, ScanDurationMs: time.Since(started).Milliseconds(), ScanComplete: false, ScannedAt: &now, Error: &message}, err
}

func (e *CommandEngine) ScannerPath() string {
	name := "clamscan"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if path := findClamExecutable(e.runtimeDir, name); path != "" {
		return path
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(e.runtimeDir, name)
	}
	return filepath.Join(e.runtimeDir, "usr", "bin", name)
}

func (e *CommandEngine) FreshclamPath() string {
	name := "freshclam"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if path := findClamExecutable(e.runtimeDir, name); path != "" {
		return path
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(e.runtimeDir, name)
	}
	return filepath.Join(e.runtimeDir, "usr", "bin", name)
}

func (e *CommandEngine) Installed() bool {
	_, err := os.Stat(e.ScannerPath())
	return err == nil
}

func (e *CommandEngine) Environment() []string { return e.environment() }

func (e *CommandEngine) command(ctx context.Context, binary string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = e.environment()
	return cmd
}

func (e *CommandEngine) environment() []string {
	env := os.Environ()
	// The official packages are unpacked into a private directory, so their
	// compiled-in certificate path does not point to the bundled trust anchor.
	if cert := findClamCertificate(e.runtimeDir); cert != "" {
		value := "CVD_CERTS_DIR=" + filepath.Dir(cert)
		found := false
		for i, entry := range env {
			if strings.EqualFold(strings.SplitN(entry, "=", 2)[0], "CVD_CERTS_DIR") {
				env[i] = value
				found = true
			}
		}
		if !found {
			env = append(env, value)
		}
	}
	paths := []string{e.runtimeDir, filepath.Dir(e.FreshclamPath())}
	if e.binary != "" {
		paths = append(paths, filepath.Dir(e.binary))
	}
	if runtime.GOOS == "linux" {
		paths = append(paths, filepath.Join(e.runtimeDir, "usr", "lib", "x86_64-linux-gnu"), filepath.Join(e.runtimeDir, "usr", "lib"))
		paths = append(paths, packageSharedLibraryDirs(e.runtimeDir)...)
		for _, name := range []string{"LD_LIBRARY_PATH"} {
			for _, entry := range env {
				if strings.HasPrefix(entry, name+"=") && strings.TrimPrefix(entry, name+"=") != "" {
					paths = append(paths, strings.TrimPrefix(entry, name+"="))
				}
			}
		}
	}
	joined := strings.Join(paths, string(os.PathListSeparator))
	for i, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			env[i] = "PATH=" + joined + string(os.PathListSeparator) + strings.TrimPrefix(entry, "PATH=")
			break
		}
	}
	if runtime.GOOS == "linux" {
		for i, entry := range env {
			if strings.HasPrefix(entry, "LD_LIBRARY_PATH=") {
				env[i] = "LD_LIBRARY_PATH=" + joined
				return env
			}
		}
		env = append(env, "LD_LIBRARY_PATH="+joined)
	}
	return env
}

func findClamCertificate(root string) string {
	var found string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() && strings.EqualFold(entry.Name(), "clamav.crt") {
			if absolute, absErr := filepath.Abs(path); absErr == nil {
				found = absolute
				return filepath.SkipAll
			}
		}
		return nil
	})
	return found
}

func packageSharedLibraryDirs(root string) []string {
	seen := make(map[string]struct{})
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Type()&os.ModeSymlink == 0 && !entry.Type().IsRegular() {
			return nil
		}
		name := strings.ToLower(entry.Name())
		if !strings.Contains(name, ".so") {
			return nil
		}
		dir := filepath.Dir(path)
		if _, ok := seen[dir]; !ok {
			seen[dir] = struct{}{}
			dirs = append(dirs, dir)
		}
		return nil
	})
	return dirs
}

func findClamExecutable(root, name string) string {
	var found string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 && strings.EqualFold(entry.Name(), name) {
			info, statErr := entry.Info()
			if statErr == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0) {
				found = path
				return filepath.SkipAll
			}
		}
		return nil
	})
	return found
}

func hasClamDatabase(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.ToLower(entry.Name())
		if strings.HasSuffix(name, ".cvd") || strings.HasSuffix(name, ".cld") {
			return true
		}
	}
	return false
}
