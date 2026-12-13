package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

const (
	aiCacheTTL     = 365 * 24 * time.Hour
	maxAPIAttempts = 4
)

// AIService selects an injected generator. Local inference is an optional adapter;
// removing its registration leaves the API integration independent and intact.
type AIService struct {
	client         ports.AIClient
	local          ports.LocalDescriptionGenerator
	defaultHFToken string
	cache          ports.LocalCache
}

func NewAIService(client ports.AIClient, defaultHFToken string) *AIService {
	return &AIService{client: client, defaultHFToken: strings.TrimSpace(defaultHFToken)}
}
func (s *AIService) WithCache(c ports.LocalCache) *AIService { s.cache = c; return s }
func (s *AIService) WithLocalGenerator(g ports.LocalDescriptionGenerator) *AIService {
	s.local = g
	return s
}

func (s *AIService) DescribeGame(ctx context.Context, req domain.DescribeRequest) (domain.DescribeResponse, error) {
	if req.Title == nil || strings.TrimSpace(*req.Title) == "" {
		return domain.DescribeResponse{}, domain.BadRequest("Provide the game title to generate a description.")
	}
	if len(*req.Title) > 512 || (req.SourceDescription != nil && len(*req.SourceDescription) > 32000) {
		return domain.DescribeResponse{}, domain.BadRequest("Description input is too long.")
	}
	provider := strings.TrimSpace(req.Provider)
	if provider == "" {
		provider = "local"
	}
	if provider != "local" && provider != "api" {
		return domain.DescribeResponse{}, domain.BadRequest("Choose local or API inference.")
	}
	lang := domain.NormalizeDescriptionLanguage(req.Language)
	input := domain.DescriptionInput{GameID: req.GameID, Name: strings.TrimSpace(*req.Title), Language: lang, Metadata: req.Metadata}
	if req.Console != nil {
		input.Platform = strings.TrimSpace(*req.Console)
	}
	if req.SourceDescription != nil {
		input.Description = strings.TrimSpace(*req.SourceDescription)
	}
	meta, err := json.Marshal(input.Metadata)
	if err != nil || len(meta) > 8000 || len(input.GameID) > 2048 || len(input.Platform) > 256 {
		return domain.DescribeResponse{}, domain.BadRequest("Invalid description metadata.")
	}
	version := "hf-editor-v2"
	model := ""
	if req.Model != nil {
		model = strings.TrimSpace(*req.Model)
	}
	if provider == "local" {
		if s.local == nil {
			return domain.DescribeResponse{Model: "SmolLM2-360M-Instruct-Q4_K_M", Reason: "disabled"}, nil
		}
		version = s.local.Version()
		model = ""
	}
	raw, _ := json.Marshal(struct {
		Provider, Model, Version, Language string
		Input                              domain.DescriptionInput
	}{provider, model, version, lang, input})
	sum := sha256.Sum256(raw)
	cacheKey := "v2:" + hex.EncodeToString(sum[:])
	if s.cache != nil && !req.ForceRefresh {
		var cached domain.DescribeResponse
		if s.cache.GetJSON(ctx, "ai_desc", cacheKey, &cached) && cached.Available && cached.Description != nil {
			return cached, nil
		}
	}
	var resp domain.DescribeResponse
	if provider == "local" {
		resp, err = s.local.Generate(ctx, input, req.LocalOptions)
	} else {
		var bodyToken string
		if req.APIKey != nil {
			bodyToken = *req.APIKey
		}
		apiKey := ""
		for _, candidate := range []string{req.HeaderToken, bodyToken, s.defaultHFToken} {
			if key := strings.TrimSpace(candidate); key != "" {
				apiKey = key
				break
			}
		}
		if apiKey == "" {
			return domain.DescribeResponse{}, domain.BadRequest("Configure your Hugging Face key in Settings -> AI to generate descriptions.")
		}
		if s.client == nil {
			return domain.DescribeResponse{}, domain.ServiceUnavailable("API inference is unavailable.", nil)
		}
		source := input.Description
		if string(meta) != "{}" {
			source += "\n\nVerified metadata: " + string(meta)
		}
		localized, hasLocalized := s.client.(ports.LocalizedAIClient)
		for attempt := 0; attempt < maxAPIAttempts; attempt++ {
			if ctx.Err() != nil {
				return domain.DescribeResponse{}, ctx.Err()
			}
			if hasLocalized {
				resp, err = localized.GenerateDescriptionInLanguage(ctx, apiKey, req.Model, input.Name, req.Console, &source, lang)
			} else {
				resp, err = s.client.GenerateDescription(ctx, apiKey, req.Model, input.Name, req.Console, &source)
			}
			if err == nil {
				break
			}
			var appErr *domain.AppError
			if errors.As(err, &appErr) && appErr.Status >= 400 && appErr.Status < 500 {
				break
			}
		}
	}
	if err != nil {
		return resp, err
	}
	if s.cache != nil && resp.Available && resp.Description != nil {
		s.cache.SetJSON(ctx, "ai_desc", cacheKey, resp, aiCacheTTL)
		// Compatibility index for existing installed-library manifests. Generation
		// never reads these title-only entries: only the input/version hash is reused.
		s.cache.SetJSON(ctx, "ai_desc", aiCacheKey(nil, input.Name, req.Console), resp, aiCacheTTL)
	}
	return resp, nil
}

// aiCacheKey is retained only for the installed-library compatibility index.
func aiCacheKey(model *string, title string, console *string) string {
	m := ""
	if model != nil {
		m = strings.ToLower(strings.TrimSpace(*model))
	}
	c := ""
	if console != nil {
		c = strings.ToLower(strings.TrimSpace(*console))
	}
	return m + "|" + strings.ToLower(strings.TrimSpace(title)) + "|" + c
}
