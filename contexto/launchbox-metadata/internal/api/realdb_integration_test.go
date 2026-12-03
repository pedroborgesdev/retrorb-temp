//go:build realdb

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"launchbox-metadata/internal/db"
	"launchbox-metadata/internal/model"
	"launchbox-metadata/internal/search"
)

func TestRealLaunchBoxDatabaseQueries(t *testing.T) {
	dbPath := filepath.Join("..", "..", "data", "launchbox.db")
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("missing real database at %s: %v", dbPath, err)
	}
	conn, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("open real db: %v", err)
	}
	defer conn.Close()

	router := NewRouter(search.NewService(conn, dbPath), nil)

	queries := []struct {
		label string
		url   string
	}{
		{"Pokemon Sapphire + GBA", "/api/games?q=Pok%C3%A9mon+Sapphire&platform=Nintendo+Game+Boy+Advance&limit=5"},
		{"Pokemon Saphir (alt name)", "/api/games?q=Pokemon+Saphir&limit=5"},
		{"God of War + PS2", "/api/games?q=God+of+War&platform=Sony+Playstation+2&limit=5"},
		{"God of War (no platform)", "/api/games?q=God+of+War&limit=5"},
		{"Halo 3 + Xbox 360", "/api/games?q=Halo+3&platform=Microsoft+Xbox+360&limit=5"},
		{"Zelda Ocarina of Time + N64", "/api/games?q=The+Legend+of+Zelda%3A+Ocarina+of+Time&platform=Nintendo+64&limit=5"},
		{"Pokemon (partial)", "/api/games?q=Pokemon&limit=5"},
		{"Pokmon Emerald (typo fuzzy)", "/api/games?q=Pokmon+Emerald&limit=5"},
		{"Combined filters (platform+genre+year+min_rating)", "/api/games?platform=Sony+Playstation+2&genre=Action&year=2005&min_rating=4.0&limit=3"},
	}

	var firstGameID int64
	for _, tc := range queries {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s failed with %d: %s", tc.label, rec.Code, rec.Body.String())
		}
		var resp model.SearchResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s decode: %v", tc.label, err)
		}
		if len(resp.Results) == 0 {
			t.Fatalf("%s returned 0 results", tc.label)
		}
		top := resp.Results[0]
		if firstGameID == 0 {
			firstGameID = top.DatabaseID
		}
		imgURL := ""
		if top.PrimaryImageURL != nil {
			imgURL = *top.PrimaryImageURL
		}
		t.Logf("[%s] total=%d fuzzy=%v latency=%.2fms | top: id=%d name=%q platform=%q match=%s score=%.2f images=%d primary_img=%s",
			tc.label, resp.Total, resp.UsedFuzzy, resp.LatencyMs,
			top.DatabaseID, top.Name, top.Platform, top.MatchType, top.RelevanceScore, top.ImageCount, imgURL)
		for i, item := range resp.Results {
			if i >= 3 {
				break
			}
			t.Logf("   #%d id=%d name=%q platform=%q year=%v type=%v score=%.2f match=%s",
				i+1, item.DatabaseID, item.Name, item.Platform, item.ReleaseYear, item.ReleaseType, item.RelevanceScore, item.MatchType)
		}
	}

	// Detail + Images on God of War / Pokemon Sapphire (ID 2364)
	detailRec := httptest.NewRecorder()
	router.ServeHTTP(detailRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/games/%d", firstGameID), nil))
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/games/%d failed: %d", firstGameID, detailRec.Code)
	}
	var detail model.GameDetail
	if err := json.Unmarshal(detailRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	t.Logf("[Detail %d] name=%q platform=%q alts=%d genres=%v modes=%v images=%d types=%d links=%+v",
		detail.DatabaseID, detail.Name, detail.Platform, len(detail.AlternateNames), detail.Genres, detail.GameModes, detail.ImageCount, len(detail.ImagesByType), detail.ExternalLinks)

	imgRec := httptest.NewRecorder()
	router.ServeHTTP(imgRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/games/%d/images", firstGameID), nil))
	if imgRec.Code != http.StatusOK {
		t.Fatalf("GET /api/games/%d/images failed: %d", firstGameID, imgRec.Code)
	}
	var imgs model.GameImagesResponse
	_ = json.Unmarshal(imgRec.Body.Bytes(), &imgs)
	t.Logf("[Images %d] total=%d sample=%+v", firstGameID, imgs.Total, imgs.Images[0])

	// Platforms, Genres, Filters, Stats
	for _, ep := range []string{"/api/platforms", "/api/genres", "/api/filters", "/api/stats"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ep, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d", ep, rec.Code)
		}
		if ep == "/api/stats" {
			t.Logf("[Stats] %s", rec.Body.String())
		} else {
			t.Logf("[%s] bytes=%d", ep, rec.Body.Len())
		}
	}
}
