package application

import (
	"context"
	"testing"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/cache"
)

type localDescriptionStub struct {
	calls   int
	version string
	last    domain.DescriptionInput
}

func (s *localDescriptionStub) Version() string { return s.version }
func (s *localDescriptionStub) Generate(_ context.Context, in domain.DescriptionInput, _ domain.LocalAIOptions) (domain.DescribeResponse, error) {
	s.calls++
	s.last = in
	text := "## Overview\nA description based on supplied game information."
	return domain.DescribeResponse{Available: true, Description: &text, Model: "SmolLM2-360M-Instruct-Q4_K_M"}, nil
}

func TestAILocalDefaultAndExactCacheIdentity(t *testing.T) {
	c, err := cache.Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	local := &localDescriptionStub{version: "model/prompt-v1"}
	remoteCalls := 0
	remote := fakeAIClient{fn: func(context.Context, string, *string, string, *string, *string) (domain.DescribeResponse, error) {
		remoteCalls++
		text := "API output"
		return domain.DescribeResponse{Available: true, Description: &text, Model: "api/model"}, nil
	}}
	svc := NewAIService(remote, "server-key").WithLocalGenerator(local).WithCache(c)
	title, platform, source := "Game", "Platform", "Source description"
	req := domain.DescribeRequest{Title: &title, Console: &platform, SourceDescription: &source, HeaderToken: "header-key", Metadata: domain.DescriptionMetadata{Genres: []string{"Racing"}}}
	for range 2 {
		resp, err := svc.DescribeGame(context.Background(), req)
		if err != nil || !resp.Available {
			t.Fatalf("local default failed: %+v %v", resp, err)
		}
	}
	if local.calls != 1 || remoteCalls != 0 || len(local.last.Metadata.Genres) != 1 {
		t.Fatal("local selection or cache failed")
	}
	req.ForceRefresh = true
	svc.DescribeGame(context.Background(), req)
	req.ForceRefresh = false
	if local.calls != 2 {
		t.Fatal("regeneration did not bypass cache")
	}
	newSource := "Updated source description"
	req.SourceDescription = &newSource
	svc.DescribeGame(context.Background(), req)
	if local.calls != 3 {
		t.Fatal("source change reused old description")
	}
	req.Metadata.Developer = "Verified studio"
	svc.DescribeGame(context.Background(), req)
	if local.calls != 4 {
		t.Fatal("metadata change reused old description")
	}
	local.version = "model/prompt-v2"
	svc.DescribeGame(context.Background(), req)
	if local.calls != 5 {
		t.Fatal("version change reused old description")
	}
	req.Provider = "api"
	resp, err := svc.DescribeGame(context.Background(), req)
	if err != nil || !resp.Available || remoteCalls != 1 || local.calls != 5 {
		t.Fatalf("API selection failed: %+v %v", resp, err)
	}
	req.Provider = "invalid"
	if _, err := svc.DescribeGame(context.Background(), req); err == nil {
		t.Fatal("unknown engine accepted")
	}
}

type localizedRetryAIClient struct {
	attempts int
	lastLang string
}

func (f *localizedRetryAIClient) GenerateDescription(_ context.Context, _ string, _ *string, _ string, _ *string, _ *string) (domain.DescribeResponse, error) {
	return domain.DescribeResponse{}, domain.BadGateway("unexpected non-localized call", nil)
}

func (f *localizedRetryAIClient) GenerateDescriptionInLanguage(_ context.Context, _ string, _ *string, _ string, _ *string, _ *string, language string) (domain.DescribeResponse, error) {
	f.attempts++
	f.lastLang = language
	if f.attempts < 4 {
		return domain.DescribeResponse{}, domain.BadGateway("temporary upstream glitch", nil)
	}
	text := "### Visão Geral\n\nDescrição em português."
	return domain.DescribeResponse{Available: true, Description: &text, Model: "api/model"}, nil
}

func TestAILanguageCacheAndAPIRetriesThreeTimes(t *testing.T) {
	c, err := cache.Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	local := &localDescriptionStub{version: "model/prompt-v5"}
	apiClient := &localizedRetryAIClient{}
	svc := NewAIService(apiClient, "server-key").WithLocalGenerator(local).WithCache(c)

	title := "Pokémon LeafGreen"
	src := "Explore Kanto."
	svc.DescribeGame(context.Background(), domain.DescribeRequest{Title: &title, SourceDescription: &src, Language: "en"})
	svc.DescribeGame(context.Background(), domain.DescribeRequest{Title: &title, SourceDescription: &src, Language: "pt-BR"})
	if local.calls != 2 || local.last.Language != "pt-BR" {
		t.Fatalf("expected distinct cached calls by language, got calls=%d lang=%q", local.calls, local.last.Language)
	}

	resp, err := svc.DescribeGame(context.Background(), domain.DescribeRequest{
		Provider:          "api",
		Title:             &title,
		SourceDescription: &src,
		Language:          "pt-BR",
	})
	if err != nil || !resp.Available || apiClient.attempts != 4 || apiClient.lastLang != "pt-BR" {
		t.Fatalf("expected 3 retries (4 total attempts) in pt-BR, got err=%v attempts=%d lang=%q", err, apiClient.attempts, apiClient.lastLang)
	}
}

func TestAILocalDoesNotSendDataToAPIWhenAdapterRemoved(t *testing.T) {
	title := "Game"
	svc := NewAIService(nil, "configured-server-key")
	r, err := svc.DescribeGame(context.Background(), domain.DescribeRequest{Title: &title})
	if err != nil || r.Available || r.Reason != "disabled" {
		t.Fatalf("unexpected fallback: %+v %v", r, err)
	}
}
