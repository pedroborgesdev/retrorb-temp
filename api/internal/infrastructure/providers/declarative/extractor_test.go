package declarative

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractor_GoldenSearchAndDetails(t *testing.T) {
	m := mustDecodeNormative(t)

	searchHTML, err := os.ReadFile(filepath.Join("testdata", "search.html"))
	if err != nil {
		t.Fatalf("read search.html: %v", err)
	}
	results, err := ExtractSearchResults(m, string(searchHTML), "https://example.com/search?q=chrono&page=1")
	if err != nil {
		t.Fatalf("ExtractSearchResults failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 valid search results (3rd discarded for evil host), got %d", len(results))
	}

	gotJSON, err := json.Marshal(results)
	if err != nil {
		t.Fatalf("marshal search results: %v", err)
	}
	wantSearchJSON := `[{"title":"Chrono Trigger","url":"https://example.com/roms/gba/chrono-trigger","icon":"https://images.example.com/covers/chrono.png","console":"Game Boy Advance","size":"4.2 MB","downloads":null},{"title":"Mario Kart DS","url":"https://example.com/roms/nds/mario-kart","icon":null,"console":"Nintendo DS","size":"32.0 MB","downloads":null}]`
	if string(gotJSON) != wantSearchJSON {
		t.Fatalf("golden search JSON mismatch:\ngot:  %s\nwant: %s", string(gotJSON), wantSearchJSON)
	}

	if !ExtractHasNextPage(m, string(searchHTML), "https://example.com/search?q=chrono&page=1") {
		t.Fatalf("expected HasNextPage to be true")
	}

	detailsHTML, err := os.ReadFile(filepath.Join("testdata", "details.html"))
	if err != nil {
		t.Fatalf("read details.html: %v", err)
	}
	details, err := ExtractGameDetails(m, string(detailsHTML), "https://example.com/roms/gba/chrono-trigger")
	if err != nil {
		t.Fatalf("ExtractGameDetails failed: %v", err)
	}

	gotDetailsJSON, err := json.Marshal(details)
	if err != nil {
		t.Fatalf("marshal details: %v", err)
	}
	wantDetailsJSON := `{"name":"Chrono Trigger (USA)","description":"Classic RPG adventure across time.","release_date":null,"reviews_count":142,"stars_rate":4.85,"publisher":"Square","regions":[],"icon":"https://images.example.com/covers/chrono-full.png","screenshots":["https://images.example.com/shots/1.png","https://images.example.com/shots/2.png"],"downloads":[{"filename":"Chrono Trigger (USA).zip","type":"ZIP","size":"4.2 MB","download_url":"https://downloads.example.com/files/chrono.zip"},{"filename":"Mirror 2","type":"7Z","size":"3.8 MB","download_url":"https://cdn.example.com/files/chrono.7z"}]}`
	if string(gotDetailsJSON) != wantDetailsJSON {
		t.Fatalf("golden details JSON mismatch:\ngot:  %s\nwant: %s", string(gotDetailsJSON), wantDetailsJSON)
	}
}

func TestExtractor_EdgeCases(t *testing.T) {
	m := mustDecodeNormative(t)

	t.Run("zero matches is valid empty result", func(t *testing.T) {
		res, err := ExtractSearchResults(m, "<html><body><p>No games</p></body></html>", "https://example.com/search")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res) != 0 {
			t.Fatalf("expected 0 results, got %d", len(res))
		}
	})

	t.Run("all matched search rows invalid returns extract_required_field", func(t *testing.T) {
		html := `<div class="game-card"><span class="game-title">No URL</span></div>`
		_, err := ExtractSearchResults(m, html, "https://example.com/search")
		var decErr *Error
		if !errors.As(err, &decErr) || decErr.Category != CategoryExtractRequiredField {
			t.Fatalf("expected CategoryExtractRequiredField, got %v", err)
		}
	})

	t.Run("missing required details field returns error", func(t *testing.T) {
		html := `<div class="description">Only description</div>`
		_, err := ExtractGameDetails(m, html, "https://example.com/game/1")
		var decErr *Error
		if !errors.As(err, &decErr) || decErr.Category != CategoryExtractRequiredField {
			t.Fatalf("expected CategoryExtractRequiredField, got %v", err)
		}
	})

	t.Run("all matched download rows unsafe returns error", func(t *testing.T) {
		html := `<h1>Game</h1><div class="download-row"><a class="download" href="https://evil.org/a.zip">DL</a></div>`
		_, err := ExtractGameDetails(m, html, "https://example.com/game/1")
		var decErr *Error
		if !errors.As(err, &decErr) || decErr.Category != CategoryExtractRequiredField {
			t.Fatalf("expected CategoryExtractRequiredField, got %v", err)
		}
	})

	t.Run("truncated malformed HTML does not panic", func(t *testing.T) {
		html := `<div class="game-card"><a href="/g/1"><span class="game-title">Half-open`
		res, err := ExtractSearchResults(m, html, "https://example.com/search")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res) != 1 || res[0].Title == nil || *res[0].Title != "Half-open" {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("max_items caps search results", func(t *testing.T) {
		mCap := mustDecodeNormative(t)
		mCap.Search.Results.MaxItems = 2
		html := strings.Repeat(`<div class="game-card"><a href="/g/1"><span class="game-title">G</span></a></div>`, 5)
		res, err := ExtractSearchResults(mCap, html, "https://example.com/search")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res) != 2 {
			t.Fatalf("expected 2 capped results, got %d", len(res))
		}
	})

	t.Run("optional numeric parse failure becomes nil", func(t *testing.T) {
		html := `<h1>Game</h1><span class="reviews-count">not a number</span><div class="rating" data-rating="NaN"></div>`
		d, err := ExtractGameDetails(m, html, "https://example.com/game/1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.ReviewsCount != nil || d.StarsRate != nil {
			t.Fatalf("expected nil numeric fields, got reviews=%v stars=%v", d.ReviewsCount, d.StarsRate)
		}
	})

	t.Run("html extraction sanitizes scripts and attributes", func(t *testing.T) {
		mHTML := mustDecodeNormative(t)
		mHTML.Details.Fields["description"] = FieldSpec{
			Selector:   ".description",
			From:       "html",
			Transforms: []TransformSpec{{Name: "trim"}},
		}
		html := `<h1>Game</h1><div class="description"><p onclick="alert(1)">Safe <b>text</b></p><script>evil()</script></div>`
		d, err := ExtractGameDetails(mHTML, html, "https://example.com/game/1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Description == nil || strings.Contains(*d.Description, "script") || strings.Contains(*d.Description, "onclick") {
			t.Fatalf("expected sanitized description, got %v", d.Description)
		}
		if *d.Description != "<p>Safe <b>text</b></p>" {
			t.Fatalf("unexpected sanitized HTML: %q", *d.Description)
		}
	})
}

func TestTransforms_BoundedAndPure(t *testing.T) {
	pageURL, _ := url.Parse("https://example.com/roms/index.html")

	t.Run("transform order matters", func(t *testing.T) {
		out, err := ApplyStringTransforms("  Hello   World  ", []TransformSpec{
			{Name: "trim"},
			{Name: "collapse_whitespace"},
			{Name: "lowercase"},
			{Name: "prefix", Affix: &AffixTransformSpec{Value: "rom:"}},
			{Name: "suffix", Affix: &AffixTransformSpec{Value: "!"}},
		}, pageURL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "rom:hello world!" {
			t.Fatalf("got %q, want %q", out, "rom:hello world!")
		}
	})

	t.Run("more than 16 transforms rejected", func(t *testing.T) {
		chain := make([]TransformSpec, 17)
		for i := range chain {
			chain[i] = TransformSpec{Name: "trim"}
		}
		_, err := ApplyStringTransforms("abc", chain, pageURL)
		if err == nil {
			t.Fatalf("expected error for >16 transforms")
		}
	})

	t.Run("input above 64 KiB rejected", func(t *testing.T) {
		big := strings.Repeat("a", MaxIntermediateValueBytes+1)
		_, err := ApplyStringTransforms(big, []TransformSpec{{Name: "trim"}}, pageURL)
		if err == nil {
			t.Fatalf("expected error for input > 64 KiB")
		}
	})

	t.Run("replace memory amplification rejected before allocation", func(t *testing.T) {
		input := strings.Repeat("a", 1000)
		bigReplacement := strings.Repeat("b", 100) // 1000 * 100 = 100,000 > 65,536
		_, err := ApplyStringTransforms(input, []TransformSpec{
			{Name: "replace", Replace: &ReplaceTransformSpec{Old: "a", New: bigReplacement}},
		}, pageURL)
		if err == nil {
			t.Fatalf("expected replace amplification error")
		}
	})

	t.Run("prefix/suffix exceeding 64 KiB rejected", func(t *testing.T) {
		input := strings.Repeat("a", MaxIntermediateValueBytes-2)
		_, err := ApplyStringTransforms(input, []TransformSpec{
			{Name: "suffix", Affix: &AffixTransformSpec{Value: "1234"}},
		}, pageURL)
		if err == nil {
			t.Fatalf("expected suffix limit error")
		}
	})

	t.Run("document budget enforced", func(t *testing.T) {
		m := mustDecodeNormative(t)
		card := `<div class="game-card"><a href="/g/1"><span class="game-title">` + strings.Repeat("x", 500) + `</span></a></div>`
		html := strings.Repeat(card, 10)
		_, err := extractSearchResultsWithBudget(m, html, "https://example.com/search", 1024)
		if err == nil || !strings.Contains(err.Error(), "document extraction budget") {
			t.Fatalf("expected document budget error, got %v", err)
		}
	})
}

func TestValidateExtractedURL_Security(t *testing.T) {
	allowed := hostSet([]string{"example.com", "cdn.example.com"})

	cases := []struct {
		raw  string
		want bool
	}{
		{"https://example.com/game/1", true},
		{"https://cdn.example.com:443/file.zip", true},
		{"http://example.com/game/1", false},
		{"https://user:pass@example.com/game/1", false},
		{"https://example.com/game/1#frag", false},
		{"https://example.com:8443/game/1", false},
		{"https://example.com.evil/game/1", false},
		{"https://sub.example.com/game/1", false},
		{"https://example.com/game\\1", false},
		{"https://example.com/game\n1", false},
	}

	for _, tc := range cases {
		_, err := ValidateExtractedURL(tc.raw, allowed)
		if tc.want && err != nil {
			t.Errorf("expected %q to be valid, got %v", tc.raw, err)
		}
		if !tc.want && err == nil {
			t.Errorf("expected %q to be rejected, got nil", tc.raw)
		}
	}
}

func TestExtractor_DetailsConsoleField(t *testing.T) {
	m := mustDecodeNormative(t)
	m.Details.Fields["console"] = FieldSpec{
		Selector:   ".platform",
		From:       "text",
		Transforms: []TransformSpec{{Name: "trim"}, {Name: "collapse_whitespace"}},
	}
	if err := Validate(m); err != nil {
		t.Fatalf("Validate with details.fields.console failed: %v", err)
	}
	html := `<html><body><h1>Chrono Trigger</h1><div class="platform">  Super Nintendo  </div><div class="download-row"><span class="filename">ct.zip</span><span class="format">ZIP</span><span class="size">2 MB</span><a class="download" href="https://downloads.example.com/files/ct.zip">DL</a></div></body></html>`
	details, err := ExtractGameDetails(m, html, "https://example.com/roms/snes/chrono-trigger")
	if err != nil {
		t.Fatalf("ExtractGameDetails failed: %v", err)
	}
	if details.Console == nil || *details.Console != "Super Nintendo" {
		t.Fatalf("expected details.Console = 'Super Nintendo', got %v", details.Console)
	}
}
