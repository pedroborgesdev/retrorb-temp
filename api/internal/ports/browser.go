package ports

import (
	"context"
	"net/http"
)

type BrowserSession struct {
	URL       string
	UserAgent string
	Cookies   []*http.Cookie
}

type BrowserChallengeSolver interface {
	Solve(context.Context, string) (BrowserSession, error)
}
