package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"retromancy/api/internal/config"
	"retromancy/api/internal/infrastructure/catalog"
	"retromancy/api/internal/infrastructure/providers"
	"retromancy/api/internal/infrastructure/providers/declarative"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("providerlint", flag.ContinueOnError)
	fs.SetOutput(stderr)

	dir := fs.String("dir", "", "directory containing declarative provider .yaml/.yml manifests")
	catalogPath := fs.String("catalog", "", "path to consoles-definitive.json (defaults to project catalog)")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	files := fs.Args()
	if strings.TrimSpace(*dir) == "" && len(files) == 0 {
		defaultCfg := config.Load()
		*dir = defaultCfg.ProviderManifestDir
	}

	manifests, err := loadTargets(*dir, files)
	if err != nil {
		fmt.Fprintf(stderr, "providerlint: %v\n", err)
		return 1
	}

	seenIDs := make(map[string]string, len(manifests))
	for _, m := range manifests {
		if prev, dup := seenIDs[m.Provider.ID]; dup {
			fmt.Fprintf(stderr, "providerlint: %s: duplicate provider.id %q (already defined in %s)\n", m.SourceFile, m.Provider.ID, prev)
			return 1
		}
		seenIDs[m.Provider.ID] = m.SourceFile
	}

	set, err := declarative.BuildSet(manifests, nil)
	if err != nil {
		fmt.Fprintf(stderr, "providerlint: build error: %v\n", err)
		return 1
	}

	// Validate console mappings against canonical console catalog if present.
	resolvedCatalog := strings.TrimSpace(*catalogPath)
	if resolvedCatalog == "" {
		resolvedCatalog = config.Load().ConsoleCatalogPath
	}
	if len(set.ConsoleMappings) > 0 && resolvedCatalog != "" {
		reg := providers.NewRegistry(set.Providers...)
		repo := catalog.NewFileRepositoryForRegistry(resolvedCatalog, reg).WithProviderMappings(set.ConsoleMappings)
		if _, err := repo.Load(); err != nil {
			fmt.Fprintf(stderr, "providerlint: console catalog validation failed: %v\n", err)
			return 1
		}
	}

	fmt.Fprintf(stdout, "providerlint: OK (%d manifest(s) validated, offline)\n", len(manifests))
	for _, def := range set.Definitions {
		fmt.Fprintf(stdout, "  - %s (%s) [%s] palette=%s texture=%s\n", def.ID, def.Label, def.Domain, def.Palette, def.Texture)
	}
	return 0
}

func loadTargets(dir string, files []string) ([]declarative.Manifest, error) {
	var all []declarative.Manifest

	if strings.TrimSpace(dir) != "" {
		loaded, err := declarative.LoadDir(dir)
		if err != nil {
			return nil, err
		}
		all = append(all, loaded...)
	}

	for _, path := range files {
		m, err := loadSingleFile(path)
		if err != nil {
			return nil, err
		}
		all = append(all, m)
	}

	return all, nil
}

func loadSingleFile(path string) (declarative.Manifest, error) {
	base := filepath.Base(path)
	info, err := os.Lstat(path)
	if err != nil {
		return declarative.Manifest{}, fmt.Errorf("%s: %w", base, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return declarative.Manifest{}, fmt.Errorf("%s: symlinks are not allowed", base)
	}
	if !info.Mode().IsRegular() {
		return declarative.Manifest{}, fmt.Errorf("%s: must be a regular file", base)
	}
	f, err := os.Open(path)
	if err != nil {
		return declarative.Manifest{}, fmt.Errorf("%s: %w", base, err)
	}
	defer f.Close()

	m, err := declarative.DecodeManifest(f)
	if err != nil {
		return declarative.Manifest{}, fmt.Errorf("%s: %w", base, err)
	}
	m.SourceFile = base
	if err := declarative.Validate(m); err != nil {
		return declarative.Manifest{}, fmt.Errorf("%s: %w", base, err)
	}
	return m, nil
}
