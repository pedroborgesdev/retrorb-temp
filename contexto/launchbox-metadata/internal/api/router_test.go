package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"launchbox-metadata/internal/db"
	"launchbox-metadata/internal/model"
	"launchbox-metadata/internal/search"
	"launchbox-metadata/internal/textnorm"
)

func TestAPI_SearchDetailImagesAndStats(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	conn, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	if err := db.InitSchema(ctx, conn); err != nil {
		t.Fatalf("init schema: %v", err)
	}

	seed := []string{
		`INSERT INTO platforms(name, name_norm, category) VALUES ('Nintendo Game Boy Advance', 'nintendo game boy advance', 'Handhelds')`,
		`INSERT INTO platform_alternate_names(name, alternate, alternate_norm) VALUES ('Nintendo Game Boy Advance', 'GBA', 'gba')`,
		`INSERT INTO games(database_id, name, name_norm, platform, platform_norm, overview, release_date, release_year, release_type, developer, developer_norm, publisher, publisher_norm, genres_raw, esrb, community_rating, community_rating_count, max_players, cooperative, wikipedia_url, video_url)
		 VALUES (2364, 'Pokémon Sapphire Version', 'pokemon sapphire version', 'Nintendo Game Boy Advance', 'nintendo game boy advance', 'Catch Pokemon in Hoenn.', '2002-11-21', 2002, 'Released', 'Game Freak', 'game freak', 'Nintendo', 'nintendo', 'Adventure; Role-Playing', 'E - Everyone', 4.45, 221, 4, 0, 'https://en.wikipedia.org/wiki/Sapphire', 'https://www.youtube.com/watch?v=123')`,
		`INSERT INTO games(database_id, name, name_norm, platform, platform_norm, overview, release_date, release_year, release_type, developer, developer_norm, publisher, publisher_norm, genres_raw, esrb, community_rating, community_rating_count, max_players, cooperative)
		 VALUES (2365, 'Pokémon Emerald Version', 'pokemon emerald version', 'Nintendo Game Boy Advance', 'nintendo game boy advance', 'Explore Battle Frontier.', '2004-09-16', 2004, 'Released', 'Game Freak', 'game freak', 'Nintendo', 'nintendo', 'Adventure; Role-Playing', 'E - Everyone', 4.70, 310, 4, 0)`,
		`INSERT INTO game_genres(database_id, genre, genre_norm) VALUES (2364, 'Adventure', 'adventure'), (2364, 'Role-Playing', 'role playing'), (2365, 'Role-Playing', 'role playing')`,
		`INSERT INTO game_alternate_names(database_id, alternate_name, alternate_name_norm, region, region_norm) VALUES (2364, 'Pokémon Sapphire', 'pokemon sapphire', 'North America', 'north america'), (2364, 'Pokemon Saphir', 'pokemon saphir', 'Germany', 'germany')`,
		`INSERT INTO game_images(database_id, file_name, type, region, region_norm, crc32) VALUES (2364, 'sapphire-front.jpg', 'Box - Front', 'North America', 'north america', '123456')`,
		`INSERT INTO game_images(database_id, file_name, type, region, region_norm, crc32) VALUES (2364, 'sapphire-logo.png', 'Clear Logo', 'World', 'world', '654321')`,
	}
	for _, stmt := range seed {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed error (%s): %v", stmt, err)
		}
	}
	if err := db.CreateIndexes(ctx, conn); err != nil {
		t.Fatalf("create indexes: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO games_fts(database_id, name_norm, alt_names_norm)
		SELECT g.database_id, g.name_norm, COALESCE((SELECT group_concat(a.alternate_name_norm, ' | ') FROM game_alternate_names a WHERE a.database_id = g.database_id), '')
		FROM games g
	`); err != nil {
		t.Fatalf("populate fts: %v", err)
	}

	router := NewRouter(search.NewService(conn, dbPath), nil)

	// 1. Accent-insensitive + platform alternate name query
	req := httptest.NewRequest(http.MethodGet, "/api/games?q=Pokemon+Saphir&platform=GBA&genre=Role-Playing", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/games status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sr model.SearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &sr); err != nil {
		t.Fatalf("decode search response: %v", err)
	}
	if len(sr.Results) != 1 || sr.Results[0].DatabaseID != 2364 || sr.UsedFuzzy {
		t.Fatalf("unexpected search results: %+v", sr)
	}

	// 2. Typo fuzzy fallback query
	fuzzyReq := httptest.NewRequest(http.MethodGet, "/api/games?q=Pokmon+Emerald", nil)
	fuzzyRec := httptest.NewRecorder()
	router.ServeHTTP(fuzzyRec, fuzzyReq)
	if fuzzyRec.Code != http.StatusOK {
		t.Fatalf("fuzzy GET /api/games status=%d", fuzzyRec.Code)
	}
	var fr model.SearchResponse
	if err := json.Unmarshal(fuzzyRec.Body.Bytes(), &fr); err != nil {
		t.Fatalf("decode fuzzy response: %v", err)
	}
	if !fr.UsedFuzzy || len(fr.Results) == 0 || fr.Results[0].DatabaseID != 2365 {
		t.Fatalf("expected fuzzy match for ID 2365, got: %+v", fr)
	}

	// 3. Game detail + grouped images + stats
	detailRec := httptest.NewRecorder()
	router.ServeHTTP(detailRec, httptest.NewRequest(http.MethodGet, "/api/games/2364", nil))
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/games/2364 status=%d", detailRec.Code)
	}
	var gd model.GameDetail
	if err := json.Unmarshal(detailRec.Body.Bytes(), &gd); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if gd.ImageCount != 2 || len(gd.ImagesByType["Box - Front"]) != 1 || gd.ExternalLinks == nil || gd.ExternalLinks.WikipediaURL == nil {
		t.Fatalf("unexpected game detail: %+v", gd)
	}
	if textnorm.Normalize(gd.Name) != "pokemon sapphire version" {
		t.Fatalf("unexpected detail name: %s", gd.Name)
	}

	statsRec := httptest.NewRecorder()
	router.ServeHTTP(statsRec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	if statsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/stats status=%d", statsRec.Code)
	}
}
