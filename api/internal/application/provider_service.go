package application

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/providers"
	"retrorb/api/internal/infrastructure/providers/declarative"
	"retrorb/api/internal/infrastructure/romcode"
	"retrorb/api/internal/ports"
)

var (
	_ ports.ProviderService = (*ProviderService)(nil)
	_ ports.ProviderManager = (*ProviderService)(nil)

	safeProviderIDRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)
)

// ProviderService exposes public provider discovery metadata and runtime YAML management.
type ProviderService struct {
	definitions ports.ProviderDefinitionRegistry
	logger      *slog.Logger

	mu          sync.Mutex
	manifestDir string
	registry    *providers.Registry
	defRegistry *providers.DefinitionRegistry
	catalogRepo *catalog.FileRepository
	onReload    func()
	sourceFiles map[string]string
	runtime     declarative.RuntimeOptions
}

// NewProviderService constructs a read-only ProviderService backed by a definition registry.
func NewProviderService(definitions ports.ProviderDefinitionRegistry) *ProviderService {
	return &ProviderService{definitions: definitions}
}

// WithLogger attaches a structured logger to record provider management events.
func (s *ProviderService) WithLogger(logger *slog.Logger) *ProviderService {
	s.logger = logger
	return s
}

// WithRuntime shares the same CAPTCHA queue with providers imported at runtime.
func (s *ProviderService) WithRuntime(runtime declarative.RuntimeOptions) *ProviderService {
	s.runtime = runtime
	return s
}

// WithManagement configures live YAML import, deletion, and directory reload against manifestDir.
func (s *ProviderService) WithManagement(
	manifestDir string,
	registry *providers.Registry,
	defRegistry *providers.DefinitionRegistry,
	catalogRepo *catalog.FileRepository,
	sourceFiles map[string]string,
	onReload func(),
) *ProviderService {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.manifestDir = strings.TrimSpace(manifestDir)
	s.registry = registry
	s.defRegistry = defRegistry
	s.catalogRepo = catalogRepo
	s.onReload = onReload
	if len(sourceFiles) > 0 {
		s.sourceFiles = maps.Clone(sourceFiles)
	}
	return s
}

// ListProviders returns all registered provider definitions in deterministic order.
func (s *ProviderService) ListProviders(_ context.Context) domain.ProvidersResponse {
	return s.snapshotResponse()
}

func (s *ProviderService) snapshotResponse() domain.ProvidersResponse {
	var defs []domain.ProviderDefinition
	if s.definitions != nil {
		defs = s.definitions.All()
	}
	if defs == nil {
		defs = []domain.ProviderDefinition{}
	}

	s.mu.Lock()
	dir := s.manifestDir
	filesCopy := maps.Clone(s.sourceFiles)
	s.mu.Unlock()

	return domain.ProvidersResponse{
		Providers:   defs,
		ImportDir:   dir,
		SourceFiles: filesCopy,
	}
}

// ImportProvider strictly validates rawYAML, writes it as <id>.yaml in manifestDir, and hot-reloads
// all registries and console overlays atomically (rolling back the written file on error).
func (s *ProviderService) ImportProvider(_ context.Context, _ string, rawYAML []byte) (domain.ProviderImportResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureMutableLocked(); err != nil {
		return domain.ProviderImportResponse{}, err
	}
	if len(rawYAML) == 0 {
		return domain.ProviderImportResponse{}, domain.BadRequest("Upload a non-empty .yaml file.")
	}
	if len(rawYAML) > declarative.MaxManifestBytes {
		return domain.ProviderImportResponse{}, domain.BadRequest(
			fmt.Sprintf("YAML file exceeds the %d-byte limit.", declarative.MaxManifestBytes),
		)
	}

	manifest, err := declarative.DecodeManifestBytes(rawYAML)
	if err != nil {
		return domain.ProviderImportResponse{}, domain.BadRequest(err.Error())
	}
	targetFile := manifest.Provider.ID + ".yaml"
	manifest.SourceFile = targetFile
	if err := declarative.Validate(manifest); err != nil {
		return domain.ProviderImportResponse{}, domain.BadRequest(err.Error())
	}

	if err := os.MkdirAll(s.manifestDir, 0o755); err != nil {
		return domain.ProviderImportResponse{}, domain.ServiceUnavailable("Could not access the import directory.", err)
	}

	targetPath := filepath.Join(s.manifestDir, targetFile)
	altYMLPath := filepath.Join(s.manifestDir, manifest.Provider.ID+".yml")

	// Backup previous file contents for clean rollback if directory reload/catalog validation fails.
	prevBytes, prevErr := os.ReadFile(targetPath)
	hadPrev := prevErr == nil
	altBytes, altErr := os.ReadFile(altYMLPath)
	hadAlt := altErr == nil

	if err := writeFileAtomic(targetPath, rawYAML); err != nil {
		return domain.ProviderImportResponse{}, domain.ServiceUnavailable("Could not save the .yaml file.", err)
	}
	if hadAlt && altYMLPath != targetPath {
		_ = os.Remove(altYMLPath)
	}

	if err := s.reloadLocked(); err != nil {
		if hadPrev {
			_ = writeFileAtomic(targetPath, prevBytes)
		} else {
			_ = os.Remove(targetPath)
		}
		if hadAlt {
			_ = writeFileAtomic(altYMLPath, altBytes)
		}
		if s.logger != nil {
			s.logger.Error("provider import failed on reload", "category", "providers", "provider", manifest.Provider.ID, "file", targetFile, "error", err)
		}
		return domain.ProviderImportResponse{}, err
	}

	resp := s.unlockedSnapshot()
	if s.logger != nil {
		s.logger.Info("provider imported and reloaded", "category", "providers", "provider", manifest.Provider.ID, "file", targetFile, "providers_count", len(resp.Providers))
	}
	var importedDef domain.ProviderDefinition
	for _, d := range resp.Providers {
		if d.ID == manifest.Provider.ID {
			importedDef = d
			break
		}
	}
	return domain.ProviderImportResponse{
		Imported:    importedDef,
		SourceFile:  targetFile,
		Providers:   resp.Providers,
		ImportDir:   resp.ImportDir,
		SourceFiles: resp.SourceFiles,
	}, nil
}

// DeleteProvider removes the YAML manifest for id from manifestDir and reloads registries atomically.
func (s *ProviderService) DeleteProvider(_ context.Context, id string) (domain.ProvidersResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureMutableLocked(); err != nil {
		return domain.ProvidersResponse{}, err
	}
	trimmed := strings.TrimSpace(id)
	if !safeProviderIDRe.MatchString(trimmed) {
		return domain.ProvidersResponse{}, domain.BadRequest("Invalid source identifier.")
	}

	manifests, err := declarative.LoadDir(s.manifestDir)
	if err != nil {
		return domain.ProvidersResponse{}, domain.ServiceUnavailable("Could not read the sources directory.", err)
	}

	var matchedFile string
	for _, m := range manifests {
		if m.Provider.ID == trimmed {
			matchedFile = m.SourceFile
			break
		}
	}
	if matchedFile == "" {
		return domain.ProvidersResponse{}, domain.NotFound("Source not found.")
	}

	targetPath := filepath.Join(s.manifestDir, filepath.Base(matchedFile))
	backup, readErr := os.ReadFile(targetPath)
	if err := os.Remove(targetPath); err != nil {
		return domain.ProvidersResponse{}, domain.ServiceUnavailable("Could not remove the source file.", err)
	}

	if err := s.reloadLocked(); err != nil {
		if readErr == nil {
			_ = writeFileAtomic(targetPath, backup)
		}
		if s.logger != nil {
			s.logger.Error("provider deletion rollback after reload error", "category", "providers", "provider", trimmed, "error", err)
		}
		return domain.ProvidersResponse{}, err
	}

	resp := s.unlockedSnapshot()
	if s.logger != nil {
		s.logger.Info("provider deleted", "category", "providers", "provider", trimmed, "file", matchedFile, "providers_count", len(resp.Providers))
	}
	return resp, nil
}

// ReloadProviders rescans manifestDir on disk and replaces all active providers/catalog mappings.
func (s *ProviderService) ReloadProviders(_ context.Context) (domain.ProvidersResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureMutableLocked(); err != nil {
		return domain.ProvidersResponse{}, err
	}
	if err := os.MkdirAll(s.manifestDir, 0o755); err != nil {
		return domain.ProvidersResponse{}, domain.ServiceUnavailable("Could not access the sources directory.", err)
	}
	if err := s.reloadLocked(); err != nil {
		if s.logger != nil {
			s.logger.Error("provider directory reload failed", "category", "providers", "dir", s.manifestDir, "error", err)
		}
		return domain.ProvidersResponse{}, err
	}
	resp := s.unlockedSnapshot()
	if s.logger != nil {
		s.logger.Info("providers directory reloaded", "category", "providers", "dir", s.manifestDir, "providers_count", len(resp.Providers))
	}
	return resp, nil
}

func (s *ProviderService) ensureMutableLocked() error {
	if s.manifestDir == "" || s.registry == nil || s.defRegistry == nil {
		return domain.ServiceUnavailable("Dynamic source management is unavailable in this mode.", nil)
	}
	return nil
}

func (s *ProviderService) unlockedSnapshot() domain.ProvidersResponse {
	var defs []domain.ProviderDefinition
	if s.definitions != nil {
		defs = s.definitions.All()
	}
	if defs == nil {
		defs = []domain.ProviderDefinition{}
	}
	return domain.ProvidersResponse{
		Providers:   defs,
		ImportDir:   s.manifestDir,
		SourceFiles: maps.Clone(s.sourceFiles),
	}
}

func (s *ProviderService) reloadLocked() error {
	manifests, err := declarative.LoadDir(s.manifestDir)
	if err != nil {
		return domain.BadRequest(fmt.Sprintf("Invalid manifests in sources directory: %v", err))
	}

	declSet, err := declarative.BuildSet(manifests, providers.DefaultClientFactory, s.runtime)
	if err != nil {
		return domain.BadRequest(fmt.Sprintf("Failed to compile YAML sources: %v", err))
	}

	// Validate console catalog overlay against a temporary clone before committing runtime mutations.
	if s.catalogRepo != nil {
		tempReg := providers.NewRegistry(declSet.Providers...)
		checkRepo := s.catalogRepo.WithProviderMappings(declSet.ConsoleMappings)
		checkRepo.UpdateRuntime(tempReg, declSet.ConsoleMappings)
		if _, err := checkRepo.Load(); err != nil {
			return domain.BadRequest(fmt.Sprintf("Invalid console mapping: %v", err))
		}
	}

	s.registry.Replace(declSet.Providers...)
	if err := s.defRegistry.Replace(s.registry, declSet.Definitions...); err != nil {
		return domain.ServiceUnavailable("Failed to update definitions registry.", err)
	}
	if s.catalogRepo != nil {
		s.catalogRepo.UpdateRuntime(s.registry, declSet.ConsoleMappings)
	}
	for _, prov := range s.registry.All() {
		if specProv, ok := prov.(ports.RomCodeSpecProvider); ok {
			host, pathPrefix, pathSuffix := specProv.RomCodeSpec()
			romcode.RegisterProviderSpec(prov.ID(), host, prov.Domain(), pathPrefix, pathSuffix)
		}
	}
	s.sourceFiles = maps.Clone(declSet.SourceFiles)
	if s.onReload != nil {
		s.onReload()
	}
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".import-*.yaml.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
