package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func catalogFixturePath(t *testing.T) string {
	t.Helper()
	p := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("missing catalog file: %v", err)
	}
	return p
}

func TestProviderLint_ValidDirAndExampleManifest(t *testing.T) {
	catPath := catalogFixturePath(t)

	// 1. Default api/providers directory (all runtime providers are YAML manifests).
	var out, errBuf bytes.Buffer
	code := run([]string{"-dir", filepath.Join("..", "..", "providers"), "-catalog", catPath}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0 for ./providers, got %d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "5 manifest(s) validated") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
	for _, want := range []string{"romsfun", "romsgames", "romspure", "vimm", "wowroms"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("expected providerlint summary to include %q, got: %s", want, out.String())
		}
	}

	// 2. Normative example manifest passed directly as positional file argument
	out.Reset()
	errBuf.Reset()
	examplePath := filepath.Join("..", "..", "providers", "examples", "example-roms.yaml")
	code = run([]string{"-catalog", catPath, examplePath}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0 for example-roms.yaml, got %d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "example_roms") {
		t.Fatalf("expected summary to include example_roms, got: %s", out.String())
	}
}

func TestProviderLint_RejectsInvalidAndCollidingManifests(t *testing.T) {
	catPath := catalogFixturePath(t)
	exampleRaw, err := os.ReadFile(filepath.Join("..", "..", "providers", "examples", "example-roms.yaml"))
	if err != nil {
		t.Fatalf("read example: %v", err)
	}

	t.Run("unknown YAML field", func(t *testing.T) {
		dir := t.TempDir()
		bad := string(exampleRaw) + "\nunknown_top_key: true\n"
		if err := os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte(bad), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		var out, errBuf bytes.Buffer
		if code := run([]string{"-dir", dir, "-catalog", catPath}, &out, &errBuf); code == 0 {
			t.Fatalf("expected non-zero exit code for unknown field")
		}
	})

	t.Run("duplicate provider ID in directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "one.yaml"), exampleRaw, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "two.yaml"), exampleRaw, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		var out, errBuf bytes.Buffer
		if code := run([]string{"-dir", dir, "-catalog", catPath}, &out, &errBuf); code == 0 || !strings.Contains(errBuf.String(), "duplicate provider id") {
			t.Fatalf("expected duplicate provider id failure, got code=%d stderr=%s", code, errBuf.String())
		}
	})

	t.Run("unknown canonical console", func(t *testing.T) {
		dir := t.TempDir()
		badConsole := strings.Replace(string(exampleRaw), "canonical_name: Nintendo DS", "canonical_name: Nonexistent System", 1)
		if err := os.WriteFile(filepath.Join(dir, "bad-console.yaml"), []byte(badConsole), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		var out, errBuf bytes.Buffer
		if code := run([]string{"-dir", dir, "-catalog", catPath}, &out, &errBuf); code == 0 {
			t.Fatalf("expected non-zero exit code for unknown canonical console")
		}
	})
}

func TestProviderSchemaJSON_ValidAndStrict(t *testing.T) {
	schemaPath := filepath.Join("..", "..", "providers", "schema", "provider.schema.json")
	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid JSON schema: %v", err)
	}
	if ap, ok := doc["additionalProperties"].(bool); !ok || ap {
		t.Fatalf("root schema must set additionalProperties=false, got %v", doc["additionalProperties"])
	}
}
