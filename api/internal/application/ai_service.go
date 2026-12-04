package application

import (
	"context"
	"strings"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

const aiCacheTTL = 30 * 24 * time.Hour

// AIService enforces input/token validation before delegating description generation.
type AIService struct {
	client         ports.AIClient
	defaultHFToken string
	cache          ports.LocalCache
}

// NewAIService constructs an AIService with an injected AIClient and fallback server token.
func NewAIService(client ports.AIClient, defaultHFToken string) *AIService {
	return &AIService{
		client:         client,
		defaultHFToken: strings.TrimSpace(defaultHFToken),
	}
}

// WithCache attaches a persistent LocalCache for caching generated AI game descriptions.
func (s *AIService) WithCache(localCache ports.LocalCache) *AIService {
	s.cache = localCache
	return s
}

// DescribeGame resolves token precedence (header > body > env) and generates a game description.
func (s *AIService) DescribeGame(ctx context.Context, req domain.DescribeRequest) (domain.DescribeResponse, error) {
	if req.Title == nil || strings.TrimSpace(*req.Title) == "" {
		return domain.DescribeResponse{}, domain.BadRequest("Informe o título do jogo para gerar a descrição.")
	}

	var bodyToken string
	if req.APIKey != nil {
		bodyToken = *req.APIKey
	}

	apiKey := ""
	for _, candidate := range []string{req.HeaderToken, bodyToken, s.defaultHFToken} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			apiKey = trimmed
			break
		}
	}

	cacheKey := aiCacheKey(req.Model, *req.Title, req.Console)
	fallbackKey := aiCacheKey(nil, *req.Title, req.Console)
	if s.cache != nil && !req.ForceRefresh {
		var cached domain.DescribeResponse
		if s.cache.GetJSON(ctx, "ai_desc", cacheKey, &cached) && cached.Available && cached.Description != nil {
			return cached, nil
		}
		if apiKey == "" && fallbackKey != cacheKey && s.cache.GetJSON(ctx, "ai_desc", fallbackKey, &cached) && cached.Available && cached.Description != nil {
			return cached, nil
		}
	}

	if apiKey == "" {
		return domain.DescribeResponse{}, domain.BadRequest("Configure sua chave do Hugging Face em Configurações → IA para gerar descrições.")
	}

	resp, err := s.client.GenerateDescription(ctx, apiKey, req.Model, *req.Title, req.Console, req.SourceDescription)
	if err != nil {
		return resp, err
	}
	if s.cache != nil && resp.Available && resp.Description != nil {
		s.cache.SetJSON(ctx, "ai_desc", cacheKey, resp, aiCacheTTL)
		if fallbackKey != cacheKey {
			s.cache.SetJSON(ctx, "ai_desc", fallbackKey, resp, aiCacheTTL)
		}
	}
	return resp, nil
}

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
