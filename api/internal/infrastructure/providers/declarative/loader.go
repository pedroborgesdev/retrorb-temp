package declarative

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Loader reads, decodes, and validates declarative provider manifests from a directory atomically.
type Loader struct {
	Dir string
}

// Load reads all regular .yaml/.yml files directly inside l.Dir in lexicographical order.
// Subdirectories (such as examples/ or schema/) are skipped; symlinks, oversized files,
// invalid manifests, or duplicate provider IDs fail the entire load atomically.
func (l Loader) Load() ([]Manifest, error) {
	if strings.TrimSpace(l.Dir) == "" {
		return nil, &Error{
			Category: CategoryManifestValidation,
			Message:  "manifest directory is empty",
		}
	}

	entries, err := os.ReadDir(l.Dir)
	if err != nil {
		return nil, &Error{
			Category: CategoryManifestDecode,
			Message:  "failed to read manifest directory",
			Err:      err,
		}
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	var (
		manifests []Manifest
		loadErrs  []error
		seenIDs   = make(map[string]string)
	)

	for _, name := range names {
		fullPath := filepath.Join(l.Dir, name)
		info, err := os.Lstat(fullPath)
		if err != nil {
			loadErrs = append(loadErrs, &Error{
				Category: CategoryManifestDecode,
				File:     name,
				Message:  "failed to stat entry",
				Err:      err,
			})
			continue
		}

		// Skip subdirectories (e.g., examples/, schema/).
		if info.IsDir() {
			continue
		}

		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".yaml" && ext != ".yml" {
			// Non-YAML regular files (such as README.md) are ignored,
			// but symlinks with YAML extensions are explicitly rejected below.
			continue
		}

		if info.Mode()&os.ModeSymlink != 0 {
			loadErrs = append(loadErrs, &Error{
				Category: CategoryManifestValidation,
				File:     name,
				Message:  "symlinks are not allowed for provider manifests",
			})
			continue
		}

		if !info.Mode().IsRegular() {
			loadErrs = append(loadErrs, &Error{
				Category: CategoryManifestValidation,
				File:     name,
				Message:  "manifest must be a regular file",
			})
			continue
		}

		if info.Size() > MaxManifestBytes {
			loadErrs = append(loadErrs, &Error{
				Category: CategoryManifestValidation,
				File:     name,
				Message:  fmt.Sprintf("manifest exceeds maximum file size of %d bytes", MaxManifestBytes),
			})
			continue
		}

		if len(manifests) >= MaxManifests {
			loadErrs = append(loadErrs, &Error{
				Category: CategoryManifestValidation,
				File:     name,
				Message:  fmt.Sprintf("directory exceeds maximum of %d manifests", MaxManifests),
			})
			continue
		}

		manifest, err := loadSingleManifest(fullPath, name)
		if err != nil {
			loadErrs = append(loadErrs, err)
			continue
		}

		if prevFile, dup := seenIDs[manifest.Provider.ID]; dup {
			loadErrs = append(loadErrs, &Error{
				Category: CategoryManifestValidation,
				File:     name,
				Field:    "provider.id",
				Message:  fmt.Sprintf("duplicate provider id %q (already defined in %s)", manifest.Provider.ID, prevFile),
			})
			continue
		}
		seenIDs[manifest.Provider.ID] = name
		manifests = append(manifests, manifest)
	}

	if len(loadErrs) > 0 {
		return nil, errors.Join(loadErrs...)
	}

	return manifests, nil
}

// LoadDir is a convenience wrapper around Loader{Dir: dir}.Load().
func LoadDir(dir string) ([]Manifest, error) {
	return Loader{Dir: dir}.Load()
}

func loadSingleManifest(fullPath, fileName string) (Manifest, error) {
	f, err := os.Open(fullPath)
	if err != nil {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			File:     fileName,
			Message:  "failed to open manifest file",
			Err:      err,
		}
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			File:     fileName,
			Message:  "failed to stat open manifest file",
			Err:      err,
		}
	}
	if !stat.Mode().IsRegular() {
		return Manifest{}, &Error{
			Category: CategoryManifestValidation,
			File:     fileName,
			Message:  "manifest must be a regular file",
		}
	}

	data, err := io.ReadAll(io.LimitReader(f, MaxManifestBytes+1))
	if err != nil {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			File:     fileName,
			Message:  "failed to read manifest file",
			Err:      err,
		}
	}
	if len(data) > MaxManifestBytes {
		return Manifest{}, &Error{
			Category: CategoryManifestValidation,
			File:     fileName,
			Message:  fmt.Sprintf("manifest exceeds maximum file size of %d bytes", MaxManifestBytes),
		}
	}

	manifest, err := DecodeManifestBytes(data)
	if err != nil {
		var decErr *Error
		if errors.As(err, &decErr) {
			decErr.File = fileName
			return Manifest{}, decErr
		}
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			File:     fileName,
			Err:      err,
		}
	}

	manifest.SourceFile = fileName
	if err := Validate(manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}
