package localai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"retrorb/api/internal/domain"
)

const (
	localMaxTokens       = 768
	minRichSourceChars   = 200
	minRichOutputWords   = 95
	maxInferenceAttempts = 4
)

func trimToCompleteSentence(text string) string {
	trimmed := strings.TrimSpace(text)
	idx := strings.LastIndexAny(trimmed, ".!?")
	if idx < 0 {
		return ""
	}
	candidate := strings.TrimSpace(trimmed[:idx+1])
	for {
		lastNL := strings.LastIndex(candidate, "\n")
		if lastNL < 0 {
			break
		}
		lastLine := strings.TrimSpace(candidate[lastNL+1:])
		if lastLine == "" || strings.HasPrefix(lastLine, "## ") {
			candidate = strings.TrimSpace(candidate[:lastNL])
			continue
		}
		break
	}
	return candidate
}

func (r *engineRuntime) infer(ctx context.Context, input domain.DescriptionInput) (string, error) {
	var lastErr error
	var shortFallback string
	var truncatedFallback string
	profile := languageProfileFor(input.Language)
	grammar := fmt.Sprintf("root ::= \"## %s\\n\" [^<]+", profile.overviewHeading)
	temperatures := [maxInferenceAttempts]float64{0.35, 0.28, 0.25, 0.20}

	for attempt := 0; attempt < maxInferenceAttempts; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		simplified := attempt >= 2 || (attempt == 1 && shortFallback != "")
		payload := map[string]any{
			"messages":       buildPrompt(input, simplified),
			"temperature":    temperatures[attempt],
			"top_p":          0.9,
			"top_k":          30,
			"repeat_penalty": 1.18,
			"max_tokens":     localMaxTokens,
			"stream":         false,
			"cache_prompt":   false,
			// Constrain the opening heading; the model still writes its own prose.
			"grammar": grammar,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint+"/v1/chat/completions", bytes.NewReader(raw))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+r.key)
		resp, err := r.client.Do(req)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("local inference returned HTTP %d", resp.StatusCode)
			continue
		}
		var output struct {
			Choices []struct {
				Message      chatMessage `json:"message"`
				FinishReason string      `json:"finish_reason"`
			} `json:"choices"`
		}
		if err = json.Unmarshal(body, &output); err != nil {
			lastErr = fmt.Errorf("invalid local inference response")
			continue
		}
		if len(output.Choices) == 0 {
			lastErr = fmt.Errorf("empty local inference response")
			continue
		}
		text := strings.TrimSpace(output.Choices[0].Message.Content)
		if output.Choices[0].FinishReason == "length" {
			if repaired := trimToCompleteSentence(text); repaired != "" && validateDescription(repaired, input) == nil {
				if len(strings.Fields(repaired)) > len(strings.Fields(truncatedFallback)) {
					truncatedFallback = repaired
				}
			}
			lastErr = fmt.Errorf("truncated local description")
			continue
		}
		if err = validateDescription(text, input); err != nil {
			lastErr = err
			continue
		}
		if attempt == 0 && len(strings.TrimSpace(input.Description)) >= minRichSourceChars && len(strings.Fields(text)) < minRichOutputWords {
			shortFallback = text
			continue
		}
		if shortFallback != "" && len(strings.Fields(text)) < len(strings.Fields(shortFallback)) {
			return shortFallback, nil
		}
		return text, nil
	}
	if shortFallback != "" {
		return shortFallback, nil
	}
	if truncatedFallback != "" {
		return truncatedFallback, nil
	}
	return "", lastErr
}
