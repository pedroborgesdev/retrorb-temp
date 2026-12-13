package declarative

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"

	"github.com/PuerkitoBio/goquery"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/ports"
)

// RuntimeOptions carries shared application-owned adapters through startup and
// manifest reloads. Providers never create their own FlareSolverr instance.
type RuntimeOptions struct {
	FlareSolverr         ports.BrowserChallengeSolver
	CloudflareTwoCaptcha ports.BrowserChallengeSolver
}

type browserState struct {
	sync.RWMutex
	userAgent string
}

func (s *browserState) agent() string {
	if s == nil {
		return ""
	}
	s.RLock()
	defer s.RUnlock()
	return s.userAgent
}

func (r *RequestRunner) usesBrowserSolver() bool {
	return r.captcha != nil && (strings.EqualFold(r.captcha.Solver, "flaresolverr") || strings.EqualFold(r.captcha.Type, "cloudflare"))
}
func (r *RequestRunner) maybeResolveBrowser(ctx context.Context, method, target string, form url.Values, headers map[string]string, response Response) (Response, error) {
	if !r.usesBrowserSolver() {
		return r.maybeResolveCaptcha(ctx, method, target, response)
	}
	if !browserChallenge(response, r.captcha) {
		return response, nil
	}
	solver := r.runtime.FlareSolverr
	if strings.EqualFold(r.captcha.Solver, "2captcha") {
		solver = r.runtime.CloudflareTwoCaptcha
	}
	if solver == nil {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "selected browser CAPTCHA adapter is not configured"}
	}
	// Solve the challenged URL, not an arbitrary URL supplied by a manifest.
	parsed, err := netsec.ValidateHTTPSURL(response.FinalURL)
	if err != nil || !netsec.IsAllowedHost(parsed.Hostname(), r.allowedHosts) {
		return Response{}, &RequestError{Category: ErrCategoryUnsafeURL, Message: "invalid challenged URL"}
	}
	if _, err = r.resolvePublicIPs(ctx, parsed.Hostname()); err != nil {
		return Response{}, err
	}
	solved, err := solver.Solve(ctx, parsed.String())
	if err != nil {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "browser CAPTCHA resolution failed", Err: err}
	}
	if solved.UserAgent == "" || strings.ContainsAny(solved.UserAgent, "\r\n") {
		return Response{}, errors.New("invalid solved browser user agent")
	}
	if r.jar == nil {
		return Response{}, errors.New("browser CAPTCHA solving requires provider.session: true")
	}
	r.jar.SetCookies(parsed, solved.Cookies)
	r.browserState.Lock()
	r.browserState.userAgent = solved.UserAgent
	r.browserState.Unlock()
	// The original form is retried by the pinned HTTP client, preserving Origin,
	// Referer and encoding. FlareSolverr's data: form POST is not equivalent.
	retried, err := r.doRequest(ctx, method, target, form, headers)
	if err != nil {
		return Response{}, err
	}
	if browserChallenge(retried, r.captcha) {
		return Response{}, &RequestError{Category: ErrCategoryCaptchaConfiguration, Message: "upstream rejected the solved browser session"}
	}
	return retried, nil
}
func browserChallenge(r Response, c *CaptchaSpec) bool {
	if !isCaptchaChallengeStatus(c.ChallengeStatuses, r.StatusCode) {
		return false
	}
	if strings.EqualFold(r.Headers.Get("Cf-Mitigated"), "challenge") {
		return true
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(r.Body)))
	if err != nil {
		return false
	}
	title := strings.ToLower(strings.TrimSpace(doc.Find("title").Text()))
	return title == "just a moment..." || doc.Find("#turnstile-form, .cf-turnstile[data-sitekey], #challenge-form, #challenge-running, #cf-challenge-running").Length() > 0
}
