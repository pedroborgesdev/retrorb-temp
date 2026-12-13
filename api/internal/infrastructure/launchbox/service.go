package launchbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrNotFound = errors.New("game not found")

type latencyRecorder struct {
	mu      sync.Mutex
	count   int64
	totalMs float64
	minMs   float64
	maxMs   float64
	lastMs  float64
}

func (l *latencyRecorder) record(ms float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.count++
	l.totalMs += ms
	l.lastMs = ms
	if l.count == 1 || ms < l.minMs {
		l.minMs = ms
	}
	if ms > l.maxMs {
		l.maxMs = ms
	}
}

func (l *latencyRecorder) snapshot() LatencyStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.count == 0 {
		return LatencyStats{}
	}
	return LatencyStats{
		QueryCount: l.count,
		AvgMs:      round2(l.totalMs / float64(l.count)),
		MinMs:      round2(l.minMs),
		MaxMs:      round2(l.maxMs),
		LastMs:     round2(l.lastMs),
	}
}

// Service serves offline SQLite/FTS5 queries against the imported LaunchBox catalog.
type Service struct {
	dbMu    sync.RWMutex
	db      *sql.DB
	dbPath  string
	latency latencyRecorder
}

// NewService creates a search service backed by conn.
func NewService(conn *sql.DB, dbPath string) *Service {
	return &Service{db: conn, dbPath: dbPath}
}

// SetDB replaces the active SQLite handle atomically and closes the previous one.
func (s *Service) SetDB(newConn *sql.DB) {
	s.dbMu.Lock()
	old := s.db
	s.db = newConn
	s.dbMu.Unlock()
	if old != nil && old != newConn {
		_ = old.Close()
	}
}

// SwapDB is an alias for SetDB kept for compatibility with the standalone LaunchBox API.
func (s *Service) SwapDB(newConn *sql.DB) {
	s.SetDB(newConn)
}

// Close closes the active SQLite handle if initialized.
func (s *Service) Close() error {
	s.dbMu.Lock()
	conn := s.db
	s.db = nil
	s.dbMu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}

// HasDB reports whether an active SQLite handle is currently attached.
func (s *Service) HasDB() bool {
	return s.getDB() != nil
}

func (s *Service) getDB() *sql.DB {
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	return s.db
}

// Search queries games combining FTS5, exact/partial matching, alternate names, filters, and fuzzy fallback.
func (s *Service) Search(ctx context.Context, p SearchParams) (SearchResponse, error) {
	start := time.Now()
	conn := s.getDB()
	if conn == nil {
		return SearchResponse{}, errors.New("database not initialized")
	}

	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
	if p.Page <= 0 {
		p.Page = 1
	}

	resolvedPlatform, applied := s.buildAppliedFilters(ctx, conn, p)
	whereSQL, whereArgs := buildFilterClause(p, resolvedPlatform)
	qNorm := Normalize(p.Query)

	var (
		total     int
		usedFuzzy bool
		ranked    []scoredCandidate
		err       error
	)

	if qNorm == "" {
		ranked, total, err = s.searchBrowse(ctx, conn, whereSQL, whereArgs, p.Limit, (p.Page-1)*p.Limit)
		if err != nil {
			return SearchResponse{}, err
		}
	} else {
		ranked, err = s.searchPrimaryText(ctx, conn, qNorm, whereSQL, whereArgs)
		if err != nil {
			return SearchResponse{}, err
		}
		if len(ranked) == 0 {
			fuzzyRanked, err := s.searchFuzzyFallback(ctx, conn, qNorm, whereSQL, whereArgs)
			if err != nil {
				return SearchResponse{}, err
			}
			if len(fuzzyRanked) > 0 {
				ranked = fuzzyRanked
				usedFuzzy = true
			}
		}
		total = len(ranked)
		offset := (p.Page - 1) * p.Limit
		if offset >= len(ranked) {
			ranked = nil
		} else {
			end := offset + p.Limit
			if end > len(ranked) {
				end = len(ranked)
			}
			ranked = ranked[offset:end]
		}
	}

	results, err := s.hydrateSummaries(ctx, conn, ranked)
	if err != nil {
		return SearchResponse{}, err
	}

	elapsedMs := float64(time.Since(start).Microseconds()) / 1000.0
	s.latency.record(elapsedMs)

	return SearchResponse{
		Query:          strings.TrimSpace(p.Query),
		Page:           p.Page,
		Limit:          p.Limit,
		Total:          total,
		UsedFuzzy:      usedFuzzy,
		LatencyMs:      round2(elapsedMs),
		AppliedFilters: applied,
		Results:        results,
	}, nil
}

type scoredCandidate struct {
	databaseID  int64
	score       float64
	matchType   string
	ratingCount int
	rating      float64
	nameLen     int
}

func (s *Service) buildAppliedFilters(ctx context.Context, conn *sql.DB, p SearchParams) (string, map[string]any) {
	applied := make(map[string]any)
	resolvedPlatform := ""
	if strings.TrimSpace(p.Platform) != "" {
		resolvedPlatform = resolvePlatformNorm(ctx, conn, p.Platform)
		applied["platform"] = strings.TrimSpace(p.Platform)
		if resolvedPlatform != "" {
			applied["resolved_platform_norm"] = resolvedPlatform
		}
	}
	if strings.TrimSpace(p.Region) != "" {
		applied["region"] = strings.TrimSpace(p.Region)
	}
	if p.Year != nil {
		applied["year"] = *p.Year
	}
	if strings.TrimSpace(p.Developer) != "" {
		applied["developer"] = strings.TrimSpace(p.Developer)
	}
	if strings.TrimSpace(p.Publisher) != "" {
		applied["publisher"] = strings.TrimSpace(p.Publisher)
	}
	if strings.TrimSpace(p.Genre) != "" {
		applied["genre"] = strings.TrimSpace(p.Genre)
	}
	if strings.TrimSpace(p.ESRB) != "" {
		applied["esrb"] = strings.TrimSpace(p.ESRB)
	}
	if p.MinRating != nil {
		applied["min_rating"] = *p.MinRating
	}
	if p.MaxPlayers != nil {
		applied["max_players"] = *p.MaxPlayers
	}
	if p.MinPlayers != nil {
		applied["min_players"] = *p.MinPlayers
	}
	if p.Cooperative != nil {
		applied["cooperative"] = *p.Cooperative
	}
	if strings.TrimSpace(p.ReleaseType) != "" {
		applied["release_type"] = strings.TrimSpace(p.ReleaseType)
	}
	if p.DatabaseID != nil {
		applied["database_id"] = *p.DatabaseID
	}
	if len(applied) == 0 {
		return resolvedPlatform, nil
	}
	return resolvedPlatform, applied
}

// resolvePlatform returns the canonical LaunchBox platform name and its normalized form if found in platforms or platform_alternate_names.
func (s *Service) resolvePlatform(ctx context.Context, conn *sql.DB, rawPlatform string) (string, string, bool) {
	canonical, nameNorm, ok, _ := s.resolvePlatformWithErr(ctx, conn, rawPlatform)
	return canonical, nameNorm, ok
}

func (s *Service) resolvePlatformWithErr(ctx context.Context, conn *sql.DB, rawPlatform string) (string, string, bool, error) {
	if conn == nil {
		return "", "", false, nil
	}
	norm := Normalize(rawPlatform)
	if norm == "" {
		return "", "", false, nil
	}
	var canonicalName, nameNorm string
	err := conn.QueryRowContext(ctx, `SELECT name, name_norm FROM platforms WHERE name_norm = ? LIMIT 1`, norm).Scan(&canonicalName, &nameNorm)
	if err == nil && nameNorm != "" {
		return canonicalName, nameNorm, true, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", false, err
	}
	err = conn.QueryRowContext(ctx, `
		SELECT p.name, p.name_norm
		FROM platform_alternate_names pa
		JOIN platforms p ON p.name = pa.name
		WHERE pa.alternate_norm = ?
		LIMIT 1
	`, norm).Scan(&canonicalName, &nameNorm)
	if err == nil && nameNorm != "" {
		return canonicalName, nameNorm, true, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", false, err
	}
	return "", "", false, nil
}

func resolvePlatformNorm(ctx context.Context, conn *sql.DB, rawPlatform string) string {
	norm := Normalize(rawPlatform)
	if norm == "" {
		return ""
	}
	var matched string
	err := conn.QueryRowContext(ctx, `SELECT name_norm FROM platforms WHERE name_norm = ? LIMIT 1`, norm).Scan(&matched)
	if err == nil && matched != "" {
		return matched
	}
	err = conn.QueryRowContext(ctx, `
		SELECT p.name_norm
		FROM platform_alternate_names pa
		JOIN platforms p ON p.name = pa.name
		WHERE pa.alternate_norm = ?
		LIMIT 1
	`, norm).Scan(&matched)
	if err == nil && matched != "" {
		return matched
	}
	return norm
}

func buildFilterClause(p SearchParams, resolvedPlatform string) (string, []any) {
	var clauses []string
	var args []any

	if p.DatabaseID != nil {
		clauses = append(clauses, "g.database_id = ?")
		args = append(args, *p.DatabaseID)
	}
	if resolvedPlatform != "" {
		clauses = append(clauses, "g.platform_norm = ?")
		args = append(args, resolvedPlatform)
	}
	if regionNorm := Normalize(p.Region); regionNorm != "" {
		clauses = append(clauses, `(
			EXISTS (SELECT 1 FROM game_alternate_names a WHERE a.database_id = g.database_id AND a.region_norm = ?)
			OR EXISTS (SELECT 1 FROM game_images i WHERE i.database_id = g.database_id AND i.region_norm = ?)
		)`)
		args = append(args, regionNorm, regionNorm)
	}
	if p.Year != nil {
		clauses = append(clauses, "g.release_year = ?")
		args = append(args, *p.Year)
	}
	if devNorm := Normalize(p.Developer); devNorm != "" {
		clauses = append(clauses, "g.developer_norm LIKE ?")
		args = append(args, "%"+devNorm+"%")
	}
	if pubNorm := Normalize(p.Publisher); pubNorm != "" {
		clauses = append(clauses, "g.publisher_norm LIKE ?")
		args = append(args, "%"+pubNorm+"%")
	}
	if genreNorm := Normalize(p.Genre); genreNorm != "" {
		clauses = append(clauses, `EXISTS (
			SELECT 1 FROM game_genres gg
			WHERE gg.database_id = g.database_id AND gg.genre_norm = ?
		)`)
		args = append(args, genreNorm)
	}
	if esrb := strings.TrimSpace(p.ESRB); esrb != "" {
		clauses = append(clauses, "LOWER(COALESCE(g.esrb, '')) LIKE ?")
		args = append(args, strings.ToLower(esrb)+"%")
	}
	if p.MinRating != nil {
		clauses = append(clauses, "COALESCE(g.community_rating, 0) >= ?")
		args = append(args, *p.MinRating)
	}
	if p.MaxPlayers != nil {
		clauses = append(clauses, "g.max_players = ?")
		args = append(args, *p.MaxPlayers)
	}
	if p.MinPlayers != nil {
		clauses = append(clauses, "COALESCE(g.max_players, 0) >= ?")
		args = append(args, *p.MinPlayers)
	}
	if p.Cooperative != nil {
		v := 0
		if *p.Cooperative {
			v = 1
		}
		clauses = append(clauses, "COALESCE(g.cooperative, 0) = ?")
		args = append(args, v)
	}
	if relType := strings.TrimSpace(p.ReleaseType); relType != "" {
		clauses = append(clauses, "LOWER(COALESCE(g.release_type, '')) = LOWER(?)")
		args = append(args, relType)
	}

	if len(clauses) == 0 {
		return "1=1", nil
	}
	return strings.Join(clauses, " AND "), args
}

func (s *Service) searchBrowse(ctx context.Context, conn *sql.DB, whereSQL string, whereArgs []any, limit, offset int) ([]scoredCandidate, int, error) {
	var total int
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM games g WHERE %s`, whereSQL)
	if err := conn.QueryRowContext(ctx, countSQL, whereArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count filtered games: %w", err)
	}

	querySQL := fmt.Sprintf(`
		SELECT g.database_id, COALESCE(g.community_rating, 0), COALESCE(g.community_rating_count, 0), LENGTH(g.name_norm)
		FROM games g
		WHERE %s
		ORDER BY
			CASE WHEN COALESCE(g.release_type, '') = 'Released' THEN 0 ELSE 1 END,
			COALESCE(g.community_rating_count, 0) DESC,
			COALESCE(g.community_rating, 0) DESC,
			g.name ASC
		LIMIT ? OFFSET ?
	`, whereSQL)
	args := append(append([]any{}, whereArgs...), limit, offset)
	rows, err := conn.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("browse games: %w", err)
	}
	defer rows.Close()

	var out []scoredCandidate
	for rows.Next() {
		var c scoredCandidate
		if err := rows.Scan(&c.databaseID, &c.rating, &c.ratingCount, &c.nameLen); err != nil {
			return nil, 0, err
		}
		c.matchType = "filter"
		c.score = float64(c.ratingCount)*0.1 + c.rating
		out = append(out, c)
	}
	return out, total, rows.Err()
}

func (s *Service) searchPrimaryText(ctx context.Context, conn *sql.DB, qNorm, whereSQL string, whereArgs []any) ([]scoredCandidate, error) {
	tokens := strings.Fields(qNorm)
	if len(tokens) == 0 {
		return nil, nil
	}

	ftsExpr := BuildFTSQuery(tokens)
	querySQL := fmt.Sprintf(`
		SELECT
			g.database_id,
			g.name_norm,
			f.alt_names_norm,
			COALESCE(g.release_type, ''),
			COALESCE(g.community_rating, 0),
			COALESCE(g.community_rating_count, 0)
		FROM games_fts f
		JOIN games g ON g.database_id = f.database_id
		WHERE games_fts MATCH ? AND (%s)
		LIMIT 600
	`, whereSQL)

	args := append([]any{ftsExpr}, whereArgs...)
	rows, err := conn.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, fmt.Errorf("fts5 search: %w", err)
	}
	defer rows.Close()

	candidates := make([]scoredCandidate, 0, 64)
	qTokens := tokens
	for rows.Next() {
		var (
			id          int64
			nameNorm    string
			altRaw      string
			releaseType string
			rating      float64
			ratingCount int
		)
		if err := rows.Scan(&id, &nameNorm, &altRaw, &releaseType, &rating, &ratingCount); err != nil {
			return nil, err
		}
		score, matchType := scoreExactOrPartial(qNorm, qTokens, nameNorm, altRaw, releaseType, rating, ratingCount)
		candidates = append(candidates, scoredCandidate{
			databaseID:  id,
			score:       score,
			matchType:   matchType,
			ratingCount: ratingCount,
			rating:      rating,
			nameLen:     len(nameNorm),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sortCandidates(candidates)
	return candidates, nil
}

func (s *Service) searchFuzzyFallback(ctx context.Context, conn *sql.DB, qNorm, whereSQL string, whereArgs []any) ([]scoredCandidate, error) {
	tokens := strings.Fields(qNorm)
	if len(tokens) == 0 {
		return nil, nil
	}

	var fullProbes []string
	var prefixProbes []string
	seen := make(map[string]struct{})
	addUnique := func(dst *[]string, raw string) {
		raw = strings.TrimSpace(raw)
		if len([]rune(raw)) < 2 {
			return
		}
		expr := fmt.Sprintf(`"%s"*`, EscapeFTSPhrase(raw))
		if _, ok := seen[expr]; !ok {
			seen[expr] = struct{}{}
			*dst = append(*dst, expr)
		}
	}

	for _, tok := range tokens {
		addUnique(&fullProbes, tok)
	}
	for _, tok := range tokens {
		r := []rune(tok)
		if len(r) >= 4 {
			addUnique(&prefixProbes, string(r[:len(r)-1]))
			addUnique(&prefixProbes, string(r[:3]))
		} else if len(r) == 3 {
			addUnique(&prefixProbes, string(r[:2]))
		}
	}

	type rawCand struct {
		id          int64
		nameNorm    string
		altRaw      string
		releaseType string
		rating      float64
		ratingCount int
	}
	byID := make(map[int64]rawCand, 256)

	collectStage := func(exprs []string, limit int) error {
		if len(exprs) == 0 {
			return nil
		}
		ftsExpr := strings.Join(exprs, " OR ")
		querySQL := fmt.Sprintf(`
			SELECT
				g.database_id,
				g.name_norm,
				f.alt_names_norm,
				COALESCE(g.release_type, ''),
				COALESCE(g.community_rating, 0),
				COALESCE(g.community_rating_count, 0)
			FROM games_fts f
			JOIN games g ON g.database_id = f.database_id
			WHERE games_fts MATCH ? AND (%s)
			LIMIT %d
		`, whereSQL, limit)
		args := append([]any{ftsExpr}, whereArgs...)
		rows, err := conn.QueryContext(ctx, querySQL, args...)
		if err != nil {
			return fmt.Errorf("fuzzy candidate query: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var rc rawCand
			if err := rows.Scan(&rc.id, &rc.nameNorm, &rc.altRaw, &rc.releaseType, &rc.rating, &rc.ratingCount); err != nil {
				return err
			}
			byID[rc.id] = rc
		}
		return rows.Err()
	}

	if len(tokens) >= 2 {
		if err := collectStage(fullProbes, 1000); err != nil {
			return nil, err
		}
	}
	if len(byID) < 200 {
		for _, p := range prefixProbes {
			if err := collectStage([]string{p}, 1000); err != nil {
				return nil, err
			}
			if len(byID) >= 2000 {
				break
			}
		}
	}

	var results []scoredCandidate
	for _, rc := range byID {
		bestSim := FuzzyScore(qNorm, rc.nameNorm)
		if rc.altRaw != "" {
			for _, alt := range strings.Split(rc.altRaw, " | ") {
				alt = strings.TrimSpace(alt)
				if alt == "" {
					continue
				}
				if s := FuzzyScore(qNorm, alt); s > bestSim {
					bestSim = s
				}
			}
		}

		if bestSim < 0.62 {
			continue
		}

		score := bestSim*700.0 + releaseTypeBonus(rc.releaseType) + popularityBonus(rc.rating, rc.ratingCount)
		score -= float64(len(rc.nameNorm)) * 0.25
		results = append(results, scoredCandidate{
			databaseID:  rc.id,
			score:       round2(score),
			matchType:   "fuzzy",
			ratingCount: rc.ratingCount,
			rating:      rc.rating,
			nameLen:     len(rc.nameNorm),
		})
	}

	sortCandidates(results)
	return results, nil
}

func scoreExactOrPartial(
	qNorm string,
	qTokens []string,
	nameNorm, altRaw, releaseType string,
	rating float64,
	ratingCount int,
) (float64, string) {
	score := 0.0
	matchType := "partial"

	if nameNorm == qNorm {
		score = 1000
		matchType = "exact"
	} else {
		exactAlt := false
		prefixAlt := false
		if altRaw != "" {
			for _, alt := range strings.Split(altRaw, " | ") {
				alt = strings.TrimSpace(alt)
				if alt == qNorm {
					exactAlt = true
					break
				}
				if strings.HasPrefix(alt, qNorm) {
					prefixAlt = true
				}
			}
		}
		switch {
		case exactAlt:
			score = 940
			matchType = "alternate_exact"
		case strings.HasPrefix(nameNorm, qNorm):
			score = 760
			matchType = "prefix"
		case prefixAlt:
			score = 700
			matchType = "alternate_prefix"
		case strings.Contains(nameNorm, qNorm):
			score = 620
		default:
			score = 450
		}
	}

	nameTokens := strings.Fields(nameNorm)
	if len(nameTokens) > 0 && len(qTokens) > 0 {
		matches := 0
		for _, qt := range qTokens {
			for _, nt := range nameTokens {
				if qt == nt {
					matches++
					break
				}
			}
		}
		coverage := float64(matches) / float64(len(nameTokens))
		score += coverage * 120.0
	}

	score += releaseTypeBonus(releaseType)
	score += popularityBonus(rating, ratingCount)
	score -= float64(len(nameNorm)) * 0.2

	return round2(score), matchType
}

func releaseTypeBonus(releaseType string) float64 {
	switch releaseType {
	case "Released", "":
		return 80
	case "ROM Hack":
		return -140
	case "Prototype", "Unreleased":
		return -35
	case "Homebrew":
		return -25
	default:
		return 0
	}
}

func popularityBonus(rating float64, ratingCount int) float64 {
	cnt := float64(ratingCount)
	if cnt > 400 {
		cnt = 400
	}
	return cnt*0.2 + rating*6.0
}

func sortCandidates(cands []scoredCandidate) {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if cands[i].ratingCount != cands[j].ratingCount {
			return cands[i].ratingCount > cands[j].ratingCount
		}
		return cands[i].nameLen < cands[j].nameLen
	})
}

func (s *Service) hydrateSummaries(ctx context.Context, conn *sql.DB, cands []scoredCandidate) ([]GameSummary, error) {
	if len(cands) == 0 {
		return []GameSummary{}, nil
	}

	placeholders := make([]string, len(cands))
	args := make([]any, len(cands))
	for i, c := range cands {
		placeholders[i] = "?"
		args[i] = c.databaseID
	}
	inClause := strings.Join(placeholders, ",")

	rows, err := conn.QueryContext(ctx, fmt.Sprintf(`
		SELECT
			database_id, name, platform, overview, release_date, release_year, release_type,
			developer, publisher, genres_raw, esrb, community_rating, community_rating_count,
			max_players, cooperative
		FROM games
		WHERE database_id IN (%s)
	`, inClause), args...)
	if err != nil {
		return nil, fmt.Errorf("hydrate game summaries: %w", err)
	}
	defer rows.Close()

	byID := make(map[int64]GameSummary, len(cands))
	for rows.Next() {
		var (
			id          int64
			name        string
			platform    string
			overview    sql.NullString
			relDate     sql.NullString
			relYear     sql.NullInt64
			relType     sql.NullString
			dev         sql.NullString
			pub         sql.NullString
			genresRaw   sql.NullString
			esrb        sql.NullString
			rating      sql.NullFloat64
			ratingCount sql.NullInt64
			maxPlayers  sql.NullInt64
			coop        sql.NullInt64
		)
		if err := rows.Scan(
			&id, &name, &platform, &overview, &relDate, &relYear, &relType,
			&dev, &pub, &genresRaw, &esrb, &rating, &ratingCount, &maxPlayers, &coop,
		); err != nil {
			return nil, err
		}
		byID[id] = GameSummary{
			DatabaseID:           id,
			Name:                 name,
			Platform:             platform,
			Overview:             nullStrPtr(overview),
			ReleaseDate:          nullStrPtr(relDate),
			ReleaseYear:          nullIntPtr(relYear),
			ReleaseType:          nullStrPtr(relType),
			Developer:            nullStrPtr(dev),
			Publisher:            nullStrPtr(pub),
			Genres:               splitGenresSlice(genresRaw.String),
			ESRB:                 nullStrPtr(esrb),
			CommunityRating:      nullFloatPtr(rating),
			CommunityRatingCount: nullIntPtr(ratingCount),
			MaxPlayers:           nullIntPtr(maxPlayers),
			Cooperative:          nullBoolPtr(coop),
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	altRows, err := conn.QueryContext(ctx, fmt.Sprintf(`
		SELECT database_id, alternate_name
		FROM game_alternate_names
		WHERE database_id IN (%s)
	`, inClause), args...)
	if err != nil {
		return nil, err
	}
	defer altRows.Close()
	for altRows.Next() {
		var id int64
		var alt string
		if err := altRows.Scan(&id, &alt); err != nil {
			return nil, err
		}
		if g, ok := byID[id]; ok {
			g.AlternateNames = append(g.AlternateNames, alt)
			byID[id] = g
		}
	}

	imgRows, err := conn.QueryContext(ctx, fmt.Sprintf(`
		SELECT database_id, file_name, type, region
		FROM game_images
		WHERE database_id IN (%s)
		ORDER BY file_name ASC
	`, inClause), args...)
	if err != nil {
		return nil, err
	}
	defer imgRows.Close()
	bestCoverScore := make(map[int64]int, len(cands))
	for imgRows.Next() {
		var id int64
		var fn, tp string
		var reg sql.NullString
		if err := imgRows.Scan(&id, &fn, &tp, &reg); err != nil {
			return nil, err
		}
		if g, ok := byID[id]; ok {
			g.ImageCount++
			score := coverRankScore(tp, reg.String)
			if prevScore, hasPrev := bestCoverScore[id]; !hasPrev || score < prevScore {
				if u := BuildImageURL(fn); u != "" {
					g.PrimaryImageURL = &u
					bestCoverScore[id] = score
				}
			}
			byID[id] = g
		}
	}

	out := make([]GameSummary, 0, len(cands))
	for _, c := range cands {
		if g, ok := byID[c.databaseID]; ok {
			g.MatchType = c.matchType
			g.RelevanceScore = c.score
			out = append(out, g)
		}
	}
	return out, nil
}

// GetGame returns full LaunchBox metadata, alternate names, external links, game modes, and grouped images.
func (s *Service) GetGame(ctx context.Context, databaseID int64) (GameDetail, error) {
	conn := s.getDB()
	if conn == nil {
		return GameDetail{}, errors.New("database not initialized")
	}

	var (
		detail      GameDetail
		overview    sql.NullString
		relDate     sql.NullString
		relYear     sql.NullInt64
		relType     sql.NullString
		dev         sql.NullString
		pub         sql.NullString
		genresRaw   sql.NullString
		esrb        sql.NullString
		rating      sql.NullFloat64
		ratingCount sql.NullInt64
		maxPlayers  sql.NullInt64
		coop        sql.NullInt64
		dos         sql.NullInt64
		videoURL    sql.NullString
		wikiURL     sql.NullString
		steamAppID  sql.NullString
	)

	err := conn.QueryRowContext(ctx, `
		SELECT
			database_id, name, platform, overview, release_date, release_year, release_type,
			developer, publisher, genres_raw, esrb, community_rating, community_rating_count,
			max_players, cooperative, dos, video_url, wikipedia_url, steam_app_id
		FROM games
		WHERE database_id = ?
	`, databaseID).Scan(
		&detail.DatabaseID, &detail.Name, &detail.Platform,
		&overview, &relDate, &relYear, &relType, &dev, &pub, &genresRaw, &esrb,
		&rating, &ratingCount, &maxPlayers, &coop, &dos, &videoURL, &wikiURL, &steamAppID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return GameDetail{}, ErrNotFound
	}
	if err != nil {
		return GameDetail{}, fmt.Errorf("query game %d: %w", databaseID, err)
	}

	detail.Overview = nullStrPtr(overview)
	detail.ReleaseDate = nullStrPtr(relDate)
	detail.ReleaseYear = nullIntPtr(relYear)
	detail.ReleaseType = nullStrPtr(relType)
	detail.Developer = nullStrPtr(dev)
	detail.Publisher = nullStrPtr(pub)
	detail.Genres = splitGenresSlice(genresRaw.String)
	detail.ESRB = nullStrPtr(esrb)
	detail.CommunityRating = nullFloatPtr(rating)
	detail.CommunityRatingCount = nullIntPtr(ratingCount)
	detail.MaxPlayers = nullIntPtr(maxPlayers)
	detail.Cooperative = nullBoolPtr(coop)
	detail.DOS = nullBoolPtr(dos)
	detail.SteamAppID = nullStrPtr(steamAppID)

	if detail.Cooperative != nil && *detail.Cooperative {
		detail.GameModes = append(detail.GameModes, "Cooperative")
	}
	if detail.MaxPlayers != nil {
		if *detail.MaxPlayers == 1 {
			detail.GameModes = append(detail.GameModes, "Single Player")
		} else if *detail.MaxPlayers > 1 {
			detail.GameModes = append(detail.GameModes, "Multiplayer")
		}
	}

	var playMode sql.NullString
	if err := conn.QueryRowContext(ctx, `
		SELECT play_mode FROM mame_files WHERE name_norm = ? AND play_mode IS NOT NULL LIMIT 1
	`, Normalize(detail.Name)).Scan(&playMode); err == nil && playMode.Valid {
		detail.GameModes = append(detail.GameModes, "MAME: "+playMode.String)
	}

	links := &ExternalLinksDTO{
		WikipediaURL: nullStrPtr(wikiURL),
		VideoURL:     nullStrPtr(videoURL),
	}
	if detail.SteamAppID != nil {
		steamURL := "https://store.steampowered.com/app/" + *detail.SteamAppID
		links.SteamURL = &steamURL
	}
	if links.WikipediaURL != nil || links.VideoURL != nil || links.SteamURL != nil {
		detail.ExternalLinks = links
	}

	altRows, err := conn.QueryContext(ctx, `
		SELECT alternate_name, region
		FROM game_alternate_names
		WHERE database_id = ?
		ORDER BY alternate_name ASC
	`, databaseID)
	if err != nil {
		return GameDetail{}, err
	}
	defer altRows.Close()
	for altRows.Next() {
		var name string
		var reg sql.NullString
		if err := altRows.Scan(&name, &reg); err != nil {
			return GameDetail{}, err
		}
		detail.AlternateNames = append(detail.AlternateNames, AlternateNameDTO{
			Name:   name,
			Region: nullStrPtr(reg),
		})
	}

	if platDTO, err := s.getPlatform(ctx, conn, detail.Platform); err == nil {
		detail.PlatformDetails = &platDTO
	}

	imagesResp, err := s.GetGameImages(ctx, databaseID, "", "")
	if err != nil {
		return GameDetail{}, err
	}
	detail.ImageCount = imagesResp.Total
	if imagesResp.Total > 0 {
		detail.ImagesByType = imagesResp.ImagesByType
	}

	fileRows, err := conn.QueryContext(ctx, `
		SELECT file_name
		FROM game_files
		WHERE platform = ? AND game_name_norm = ?
		LIMIT 20
	`, detail.Platform, Normalize(detail.Name))
	if err == nil {
		defer fileRows.Close()
		for fileRows.Next() {
			var fn string
			if scanErr := fileRows.Scan(&fn); scanErr == nil {
				detail.KnownFiles = append(detail.KnownFiles, fn)
			}
		}
	}

	return detail, nil
}

// GetGameImages returns all images for databaseID grouped by image type and filtered optionally by type or region.
func (s *Service) GetGameImages(ctx context.Context, databaseID int64, imageType, region string) (GameImagesResponse, error) {
	conn := s.getDB()
	if conn == nil {
		return GameImagesResponse{}, errors.New("database not initialized")
	}

	var gameName, platform string
	if err := conn.QueryRowContext(ctx, `SELECT name, platform FROM games WHERE database_id = ?`, databaseID).Scan(&gameName, &platform); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return GameImagesResponse{}, ErrNotFound
		}
		return GameImagesResponse{}, err
	}

	clauses := []string{"database_id = ?"}
	args := []any{databaseID}
	if t := strings.TrimSpace(imageType); t != "" {
		clauses = append(clauses, "LOWER(type) = LOWER(?)")
		args = append(args, t)
	}
	if regNorm := Normalize(region); regNorm != "" {
		clauses = append(clauses, "region_norm = ?")
		args = append(args, regNorm)
	}

	rows, err := conn.QueryContext(ctx, fmt.Sprintf(`
		SELECT file_name, type, region, crc32
		FROM game_images
		WHERE %s
		ORDER BY type ASC, region ASC, file_name ASC
	`, strings.Join(clauses, " AND ")), args...)
	if err != nil {
		return GameImagesResponse{}, err
	}
	defer rows.Close()

	grouped := make(map[string][]ImageDTO)
	flat := make([]ImageDTO, 0)
	for rows.Next() {
		var (
			fn, tp string
			reg    sql.NullString
			crc    sql.NullString
		)
		if err := rows.Scan(&fn, &tp, &reg, &crc); err != nil {
			return GameImagesResponse{}, err
		}
		dto := ImageDTO{
			Type:     tp,
			Region:   nullStrPtr(reg),
			FileName: fn,
			CRC32:    nullStrPtr(crc),
			URL:      BuildImageURL(fn),
		}
		grouped[tp] = append(grouped[tp], dto)
		flat = append(flat, dto)
	}

	return GameImagesResponse{
		DatabaseID:   databaseID,
		GameName:     gameName,
		Platform:     platform,
		Total:        len(flat),
		ImagesByType: grouped,
		Images:       flat,
	}, rows.Err()
}

func (s *Service) getPlatform(ctx context.Context, conn *sql.DB, name string) (PlatformDTO, error) {
	var (
		dto                      PlatformDTO
		cat, dev, mfg, relDate   sql.NullString
		emulated, useMame        sql.NullInt64
		cpu, mem, gfx, snd, disp sql.NullString
		media, maxCtrl, notes    sql.NullString
	)
	err := conn.QueryRowContext(ctx, `
		SELECT name, category, developer, manufacturer, release_date, emulated, use_mame_files,
			cpu, memory, graphics, sound, display, media, max_controllers, notes
		FROM platforms WHERE name = ?
	`, name).Scan(&dto.Name, &cat, &dev, &mfg, &relDate, &emulated, &useMame,
		&cpu, &mem, &gfx, &snd, &disp, &media, &maxCtrl, &notes)
	if err != nil {
		return dto, err
	}
	dto.Category = nullStrPtr(cat)
	dto.Developer = nullStrPtr(dev)
	dto.Manufacturer = nullStrPtr(mfg)
	dto.ReleaseDate = nullStrPtr(relDate)
	dto.Emulated = nullBoolPtr(emulated)
	dto.UseMameFiles = nullBoolPtr(useMame)
	dto.Cpu = nullStrPtr(cpu)
	dto.Memory = nullStrPtr(mem)
	dto.Graphics = nullStrPtr(gfx)
	dto.Sound = nullStrPtr(snd)
	dto.Display = nullStrPtr(disp)
	dto.Media = nullStrPtr(media)
	dto.MaxControllers = nullStrPtr(maxCtrl)
	dto.Notes = nullStrPtr(notes)
	return dto, nil
}

// ListPlatforms lists all platforms with metadata, alternate names, and imported game counts.
func (s *Service) ListPlatforms(ctx context.Context) ([]PlatformDTO, error) {
	conn := s.getDB()
	if conn == nil {
		return nil, errors.New("database not initialized")
	}

	altMap := make(map[string][]string)
	altRows, err := conn.QueryContext(ctx, `SELECT name, alternate FROM platform_alternate_names ORDER BY alternate ASC`)
	if err == nil {
		defer altRows.Close()
		for altRows.Next() {
			var n, alt string
			if scanErr := altRows.Scan(&n, &alt); scanErr == nil {
				altMap[n] = append(altMap[n], alt)
			}
		}
	}

	countsMap := make(map[string]int)
	cRows, err := conn.QueryContext(ctx, `SELECT platform, COUNT(*) FROM games GROUP BY platform`)
	if err == nil {
		defer cRows.Close()
		for cRows.Next() {
			var p string
			var c int
			if scanErr := cRows.Scan(&p, &c); scanErr == nil {
				countsMap[p] = c
			}
		}
	}

	rows, err := conn.QueryContext(ctx, `
		SELECT name, category, developer, manufacturer, release_date, emulated, use_mame_files,
			cpu, memory, graphics, sound, display, media, max_controllers, notes
		FROM platforms
		ORDER BY name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PlatformDTO
	for rows.Next() {
		var (
			dto                      PlatformDTO
			cat, dev, mfg, relDate   sql.NullString
			emulated, useMame        sql.NullInt64
			cpu, mem, gfx, snd, disp sql.NullString
			media, maxCtrl, notes    sql.NullString
		)
		if err := rows.Scan(&dto.Name, &cat, &dev, &mfg, &relDate, &emulated, &useMame,
			&cpu, &mem, &gfx, &snd, &disp, &media, &maxCtrl, &notes); err != nil {
			return nil, err
		}
		dto.Category = nullStrPtr(cat)
		dto.Developer = nullStrPtr(dev)
		dto.Manufacturer = nullStrPtr(mfg)
		dto.ReleaseDate = nullStrPtr(relDate)
		dto.Emulated = nullBoolPtr(emulated)
		dto.UseMameFiles = nullBoolPtr(useMame)
		dto.Cpu = nullStrPtr(cpu)
		dto.Memory = nullStrPtr(mem)
		dto.Graphics = nullStrPtr(gfx)
		dto.Sound = nullStrPtr(snd)
		dto.Display = nullStrPtr(disp)
		dto.Media = nullStrPtr(media)
		dto.MaxControllers = nullStrPtr(maxCtrl)
		dto.Notes = nullStrPtr(notes)
		dto.AlternateNames = altMap[dto.Name]
		dto.GameCount = countsMap[dto.Name]
		out = append(out, dto)
	}
	return out, rows.Err()
}

// ListGenres returns all distinct normalized genres ordered by game count.
func (s *Service) ListGenres(ctx context.Context) ([]GenreDTO, error) {
	conn := s.getDB()
	if conn == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := conn.QueryContext(ctx, `
		SELECT genre, COUNT(*) as cnt
		FROM game_genres
		GROUP BY genre
		ORDER BY cnt DESC, genre ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GenreDTO
	for rows.Next() {
		var g GenreDTO
		if err := rows.Scan(&g.Name, &g.GameCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetFilters exposes available values for filterable fields in the LaunchBox database.
func (s *Service) GetFilters(ctx context.Context) (FiltersResponse, error) {
	conn := s.getDB()
	if conn == nil {
		return FiltersResponse{}, errors.New("database not initialized")
	}

	var resp FiltersResponse
	resp.Platforms, _ = scanStrings(ctx, conn, `SELECT name FROM platforms ORDER BY name ASC`)
	resp.Genres, _ = scanStrings(ctx, conn, `SELECT DISTINCT genre FROM game_genres ORDER BY genre ASC`)
	resp.ESRB, _ = scanStrings(ctx, conn, `SELECT DISTINCT esrb FROM games WHERE esrb IS NOT NULL AND esrb != '' ORDER BY esrb ASC`)
	resp.ReleaseTypes, _ = scanStrings(ctx, conn, `SELECT DISTINCT release_type FROM games WHERE release_type IS NOT NULL AND release_type != '' ORDER BY release_type ASC`)
	resp.Regions, _ = scanStrings(ctx, conn, `
		SELECT DISTINCT region FROM (
			SELECT region FROM game_images WHERE region IS NOT NULL AND region != ''
			UNION
			SELECT region FROM game_alternate_names WHERE region IS NOT NULL AND region != ''
		) ORDER BY region ASC
	`)
	resp.ImageTypes, _ = scanStrings(ctx, conn, `SELECT DISTINCT type FROM game_images WHERE type != '' ORDER BY type ASC`)

	var minY, maxY sql.NullInt64
	_ = conn.QueryRowContext(ctx, `SELECT MIN(release_year), MAX(release_year) FROM games WHERE release_year IS NOT NULL`).Scan(&minY, &maxY)
	resp.MinYear = nullIntPtr(minY)
	resp.MaxYear = nullIntPtr(maxY)

	pRows, err := conn.QueryContext(ctx, `SELECT DISTINCT max_players FROM games WHERE max_players IS NOT NULL ORDER BY max_players ASC LIMIT 50`)
	if err == nil {
		defer pRows.Close()
		for pRows.Next() {
			var mp int
			if pRows.Scan(&mp) == nil {
				resp.MaxPlayers = append(resp.MaxPlayers, mp)
			}
		}
	}

	return resp, nil
}

// GetStats returns entity counts, file/database sizes, import timings, search latency, and Go memory stats.
func (s *Service) GetStats(ctx context.Context) (StatsResponse, error) {
	conn := s.getDB()
	if conn == nil {
		return StatsResponse{}, errors.New("database not initialized")
	}

	meta := make(map[string]string)
	rows, err := conn.QueryContext(ctx, `SELECT key, value FROM import_meta`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				meta[k] = v
			}
		}
	}

	var dbSize int64
	if s.dbPath != "" {
		if info, err := os.Stat(s.dbPath); err == nil {
			dbSize = info.Size()
		}
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	return StatsResponse{
		GamesCount:          parseMetaInt64(meta["games_count"], queryCount(ctx, conn, "SELECT COUNT(*) FROM games")),
		PlatformsCount:      parseMetaInt64(meta["platforms_count"], queryCount(ctx, conn, "SELECT COUNT(*) FROM platforms")),
		ImagesCount:         parseMetaInt64(meta["images_count"], queryCount(ctx, conn, "SELECT COUNT(*) FROM game_images")),
		AlternateNamesCount: parseMetaInt64(meta["alt_names_count"], queryCount(ctx, conn, "SELECT COUNT(*) FROM game_alternate_names")),
		EmulatorsCount:      parseMetaInt64(meta["emulators_count"], queryCount(ctx, conn, "SELECT COUNT(*) FROM emulators")),
		MameFilesCount:      parseMetaInt64(meta["mame_files_count"], queryCount(ctx, conn, "SELECT COUNT(*) FROM mame_files")),
		GameFilesCount:      parseMetaInt64(meta["game_files_count"], queryCount(ctx, conn, "SELECT COUNT(*) FROM game_files")),
		ZipSizeBytes:        parseMetaInt64(meta["zip_size_bytes"], 0),
		ExtractedSizeBytes:  parseMetaInt64(meta["extracted_size_bytes"], 0),
		DatabaseSizeBytes:   dbSize,
		DownloadDurationMs:  parseMetaInt64(meta["download_duration_ms"], 0),
		ImportDurationMs:    parseMetaInt64(meta["import_duration_ms"], 0),
		LastUpdated:         meta["last_updated"],
		ImageCDNBaseURL:     ImageBaseURL,
		SearchLatency:       s.latency.snapshot(),
		Memory: MemoryStats{
			AllocBytes:      mem.Alloc,
			AllocMB:         round2(float64(mem.Alloc) / (1024 * 1024)),
			TotalAllocBytes: mem.TotalAlloc,
			SysBytes:        mem.Sys,
			SysMB:           round2(float64(mem.Sys) / (1024 * 1024)),
			HeapObjects:     mem.HeapObjects,
			NumGC:           mem.NumGC,
		},
	}, nil
}

func scanStrings(ctx context.Context, conn *sql.DB, q string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func queryCount(ctx context.Context, conn *sql.DB, q string) int64 {
	var c int64
	_ = conn.QueryRowContext(ctx, q).Scan(&c)
	return c
}

func parseMetaInt64(raw string, fallback int64) int64 {
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fallback
	}
	return v
}

func splitGenresSlice(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ";")
	var out []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	v := ns.String
	return &v
}

func nullIntPtr(ni sql.NullInt64) *int {
	if !ni.Valid {
		return nil
	}
	v := int(ni.Int64)
	return &v
}

func nullFloatPtr(nf sql.NullFloat64) *float64 {
	if !nf.Valid {
		return nil
	}
	v := nf.Float64
	return &v
}

func nullBoolPtr(ni sql.NullInt64) *bool {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64 != 0
	return &v
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
