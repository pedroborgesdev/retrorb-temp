package challenge

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"retrorb/api/internal/infrastructure/session"
	"retrorb/api/internal/ports"
)

// Solve lets the existing paid browser adapter also unlock provider HTML pages.
func (r NodeResolver) Solve(ctx context.Context, target string) (ports.BrowserSession, error) {
	key := session.CaptchaAPIKeyFromContext(ctx)
	if key == "" {
		return ports.BrowserSession{}, errors.New("2captcha API key is required for this challenge")
	}
	c, err := r.Resolve(ctx, target, key)
	if err != nil {
		return ports.BrowserSession{}, err
	}
	return ports.BrowserSession{URL: target, UserAgent: c.UserAgent, Cookies: []*http.Cookie{{Name: "cf_clearance", Value: c.Cookie, Path: "/", Secure: true}}}, nil
}

type flareResolver struct{ solver ports.BrowserChallengeSolver }

func (r flareResolver) Resolve(ctx context.Context, target, _ string) (Clearance, error) {
	u, err := url.Parse(target)
	if err != nil {
		return Clearance{}, err
	}
	// Obtain host clearance without navigating Chromium to a multi-GB attachment.
	// The original signed file URL is retried by the DNS-pinned downloader.
	u.Path = "/"
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	s, err := r.solver.Solve(ctx, u.String())
	if err != nil {
		return Clearance{}, err
	}
	for _, c := range s.Cookies {
		if c != nil && c.Name == "cf_clearance" {
			return Clearance{Cookie: c.Value, UserAgent: s.UserAgent}, nil
		}
	}
	return Clearance{}, errors.New("FlareSolverr did not return a clearance cookie for the file host")
}
func (o *Opener) WithFlareSolverr(solver ports.BrowserChallengeSolver) *Opener {
	if solver != nil {
		o.flare = flareResolver{solver: solver}
	}
	return o
}
