package domain

type ProviderDefinition struct {
	ID      string                      `json:"id"`
	Label   string                      `json:"label"`
	Domain  string                      `json:"domain"`
	Palette string                      `json:"palette"`
	Texture string                      `json:"texture"`
	LogoURL string                      `json:"logo_url,omitempty"`
	Captcha *ProviderCaptchaRequirement `json:"captcha,omitempty"`
}

type ProviderCaptchaRequirement struct {
	Required bool   `json:"required"`
	Solver   string `json:"solver"`
	Type     string `json:"type"`
}

type ProvidersResponse struct {
	Providers   []ProviderDefinition `json:"providers"`
	ImportDir   string               `json:"import_dir,omitempty"`
	SourceFiles map[string]string    `json:"source_files,omitempty"`
}

type ProviderImportResponse struct {
	Imported    ProviderDefinition   `json:"imported"`
	SourceFile  string               `json:"source_file"`
	Providers   []ProviderDefinition `json:"providers"`
	ImportDir   string               `json:"import_dir,omitempty"`
	SourceFiles map[string]string    `json:"source_files,omitempty"`
}
