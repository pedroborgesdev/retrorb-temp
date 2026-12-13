package ports

import (
	"context"
	"net/http"
)

// BrowserSession contains only the state needed to retry a challenged HTTP request.
// Implementations must finish (or stop) the browser job before starting another.
type BrowserSession struct {
	URL       string
	UserAgent string
	Cookies   []*http.Cookie
}

type BrowserChallengeSolver interface {
	Solve(context.Context, string) (BrowserSession, error)
}
