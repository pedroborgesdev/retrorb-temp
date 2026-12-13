package declarative

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSearchFormValidation(t *testing.T) {
	valid := func() Manifest {
		m := mustDecodeNormative(t)
		m.Search.Request.Method = "POST"
		m.Search.Request.Form = m.Search.Request.Query
		m.Search.Request.Query = nil
		m.ConsoleSearch.Request.Method = "POST"
		m.ConsoleSearch.Request.Form = m.ConsoleSearch.Request.Query
		m.ConsoleSearch.Request.Query = nil
		return m
	}
	if err := Validate(valid()); err != nil {
		t.Fatalf("POST search/console forms must be supported: %v", err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Manifest)
	}{
		{"GET form", func(m *Manifest) { m.Search.Request.Method = "GET" }},
		{"unknown form placeholder", func(m *Manifest) { m.Search.Request.Form["q"] = "{{game_url}}" }},
		{"console placeholder in global form", func(m *Manifest) { m.Search.Request.Form["system"] = "{{console}}" }},
		{"placeholder in key", func(m *Manifest) { m.Search.Request.Form["{{query}}"] = "value" }},
		{"control character", func(m *Manifest) { m.Search.Request.Form["q"] = "bad\nvalue" }},
		{"duplicate query across transports", func(m *Manifest) { m.ConsoleSearch.Request.Query = map[string]string{"search": "{{query}}"} }},
		{"overlapping parameter names", func(m *Manifest) { m.ConsoleSearch.Request.Query = map[string]string{"q": "constant"} }},
		{"embedded console query", func(m *Manifest) { m.ConsoleSearch.Request.Form["q"] = "prefix-{{query}}" }},
		{"duplicate page across transports", func(m *Manifest) { m.ConsoleSearch.Request.Query = map[string]string{"p": "{{page}}"} }},
		{"missing console query", func(m *Manifest) { delete(m.ConsoleSearch.Request.Form, "q") }},
		{"details POST", func(m *Manifest) { m.Details.Request.Method = "POST" }},
		{"unsupported method", func(m *Manifest) { m.Search.Request.Method = "DELETE" }},
		{"request headers", func(m *Manifest) { m.Search.Request.Headers = map[string]string{"Authorization": "secret"} }},
		{"form parameter limit", func(m *Manifest) {
			for i := range MaxQueryParams {
				m.Search.Request.Form[string(rune('a'+i))+"x"] = "constant"
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := valid()
			tc.mutate(&m)
			if err := Validate(m); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}

func TestSearchFormPaginationAndEncoding(t *testing.T) {
	m := mustDecodeNormative(t)
	m.Search.Request.Method = "POST"
	m.Search.Request.Form = m.Search.Request.Query
	m.Search.Request.Query = map[string]string{"lang": "en"}
	m.Search.Request.OmitPageOnFirst = true
	var pageValue string
	var calls int
	runner := NewRequestRunner(RequestRunnerOptions{
		AllowedHosts: []string{"example.com"},
		Resolver:     staticResolver(map[string][]string{"example.com": {"93.184.216.34"}}),
		TransportFactory: func(_, _ string) http.RoundTripper {
			return roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != "POST" || req.URL.String() != "https://example.com/search?lang=en" {
					t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
				}
				if err := req.ParseForm(); err != nil {
					t.Fatal(err)
				}
				if req.PostForm.Get("q") != "A+B & C / é?" || req.PostForm.Get("page") != pageValue || req.PostForm.Has("page") != (pageValue != "") {
					t.Fatalf("incorrect form encoding/pagination: %v", req.PostForm)
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("<html></html>"))}, nil
			})
		},
	})
	p, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Search(context.Background(), "A+B & C / é?", 1); err != nil {
		t.Fatal(err)
	}
	pageValue = "2"
	if _, err := p.Search(context.Background(), "A+B & C / é?", 2); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("want two POST requests, got %d", calls)
	}
}
