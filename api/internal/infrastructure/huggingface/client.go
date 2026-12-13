package huggingface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

const (
	// DefaultModel is the default Hugging Face model used for AI game descriptions.
	DefaultModel = "openai/gpt-oss-120b"
	// ChatCompletionsURL is the OpenAI-compatible Hugging Face Inference Router endpoint.
	ChatCompletionsURL = "https://router.huggingface.co/v1/chat/completions"
	// RequestTimeout is the upstream inference timeout matching the backend SLA.
	RequestTimeout = 60 * time.Second
	// MaxTokens provides room for reasoning models before completing Markdown output.
	MaxTokens = 4096
)

var (
	modelIDPattern     = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+(?::[A-Za-z0-9._-]+)?$`)
	thinkBlockPattern  = regexp.MustCompile(`(?is)<think>.*?</think>`)
	unclosedThinkRe    = regexp.MustCompile(`(?is)<think>.*$`)
	sentinelLeadingRe  = regexp.MustCompile("^[" + "\\s`\"'*_" + "]+")
	sentinelTrailingRe = regexp.MustCompile("[" + "\\s`\"'*_.!" + "]+$")
)

// ChatMessage is an OpenAI-compatible chat message payload.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Client implements ports.AIClient using Hugging Face Inference Router.
type Client struct {
	httpClient ports.HTTPDoer
	endpoint   string
}

// NewClient constructs a Hugging Face AI client. If httpClient is nil, a safe client
// with RequestTimeout and disabled redirects is created.
func NewClient(httpClient ports.HTTPDoer) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: RequestTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Client{
		httpClient: httpClient,
		endpoint:   ChatCompletionsURL,
	}
}

// NormalizeModel validates and normalizes the requested Hugging Face model ID.
func NormalizeModel(value *string) (string, error) {
	if value == nil {
		return DefaultModel, nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return DefaultModel, nil
	}
	if len(trimmed) > 160 || !modelIDPattern.MatchString(trimmed) {
		return "", domain.BadRequest("Invalid Hugging Face model. Use the organization/model format.")
	}
	return trimmed, nil
}

// BuildGameDescriptionMessages constructs the 3-stage anti-hallucination prompt in English.
func BuildGameDescriptionMessages(title string, console *string, sourceDescription *string) []ChatMessage {
	return BuildGameDescriptionMessagesForLanguage(title, console, sourceDescription, "en")
}

// BuildGameDescriptionMessagesForLanguage constructs the 3-stage anti-hallucination prompt in the requested UI language.
func BuildGameDescriptionMessagesForLanguage(title string, console *string, sourceDescription *string, language string) []ChatMessage {
	langName := "English"
	headings := "`### Overview`, `### Gameplay`, or `### Highlights`"
	switch domain.NormalizeDescriptionLanguage(language) {
	case "pt-BR":
		langName = "Brazilian Portuguese (Português do Brasil)"
		headings = "`### Visão Geral`, `### Jogabilidade`, or `### Destaques`"
	case "es":
		langName = "Spanish (Español)"
		headings = "`### Resumen`, `### Jugabilidad`, or `### Destacados`"
	case "de":
		langName = "German (Deutsch)"
		headings = "`### Überblick`, `### Gameplay`, or `### Highlights`"
	}

	systemPrompt := strings.Join([]string{
		"You are an editor specialized in retro game preservation and cataloging.",
		fmt.Sprintf("Your task is to write an engaging, clear, and accurate editorial description ENTIRELY in %s.", langName),
		"",
		"STAGE 1 — SILENT VALIDATION OF SOURCE CONTEXT:",
		"- The user may provide an optional description coming from the original catalog source (possibly in another language).",
		"- Before writing, internally evaluate whether that source text truly belongs to the stated game and platform.",
		"- If it aligns with the title and platform, use and naturally translate its facts as reliable context.",
		"- If it does NOT match (e.g., refers to another game, another franchise, generic site copy, or unrelated text), " +
			"IGNORE IT COMPLETELY and NEVER mention, imply, or remark in your response that the source description was wrong, " +
			"mismatched, or discarded.",
		"",
		"STAGE 2 — RELIABILITY GATE (THE `false` RULE):",
		"- NEVER invent plot details, characters, dates, developers, publishers, mechanics, or game modes.",
		"- If the game is unknown/obscure to you AND there is no valid source context matching the title " +
			"(meaning you cannot reach a reliable conclusion about what the game is), reply EXCLUSIVELY with " +
			"`false` (the exact lowercase word false, with no quotes, punctuation, Markdown, or extra text).",
		"",
		"STAGE 3 — DESCRIPTION FORMAT (MARKDOWN WHEN RELIABLE DATA EXISTS):",
		fmt.Sprintf("- Write headings and all prose in %s; focus on premise, gameplay, style/genre, and highlights of this title on this platform.", langName),
		"- Do NOT list or repeat spec-sheet fields (do not write headings or labels like `Title:`, `Console:`, `Publisher:`, " +
			"`Release:`, `Regions:`, `Catalog Source:` or region lists).",
		"- Reply ONLY in clean, valid Markdown (no raw HTML and no fenced code blocks).",
		"- Do not start with a `#` heading repeating the game's name.",
		fmt.Sprintf("- Use short `###` subheadings (for example, %s), concise paragraphs, and `- **Topic**: detail` bullet lists when helpful.", headings),
		"- Keep the text concise (roughly 140 to 260 words).",
	}, "\n")

	cleanTitle := strings.TrimSpace(title)
	cleanConsole := ""
	if console != nil {
		cleanConsole = strings.TrimSpace(*console)
	}

	var userParts []string
	if cleanConsole != "" {
		userParts = append(userParts, fmt.Sprintf(`Game: "%s" | Platform: %s.`, cleanTitle, cleanConsole))
	} else {
		userParts = append(userParts, fmt.Sprintf(`Game: "%s".`, cleanTitle))
	}

	if sourceDescription != nil && strings.TrimSpace(*sourceDescription) != "" {
		excerpt := truncateRunes(strings.TrimSpace(*sourceDescription), 3000)
		userParts = append(userParts,
			"Optional source description (use only if it matches the game above; if it does not match, "+
				"silently ignore without mentioning it):\n"+excerpt)
	}

	return []ChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: strings.Join(userParts, "\n\n")},
	}
}

// GenerateDescription requests a Markdown description (or inconclusive sentinel) from Hugging Face in English.
func (c *Client) GenerateDescription(
	ctx context.Context,
	apiKey string,
	model *string,
	title string,
	console *string,
	sourceDescription *string,
) (domain.DescribeResponse, error) {
	return c.GenerateDescriptionInLanguage(ctx, apiKey, model, title, console, sourceDescription, "en")
}

// GenerateDescriptionInLanguage requests a Markdown description (or inconclusive sentinel) from Hugging Face in the given UI language.
func (c *Client) GenerateDescriptionInLanguage(
	ctx context.Context,
	apiKey string,
	model *string,
	title string,
	console *string,
	sourceDescription *string,
	language string,
) (domain.DescribeResponse, error) {
	token := strings.TrimSpace(apiKey)
	if token == "" {
		return domain.DescribeResponse{}, domain.BadRequest("Configure your Hugging Face key in Settings -> AI to generate descriptions.")
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 32 || token[i] == 127 {
			return domain.DescribeResponse{}, domain.BadRequest("Invalid Hugging Face key.")
		}
	}

	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" || utf8.RuneCountInString(cleanTitle) > 300 {
		return domain.DescribeResponse{}, domain.BadRequest("Provide a valid title to generate a description.")
	}

	resolvedModel, err := NormalizeModel(model)
	if err != nil {
		return domain.DescribeResponse{}, err
	}

	reqBody := map[string]any{
		"model":       resolvedModel,
		"messages":    BuildGameDescriptionMessagesForLanguage(cleanTitle, console, sourceDescription, language),
		"temperature": 0.3,
		"max_tokens":  MaxTokens,
	}
	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return domain.DescribeResponse{}, domain.BadGateway("Could not prepare the Hugging Face request.", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.endpoint, bytes.NewReader(encoded))
	if err != nil {
		return domain.DescribeResponse{}, domain.BadGateway("Could not connect to Hugging Face.", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if isTimeoutErr(err) {
			return domain.DescribeResponse{}, domain.GatewayTimeout("The Hugging Face model took too long to respond. Please try again.", err)
		}
		return domain.DescribeResponse{}, domain.BadGateway("Could not connect to Hugging Face.", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return domain.DescribeResponse{}, domain.NewAppError(resp.StatusCode, "Invalid Hugging Face key or missing inference permission.", nil)
	}
	if resp.StatusCode == http.StatusPaymentRequired {
		return domain.DescribeResponse{}, domain.NewAppError(http.StatusPaymentRequired, "Hugging Face inference credits or quota exhausted.", nil)
	}
	if resp.StatusCode == http.StatusNotFound {
		return domain.DescribeResponse{}, domain.NotFound("Model not found or unavailable on the inference provider.")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return domain.DescribeResponse{}, domain.NewAppError(http.StatusTooManyRequests, "Hugging Face rate limit reached. Please wait and try again.", nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.DescribeResponse{}, domain.BadGateway(fmt.Sprintf("Hugging Face inference failed (HTTP %d).", resp.StatusCode), nil)
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return domain.DescribeResponse{}, domain.BadGateway("Hugging Face returned an invalid response.", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		return domain.DescribeResponse{}, domain.BadGateway("Hugging Face returned an invalid response.", err)
	}

	content, err := extractContent(payload)
	if err != nil {
		return domain.DescribeResponse{}, err
	}
	if isNoInfoSentinel(content) {
		return domain.DescribeResponse{
			Available:   false,
			Description: nil,
			Model:       resolvedModel,
		}, nil
	}
	return domain.DescribeResponse{
		Available:   true,
		Description: &content,
		Model:       resolvedModel,
	}, nil
}

func extractContent(payload map[string]any) (string, error) {
	if payload == nil {
		return "", domain.BadGateway("Hugging Face returned an invalid response.", nil)
	}
	rawChoices, ok := payload["choices"].([]any)
	if !ok || len(rawChoices) == 0 {
		return "", domain.BadGateway("The model did not return any description suggestions.", nil)
	}
	first, ok := rawChoices[0].(map[string]any)
	if !ok {
		return "", domain.BadGateway("The model did not return any description suggestions.", nil)
	}
	if reason, _ := first["finish_reason"].(string); reason == "length" {
		return "", domain.BadGateway("The generated description was cut off before completion. Please try again.", nil)
	}
	message, ok := first["message"].(map[string]any)
	if !ok {
		return "", domain.BadGateway("The model returned an empty response.", nil)
	}

	var text string
	switch content := message["content"].(type) {
	case string:
		text = content
	case []any:
		fragments := make([]string, 0, len(content))
		for _, part := range content {
			partObj, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if kind, _ := partObj["type"].(string); kind == "text" {
				if frag, _ := partObj["text"].(string); frag != "" {
					fragments = append(fragments, frag)
				}
			}
		}
		text = strings.Join(fragments, "\n")
	}

	cleaned := thinkBlockPattern.ReplaceAllString(text, "")
	cleaned = strings.TrimSpace(unclosedThinkRe.ReplaceAllString(cleaned, ""))
	if cleaned == "" {
		return "", domain.BadGateway("O modelo retornou uma resposta vazia.", nil)
	}
	return cleaned, nil
}

func isNoInfoSentinel(text string) bool {
	stripped := sentinelLeadingRe.ReplaceAllString(text, "")
	stripped = sentinelTrailingRe.ReplaceAllString(stripped, "")
	return strings.ToLower(stripped) == "false"
}

func truncateRunes(s string, max int) string {
	count := 0
	for idx := range s {
		if count == max {
			return s[:idx]
		}
		count++
	}
	return s
}

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
