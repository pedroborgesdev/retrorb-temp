package domain

// ProviderDefinition describes public presentation metadata for a registered provider.
type ProviderDefinition struct {
	ID      string                      `json:"id"`
	Label   string                      `json:"label"`
	Domain  string                      `json:"domain"`
	Palette string                      `json:"palette"`
	Texture string                      `json:"texture"`
	LogoURL string                      `json:"logo_url,omitempty"`
	Captcha *ProviderCaptchaRequirement `json:"captcha,omitempty"`
}

// ProviderCaptchaRequirement exposes only operational metadata, never credentials.
type ProviderCaptchaRequirement struct {
	Required bool   `json:"required"`
	Solver   string `json:"solver"`
	Type     string `json:"type"`
}

// ProvidersResponse is the top-level JSON response of GET /api/providers.
type ProvidersResponse struct {
	Providers   []ProviderDefinition `json:"providers"`
	ImportDir   string               `json:"import_dir,omitempty"`
	SourceFiles map[string]string    `json:"source_files,omitempty"`
}

// ProviderImportResponse is returned by POST /api/providers/import after activating a YAML manifest.
type ProviderImportResponse struct {
	Imported    ProviderDefinition   `json:"imported"`
	SourceFile  string               `json:"source_file"`
	Providers   []ProviderDefinition `json:"providers"`
	ImportDir   string               `json:"import_dir,omitempty"`
	SourceFiles map[string]string    `json:"source_files,omitempty"`
}
