package declarative

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"retrorb/api/internal/infrastructure/session"
)

const ErrCategoryCaptchaConfiguration = "captcha_configuration"

// CaptchaSolver is the runtime adapter selected by captcha.solver in a manifest.
// The manifest supplies the complete challenge request; the UI supplies only the credential.
type CaptchaSolver interface {
	SolveTurnstile(context.Context, string, session.TurnstileRequest) (*session.TurnstileResult, error)
}

type twoCaptchaSolver struct{}

func (s twoCaptchaSolver) SolveTurnstile(ctx context.Context, apiKey string, input session.TurnstileRequest) (*session.TurnstileResult, error) {
	client, err := session.NewSessionClient(session.Config{
		Timeout: 60 * time.Second,
		TwoCaptcha: session.TwoCaptchaConfig{
			APIKey: apiKey,
		},
	})
	if err != nil {
		return nil, err
	}
	return client.SolveTurnstile(ctx, input)
}

func (r *RequestRunner) requireCaptchaCredential(ctx context.Context) error {
	if r == nil || r.captcha == nil || !r.captcha.Required || strings.EqualFold(r.captcha.Solver, "flaresolverr") {
		return nil
	}
	if session.CaptchaAPIKeyFromContext(ctx) != "" {
		return nil
	}
	return &RequestError{
		Category: ErrCategoryCaptchaConfiguration,
		Message:  "this provider requires a captcha solver API key",
	}
}

func (r *RequestRunner) maybeResolveCaptcha(
	ctx context.Context,
	requestMethod string,
	requestURL string,
	response Response,
) (Response, error) {
	if r == nil || r.captcha == nil || len(response.Body) == 0 {
		return response, nil
	}
	if !isCaptchaChallengeStatus(r.captcha.ChallengeStatuses, response.StatusCode) {
		return response, nil
	}

	pageURL, err := url.Parse(response.FinalURL)
	if err != nil {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "captcha response URL is invalid", Err: err}
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(response.Body)))
	if err != nil {
		return response, nil
	}
	extractCtx := newHTMLExtractContext(doc, string(response.Body), pageURL, nil, newDocBudget(MaxDocumentBudgetBytes))
	siteKey, found, err := extractSingleStringCtx(extractCtx, r.captcha.SiteKey)
	if err != nil {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "failed to extract captcha sitekey", Err: err}
	}
	if !found || strings.TrimSpace(siteKey) == "" {
		if len(r.captcha.ChallengeStatuses) > 0 {
			return Response{}, &RequestError{
				Category: ErrCategoryCaptchaConfiguration,
				Status:   response.StatusCode,
				Host:     pageURL.Hostname(),
				Message:  fmt.Sprintf("response matched declared captcha challenge status HTTP %d, but the sitekey was not found", response.StatusCode),
			}
		}
		return response, nil
	}

	apiKey := session.CaptchaAPIKeyFromContext(ctx)
	if apiKey == "" {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "captcha solver API key is not configured"}
	}
	vars := map[string]string{
		"base_url":     r.baseURL,
		"request_url":  requestURL,
		"response_url": response.FinalURL,
	}
	challengeURL := strings.TrimSpace(ExpandDynamicTemplate(r.captcha.PageURL, vars))

	solver := r.captchaSolver
	if solver == nil {
		solver = twoCaptchaSolver{}
	}
	solved, err := solver.SolveTurnstile(ctx, apiKey, session.TurnstileRequest{
		SiteKey:  siteKey,
		URL:      challengeURL,
		Action:   strings.TrimSpace(ExpandDynamicTemplate(r.captcha.Action, vars)),
		Data:     strings.TrimSpace(ExpandDynamicTemplate(r.captcha.Data, vars)),
		PageData: strings.TrimSpace(ExpandDynamicTemplate(r.captcha.PageData, vars)),
		// The solver User-Agent is independent from the provider HTTP client.
		// Standalone Turnstile widgets normally omit it; challenge pages that
		// require it must declare it explicitly in captcha.user_agent.
		UserAgent: strings.TrimSpace(ExpandDynamicTemplate(r.captcha.UserAgent, vars)),
	})
	if err != nil {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "captcha solver failed", Err: err}
	}
	if solved == nil || strings.TrimSpace(solved.Token) == "" {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "captcha solver returned an empty token"}
	}

	// 2captcha-go uses the provider's legacy plain-text endpoint. Normalize the
	// returned value before placing it in a form so a trailing CR/LF cannot become
	// part of the Turnstile token (and be rejected by the protected site).
	vars["captcha_token"] = strings.TrimSpace(solved.Token)
	submitURL := strings.TrimSpace(ExpandDynamicTemplate(r.captcha.Submit.URL, vars))
	form := make(url.Values, len(r.captcha.Submit.Form))
	for key, value := range r.captcha.Submit.Form {
		form.Set(key, ExpandDynamicTemplate(value, vars))
	}
	headers := make(map[string]string, len(r.captcha.Submit.Headers))
	for key, value := range r.captcha.Submit.Headers {
		headers[key] = ExpandDynamicTemplate(value, vars)
	}
	result, err := r.doRequest(ctx, http.MethodPost, submitURL, form, headers)
	if err != nil {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "captcha token submission failed", Err: err}
	}
	if result.StatusCode < http.StatusOK || result.StatusCode >= http.StatusMultipleChoices {
		host := ""
		if finalURL, parseErr := url.Parse(result.FinalURL); parseErr == nil {
			host = finalURL.Hostname()
		}
		message := ""
		if isCaptchaChallengeStatus(r.captcha.ChallengeStatuses, result.StatusCode) {
			message = fmt.Sprintf(
				"captcha token was rejected after %s %s; upstream returned declared challenge status HTTP %d again at %s",
				requestMethod,
				requestURL,
				result.StatusCode,
				result.FinalURL,
			)
		} else {
			message = fmt.Sprintf(
				"captcha token was rejected after %s %s; final response was HTTP %d at %s",
				requestMethod,
				requestURL,
				result.StatusCode,
				result.FinalURL,
			)
		}
		if captchaID := strings.TrimSpace(solved.CaptchaID); captchaID != "" {
			message += fmt.Sprintf(" (2Captcha task %s)", captchaID)
		}
		return Response{}, &RequestError{
			Category: ErrCategoryCaptchaConfiguration,
			Status:   result.StatusCode,
			Host:     host,
			Message:  message,
		}
	}
	return result, nil
}

// An omitted list preserves the original body-driven detection for existing manifests.
// When declared, only the listed HTTP statuses are interpreted as CAPTCHA responses.
func isCaptchaChallengeStatus(statuses []int, status int) bool {
	if len(statuses) == 0 {
		return true
	}
	for _, candidate := range statuses {
		if candidate == status {
			return true
		}
	}
	return false
}
