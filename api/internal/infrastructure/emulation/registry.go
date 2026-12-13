package emulation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
)

const registrySchemaVersion = 1

// RegistryFile mirrors the persisted state stored at emulators/retroarch/registry.json.
type RegistryFile struct {
	SchemaVersion       int                         `json:"schema_version"`
	PreferredRuntimeKey string                      `json:"preferred_runtime_key,omitempty"`
	PreferredCoreKeys   map[string]string           `json:"preferred_core_keys,omitempty"`
	Runtimes            []domain.RuntimeVersionInfo `json:"runtimes,omitempty"`
	Cores               []domain.CoreVersionInfo    `json:"cores,omitempty"`
	RemoteRuntimes      []domain.RuntimeVersionInfo `json:"remote_runtimes,omitempty"`
	RemoteCores         []domain.CoreVersionInfo    `json:"remote_cores,omitempty"`
	AssetsUpdatedAt     string                      `json:"assets_updated_at,omitempty"`
	CoreInfoUpdatedAt   string                      `json:"core_info_updated_at,omitempty"`
	AutoconfigUpdatedAt string                      `json:"autoconfig_updated_at,omitempty"`
	BundleUpdatedAt     map[string]string           `json:"bundle_updated_at,omitempty"`
	LastUpdateCheckAt   string                      `json:"last_update_check_at,omitempty"`
	Preferences         domain.RetroArchPreferences `json:"preferences"`
}

// RegistryStore safely persists RetroArch runtime/core metadata inside emulators/retroarch/registry.json.
type RegistryStore struct {
	rootDir      string
	registryPath string
	mu           sync.Mutex
	data         RegistryFile
}

// NewRegistryStore initializes directory structure under <emulatorsDir>/retroarch and loads registry.json.
func NewRegistryStore(emulatorsDir string) (*RegistryStore, error) {
	root := filepath.Join(strings.TrimSpace(emulatorsDir), "retroarch")
	for _, sub := range []string{"runtimes", "cores", "firmware", "assets", "core-info", "autoconfig", "tmp", "preserved-saves"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create retroarch directory %s: %w", sub, err)
		}
	}

	s := &RegistryStore{
		rootDir:      root,
		registryPath: filepath.Join(root, "registry.json"),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *RegistryStore) RootDir() string        { return s.rootDir }
func (s *RegistryStore) RuntimesDir() string    { return filepath.Join(s.rootDir, "runtimes") }
func (s *RegistryStore) CoresDir() string       { return filepath.Join(s.rootDir, "cores") }
func (s *RegistryStore) FirmwareDir() string    { return filepath.Join(s.rootDir, "firmware") }
func (s *RegistryStore) AssetsDir() string      { return filepath.Join(s.rootDir, "assets") }
func (s *RegistryStore) CoreInfoDir() string    { return filepath.Join(s.rootDir, "core-info") }
func (s *RegistryStore) AutoconfigDir() string  { return filepath.Join(s.rootDir, "autoconfig") }
func (s *RegistryStore) ShadersDir() string     { return filepath.Join(s.rootDir, "shaders") }
func (s *RegistryStore) OverlaysDir() string    { return filepath.Join(s.rootDir, "overlays") }
func (s *RegistryStore) DatabaseDir() string    { return filepath.Join(s.rootDir, "database", "rdb") }
func (s *RegistryStore) CheatsDir() string      { return filepath.Join(s.rootDir, "cheats") }
func (s *RegistryStore) TempDir() string        { return filepath.Join(s.rootDir, "tmp") }
func (s *RegistryStore) PreservedDir() string   { return filepath.Join(s.rootDir, "preserved-saves") }

func defaultRegistry() RegistryFile {
	return RegistryFile{
		SchemaVersion:     registrySchemaVersion,
		PreferredCoreKeys: make(map[string]string),
		BundleUpdatedAt:   make(map[string]string),
		Preferences: domain.RetroArchPreferences{
			Fullscreen:       true,
			AutosaveInterval: 10,
		},
	}
}

func (s *RegistryStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.registryPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.data = defaultRegistry()
			return nil
		}
		return fmt.Errorf("read registry.json: %w", err)
	}
	var reg RegistryFile
	if err := json.Unmarshal(raw, &reg); err != nil {
		// Corrupted registry should not brick startup; start clean with empty defaults.
		s.data = defaultRegistry()
		return nil
	}
	if reg.SchemaVersion == 0 {
		reg.SchemaVersion = registrySchemaVersion
	}
	if reg.PreferredCoreKeys == nil {
		reg.PreferredCoreKeys = make(map[string]string)
	}
	if reg.BundleUpdatedAt == nil {
		reg.BundleUpdatedAt = make(map[string]string)
	}
	if reg.Preferences.AutosaveInterval <= 0 {
		reg.Preferences.AutosaveInterval = 10
	}
	s.data = reg
	return nil
}

func (s *RegistryStore) Snapshot() RegistryFile {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := s.data
	out.PreferredCoreKeys = make(map[string]string, len(s.data.PreferredCoreKeys))
	for k, v := range s.data.PreferredCoreKeys {
		out.PreferredCoreKeys[k] = v
	}
	out.BundleUpdatedAt = make(map[string]string, len(s.data.BundleUpdatedAt))
	for k, v := range s.data.BundleUpdatedAt {
		out.BundleUpdatedAt[k] = v
	}
	out.Runtimes = append([]domain.RuntimeVersionInfo(nil), s.data.Runtimes...)
	out.Cores = append([]domain.CoreVersionInfo(nil), s.data.Cores...)
	out.RemoteRuntimes = append([]domain.RuntimeVersionInfo(nil), s.data.RemoteRuntimes...)
	out.RemoteCores = append([]domain.CoreVersionInfo(nil), s.data.RemoteCores...)
	return out
}

func (s *RegistryStore) Update(fn func(reg *RegistryFile) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	copyData := s.data
	copyData.PreferredCoreKeys = make(map[string]string, len(s.data.PreferredCoreKeys))
	for k, v := range s.data.PreferredCoreKeys {
		copyData.PreferredCoreKeys[k] = v
	}
	copyData.BundleUpdatedAt = make(map[string]string, len(s.data.BundleUpdatedAt))
	for k, v := range s.data.BundleUpdatedAt {
		copyData.BundleUpdatedAt[k] = v
	}
	copyData.Runtimes = append([]domain.RuntimeVersionInfo(nil), s.data.Runtimes...)
	copyData.Cores = append([]domain.CoreVersionInfo(nil), s.data.Cores...)
	copyData.RemoteRuntimes = append([]domain.RuntimeVersionInfo(nil), s.data.RemoteRuntimes...)
	copyData.RemoteCores = append([]domain.CoreVersionInfo(nil), s.data.RemoteCores...)

	if fn != nil {
		if err := fn(&copyData); err != nil {
			return err
		}
	}
	copyData.SchemaVersion = registrySchemaVersion
	if err := s.writeAtomic(copyData); err != nil {
		return err
	}
	s.data = copyData
	return nil
}

func (s *RegistryStore) writeAtomic(reg RegistryFile) error {
	raw, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal registry.json: %w", err)
	}
	tmp, err := os.CreateTemp(s.rootDir, ".registry-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp registry file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp registry file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, s.registryPath); err != nil {
		cleanup()
		return fmt.Errorf("commit registry.json: %w", err)
	}
	return nil
}

// RecordRuntime adds or updates an installed RetroArch runtime entry without removing older versions.
func (s *RegistryStore) RecordRuntime(rt domain.RuntimeVersionInfo, setPreferred bool) error {
	rt.Installed = true
	if rt.InstalledAt == "" {
		rt.InstalledAt = time.Now().UTC().Format(time.RFC3339)
	}
	return s.Update(func(reg *RegistryFile) error {
		replaced := false
		for i := range reg.Runtimes {
			existing := reg.Runtimes[i]
			if existing.OS == rt.OS && existing.Arch == rt.Arch &&
				(existing.InstallKey == rt.InstallKey || (rt.SHA256 != "" && existing.SHA256 == rt.SHA256)) {
				rt.Preferred = existing.Preferred || setPreferred
				reg.Runtimes[i] = rt
				replaced = true
				break
			}
		}
		if !replaced {
			reg.Runtimes = append(reg.Runtimes, rt)
		}
		if setPreferred || reg.PreferredRuntimeKey == "" {
			reg.PreferredRuntimeKey = rt.InstallKey
		}
		for i := range reg.Runtimes {
			reg.Runtimes[i].Preferred = reg.Runtimes[i].InstallKey == reg.PreferredRuntimeKey && reg.Runtimes[i].OS == rt.OS && reg.Runtimes[i].Arch == rt.Arch
		}
		sort.Slice(reg.Runtimes, func(i, j int) bool {
			return reg.Runtimes[i].InstalledAt > reg.Runtimes[j].InstalledAt
		})
		return nil
	})
}

// RecordCore adds or updates an installed core version, preserving distinct builds with different SHA-256 hashes.
func (s *RegistryStore) RecordCore(core domain.CoreVersionInfo, setPreferred bool) error {
	core.Installed = true
	if core.InstalledAt == "" {
		core.InstalledAt = time.Now().UTC().Format(time.RFC3339)
	}
	return s.Update(func(reg *RegistryFile) error {
		replaced := false
		for i := range reg.Cores {
			existing := reg.Cores[i]
			if existing.CoreID == core.CoreID && existing.OS == core.OS && existing.Arch == core.Arch &&
				(existing.InstallKey == core.InstallKey || (core.SHA256 != "" && existing.SHA256 == core.SHA256)) {
				core.Preferred = existing.Preferred || setPreferred
				reg.Cores[i] = core
				replaced = true
				break
			}
		}
		if !replaced {
			reg.Cores = append(reg.Cores, core)
		}
		if setPreferred || reg.PreferredCoreKeys[core.CoreID] == "" {
			reg.PreferredCoreKeys[core.CoreID] = core.InstallKey
		}
		prefKey := reg.PreferredCoreKeys[core.CoreID]
		for i := range reg.Cores {
			if reg.Cores[i].CoreID == core.CoreID && reg.Cores[i].OS == core.OS && reg.Cores[i].Arch == core.Arch {
				reg.Cores[i].Preferred = reg.Cores[i].InstallKey == prefKey
			}
		}
		sort.Slice(reg.Cores, func(i, j int) bool {
			return reg.Cores[i].InstalledAt > reg.Cores[j].InstalledAt
		})
		return nil
	})
}

// dirDiskUsage recursively sums regular file sizes under rootDir.
func dirDiskUsage(rootDir string) int64 {
	var total int64
	_ = filepath.WalkDir(rootDir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
