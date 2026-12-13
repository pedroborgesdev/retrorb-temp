package domain

import "strings"

// DescribeRequest carries inputs to generate an editorial Markdown description.
type DescribeRequest struct {
	Provider          string              `json:"provider,omitempty"`
	GameID            string              `json:"game_id,omitempty"`
	Language          string              `json:"language,omitempty"`
	Metadata          DescriptionMetadata `json:"metadata,omitempty"`
	LocalOptions      LocalAIOptions      `json:"local_options,omitempty"`
	HeaderToken       string              `json:"-"`
	APIKey            *string             `json:"api_key"`
	Model             *string             `json:"model"`
	Title             *string             `json:"title"`
	Console           *string             `json:"console"`
	SourceDescription *string             `json:"source_description"`
	ForceRefresh      bool                `json:"force_refresh,omitempty"`
}

// DescribeResponse matches the frontend aiDescriptionResponseSchema discriminated union.
type DescribeResponse struct {
	Available   bool    `json:"available"`
	Description *string `json:"description"`
	Model       string  `json:"model"`
	Reason      string  `json:"reason,omitempty"`
}

// DescriptionMetadata contains source-backed facts; absent fields stay out of the prompt.
type DescriptionMetadata struct {
	Genres      []string `json:"genres,omitempty"`
	Developer   string   `json:"developer,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	ReleaseDate string   `json:"release_date,omitempty"`
	Players     *int     `json:"players,omitempty"`
	Cooperative *bool    `json:"cooperative,omitempty"`
	Features    []string `json:"features,omitempty"`
}

type DescriptionInput struct {
	GameID      string              `json:"game_id"`
	Name        string              `json:"name"`
	Platform    string              `json:"platform,omitempty"`
	Language    string              `json:"language,omitempty"`
	Description string              `json:"description,omitempty"`
	Metadata    DescriptionMetadata `json:"metadata"`
}

// NormalizeDescriptionLanguage maps supported UI language tags to canonical codes, defaulting to English.
func NormalizeDescriptionLanguage(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case norm == "pt" || norm == "pt-br" || norm == "pt_br" || strings.HasPrefix(norm, "pt-"):
		return "pt-BR"
	case norm == "es" || strings.HasPrefix(norm, "es-") || strings.HasPrefix(norm, "es_"):
		return "es"
	case norm == "de" || strings.HasPrefix(norm, "de-") || strings.HasPrefix(norm, "de_"):
		return "de"
	default:
		return "en"
	}
}

type LocalAIOptions struct {
	Threads          int   `json:"threads"`
	IdleSeconds      int   `json:"idle_seconds"`
	PauseWhileGaming *bool `json:"pause_while_gaming,omitempty"`
}

type LocalAIHardware struct {
	OS                   string `json:"os"`
	Arch                 string `json:"arch"`
	CPUs                 int    `json:"cpus"`
	AVX2                 bool   `json:"avx2"`
	TotalMemoryBytes     uint64 `json:"total_memory_bytes"`
	AvailableMemoryBytes uint64 `json:"available_memory_bytes"`
	Compatible           bool   `json:"compatible"`
	Reason               string `json:"reason,omitempty"`
}

type LocalAIStatus struct {
	Installed      bool            `json:"installed"`
	Installing     bool            `json:"installing"`
	Running        bool            `json:"running"`
	Paused         bool            `json:"paused"`
	Progress       int             `json:"progress"`
	Stage          string          `json:"stage"`
	Error          string          `json:"error,omitempty"`
	Model          string          `json:"model"`
	ModelBytes     int64           `json:"model_bytes"`
	RuntimeVersion string          `json:"runtime_version"`
	Hardware       LocalAIHardware `json:"hardware"`
}
