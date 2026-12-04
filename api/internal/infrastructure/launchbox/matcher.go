package launchbox

import (
	"context"
	"log/slog"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/similarity"
	"retromancy/api/internal/ports"
)

const matchCacheMaxEntries = 2048

var curatedPlatformAliases = map[string]string{
	"amiga 500":              "Commodore Amiga",
	"capcom play system 1":   "Arcade",
	"capcom play system 2":   "Arcade",
	"capcom play system 3":   "Arcade",
	"mame 0 139u1":           "Arcade",
	"mame 0 37b11":           "Arcade",
	"mame 0 37b5":            "Arcade",
	"casio pv1000":           "Casio PV-1000",
	"colecovision adam":      "Coleco ADAM",
	"commodore plus4 c16":    "Commodore Plus 4",
	"commodore vic20":        "Commodore VIC-20",
	"future pinball":         "Pinball",
	"miles gordon sam coupe": "SAM Coupé",
	"super grafx":            "PC Engine SuperGrafx",
}

type cachedMatch struct {
	matched bool
	summary GameSummary
}

// Enricher connects Retromancy's catalog & details flows to the offline LaunchBox SQLite metadata database.
type Enricher struct {
	svc           *Service
	importer      *Importer
	catalogRepo   ports.ConsoleCatalogRepository
	logger        *slog.Logger
	mu            sync.RWMutex
	ready         bool
	platformCache map[string]string
	matchCache    map[string]cachedMatch
}

// NewEnricher opens an existing LaunchBox SQLite DB in dataDir if available and ready.
// If launchbox.db does not exist yet or cannot be opened, it returns a non-ready Enricher without failing startup.
func NewEnricher(dataDir string, catalogRepo ports.ConsoleCatalogRepository, logger *slog.Logger) *Enricher {
	imp := NewImporter(dataDir)
	e := &Enricher{
		svc:           NewService(nil, imp.DBPath()),
		importer:      imp,
		catalogRepo:   catalogRepo,
		logger:        logger,
		platformCache: make(map[string]string),
		matchCache:    make(map[string]cachedMatch),
	}

	if dataDir == "" {
		return e
	}
	info, err := os.Stat(imp.DBPath())
	if err != nil || info.IsDir() || info.Size() == 0 {
		if logger != nil {
			logger.Info("launchbox metadata database not present yet; using provider metadata fallback", "db_path", imp.DBPath())
		}
		return e
	}

	conn, err := OpenDB(imp.DBPath())
	if err != nil {
		if logger != nil {
			logger.Warn("failed to open launchbox metadata database; falling back to provider metadata", "db_path", imp.DBPath(), "error", err)
		}
		return e
	}

	var count int64
	if err := conn.QueryRow("SELECT COUNT(*) FROM games").Scan(&count); err != nil || count == 0 {
		_ = conn.Close()
		if logger != nil {
			logger.Warn("launchbox metadata database has no games; falling back to provider metadata", "db_path", imp.DBPath(), "error", err)
		}
		return e
	}

	e.svc.SetDB(conn)
	e.mu.Lock()
	e.ready = true
	e.mu.Unlock()
	if logger != nil {
		logger.Info("launchbox metadata database loaded", "db_path", imp.DBPath(), "games", count)
	}
	return e
}

// IsReady reports whether an initialized LaunchBox database is active.
func (e *Enricher) IsReady() bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.ready && e.svc != nil && e.svc.HasDB()
}

// Service exposes the underlying LaunchBox query service (stats, search, details).
func (e *Enricher) Service() *Service {
	if e == nil {
		return nil
	}
	return e.svc
}

// DataDir returns the configured LaunchBox storage directory.
func (e *Enricher) DataDir() string {
	if e == nil || e.importer == nil {
		return ""
	}
	return e.importer.DataDir()
}

// Close releases the underlying SQLite connection cleanly.
func (e *Enricher) Close() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	e.ready = false
	clear(e.platformCache)
	clear(e.matchCache)
	e.mu.Unlock()
	if e.svc != nil {
		return e.svc.Close()
	}
	return nil
}

// Refresh imports Metadata.zip atomically (downloading if forceDownload is true or Metadata.zip is absent)
// and swaps the active database handle on success.
func (e *Enricher) Refresh(ctx context.Context, forceDownload bool) (*ImportResult, error) {
	if e == nil || e.importer == nil {
		return nil, ErrNotFound
	}
	res, err := e.importer.Refresh(ctx, forceDownload)
	if err != nil {
		return nil, err
	}
	conn, err := OpenDB(e.importer.DBPath())
	if err != nil {
		return nil, err
	}
	e.svc.SetDB(conn)
	e.mu.Lock()
	e.ready = true
	clear(e.platformCache)
	clear(e.matchCache)
	e.mu.Unlock()
	return res, nil
}

// EnrichGroupedGames overlays LaunchBox metadata onto grouped canonical game results by (name + platform),
// keeping download counts, sizes, variants, and falling back to the first provider for missing fields.
func (e *Enricher) EnrichGroupedGames(ctx context.Context, groups []domain.GroupedGame) []domain.GroupedGame {
	if !e.IsReady() || len(groups) == 0 {
		return groups
	}

	out := make([]domain.GroupedGame, len(groups))
	copy(out, groups)

	for i := range out {
		g := out[i]
		platform := ""
		if g.Platform != nil {
			platform = strings.TrimSpace(*g.Platform)
		}
		if platform == "" {
			for _, v := range g.Variants {
				if v.Console != nil && strings.TrimSpace(*v.Console) != "" {
					platform = strings.TrimSpace(*v.Console)
					break
				}
			}
		}

		queryTitle := strings.TrimSpace(g.CanonicalQuery)
		if queryTitle == "" {
			queryTitle = strings.TrimSpace(g.Title)
		}
		summary, ok := e.matchGameSummary(ctx, queryTitle, platform)
		if !ok && g.Title != "" && !strings.EqualFold(g.Title, queryTitle) {
			summary, ok = e.matchGameSummary(ctx, g.Title, platform)
		}
		if !ok {
			continue
		}

		if strings.TrimSpace(summary.Name) != "" {
			g.Title = strings.TrimSpace(summary.Name)
		}
		if summary.PrimaryImageURL != nil && strings.TrimSpace(*summary.PrimaryImageURL) != "" {
			img := strings.TrimSpace(*summary.PrimaryImageURL)
			g.Icon = &img
		}
		id := summary.DatabaseID
		g.LaunchBoxID = &id
		if stars := formatRating(summary.CommunityRating); stars != nil {
			g.StarsRate = stars
		}
		if summary.CommunityRatingCount != nil && *summary.CommunityRatingCount > 0 {
			cnt := *summary.CommunityRatingCount
			g.ReviewsCount = &cnt
		}
		if rel := formatReleaseDate(summary.ReleaseDate, summary.ReleaseYear); rel != nil {
			g.ReleaseDate = rel
		}
		if summary.Developer != nil && strings.TrimSpace(*summary.Developer) != "" {
			dev := strings.TrimSpace(*summary.Developer)
			g.Developer = &dev
		}
		if summary.Publisher != nil && strings.TrimSpace(*summary.Publisher) != "" {
			pub := strings.TrimSpace(*summary.Publisher)
			g.Publisher = &pub
		}
		if len(summary.Genres) > 0 {
			g.Genres = append([]string(nil), summary.Genres...)
		}
		g.MetadataSource = domain.GroupMetadataSource{
			Provider: "launchbox",
			Label:    "LaunchBox",
			Policy:   similarity.MetadataPolicyLaunchBox,
			Note:     similarity.MetadataPolicyLaunchBoxNote,
		}
		out[i] = g
	}
	return out
}

// EnrichGameDetails overlays LaunchBox metadata onto a provider's GameDetails response while keeping
// provider Downloads untouched and falling back to provider fields when LaunchBox lacks values.
func (e *Enricher) EnrichGameDetails(ctx context.Context, details domain.GameDetails, hint ports.GameLookupHint) domain.GameDetails {
	if !e.IsReady() {
		return details
	}

	dbID := hint.LaunchBoxID
	if dbID <= 0 {
		title := strings.TrimSpace(hint.Title)
		if title == "" && details.Name != nil {
			title = strings.TrimSpace(*details.Name)
		}
		if title == "" {
			return details
		}
		summary, ok := e.matchGameSummary(ctx, title, hint.Platform)
		if !ok && details.Name != nil && !strings.EqualFold(strings.TrimSpace(*details.Name), title) {
			summary, ok = e.matchGameSummary(ctx, *details.Name, hint.Platform)
		}
		if !ok {
			return details
		}
		dbID = summary.DatabaseID
	}

	detail, err := e.svc.GetGame(ctx, dbID)
	if err != nil {
		return details
	}

	if strings.TrimSpace(detail.Name) != "" {
		name := strings.TrimSpace(detail.Name)
		details.Name = &name
	}
	if detail.Overview != nil && strings.TrimSpace(*detail.Overview) != "" {
		ov := strings.TrimSpace(*detail.Overview)
		details.Description = &ov
	}
	if rel := formatReleaseDate(detail.ReleaseDate, detail.ReleaseYear); rel != nil {
		details.ReleaseDate = rel
	}
	if stars := formatRating(detail.CommunityRating); stars != nil {
		details.StarsRate = stars
	}
	if detail.CommunityRatingCount != nil && *detail.CommunityRatingCount > 0 {
		cnt := *detail.CommunityRatingCount
		details.ReviewsCount = &cnt
	}
	if detail.Publisher != nil && strings.TrimSpace(*detail.Publisher) != "" {
		pub := strings.TrimSpace(*detail.Publisher)
		details.Publisher = &pub
	}
	if details.OriginalIcon == nil && details.Icon != nil {
		orig := strings.TrimSpace(*details.Icon)
		if orig != "" && !isLaunchBoxImageURL(orig) {
			details.OriginalIcon = &orig
		}
	}
	if cover := pickBestCoverFromGrouped(detail.ImagesByType); cover != nil {
		details.Icon = cover
	}
	if box3d := pickBox3DFromGrouped(detail.ImagesByType); box3d != nil {
		details.Box3D = box3d
	}
	if banner := pickBannerFromGrouped(detail.ImagesByType); banner != nil {
		details.Banner = banner
	}
	if bg := pickFirstFanartBackground(detail.ImagesByType); bg != nil {
		details.Background = bg
	}
	if logo := pickClearLogoFromGrouped(detail.ImagesByType); logo != nil {
		details.ClearLogo = logo
	}
	if shots := pickScreenshots(detail.ImagesByType); len(shots) > 0 {
		details.Screenshots = shots
	}
	if len(details.Regions) == 0 {
		if regs := collectLaunchBoxRegions(detail); len(regs) > 0 {
			details.Regions = regs
		}
	}

	if detail.Developer != nil && strings.TrimSpace(*detail.Developer) != "" {
		dev := strings.TrimSpace(*detail.Developer)
		details.Developer = &dev
	}
	if len(detail.Genres) > 0 {
		details.Genres = append([]string(nil), detail.Genres...)
	}
	if detail.ESRB != nil && strings.TrimSpace(*detail.ESRB) != "" {
		esrb := strings.TrimSpace(*detail.ESRB)
		details.ESRB = &esrb
	}
	if detail.MaxPlayers != nil && *detail.MaxPlayers > 0 {
		mp := *detail.MaxPlayers
		details.MaxPlayers = &mp
	}
	if detail.Cooperative != nil {
		coop := *detail.Cooperative
		details.Cooperative = &coop
	}
	idCopy := detail.DatabaseID
	details.LaunchBoxID = &idCopy
	src := "launchbox"
	details.MetadataSource = &src

	return details
}

// GameMedia summarizes LaunchBox artwork URLs resolved for hover preloading without touching provider pages.
type GameMedia struct {
	Found       bool     `json:"found"`
	LaunchBoxID *int64   `json:"launchbox_id,omitempty"`
	Icon        *string  `json:"icon,omitempty"`
	Box3D       *string  `json:"box_3d,omitempty"`
	ClearLogo   *string  `json:"clear_logo,omitempty"`
	Banner      *string  `json:"banner,omitempty"`
	Background  *string  `json:"background,omitempty"`
	Screenshots []string `json:"screenshots,omitempty"`
}

// ResolveGameMedia queries the local LaunchBox SQLite database using the exact same artwork selection rules as EnrichGameDetails.
func (e *Enricher) ResolveGameMedia(ctx context.Context, hint ports.GameLookupHint) GameMedia {
	if !e.IsReady() || (hint.LaunchBoxID <= 0 && strings.TrimSpace(hint.Title) == "") {
		return GameMedia{Found: false}
	}
	details := e.EnrichGameDetails(ctx, domain.GameDetails{}, hint)
	if details.LaunchBoxID == nil || *details.LaunchBoxID <= 0 {
		return GameMedia{Found: false}
	}
	return GameMedia{
		Found:       true,
		LaunchBoxID: details.LaunchBoxID,
		Icon:        details.Icon,
		Box3D:       details.Box3D,
		ClearLogo:   details.ClearLogo,
		Banner:      details.Banner,
		Background:  details.Background,
		Screenshots: details.Screenshots,
	}
}

func (e *Enricher) resolvePlatformName(ctx context.Context, rawPlatform string) string {
	trimmed := strings.TrimSpace(rawPlatform)
	if trimmed == "" || !e.IsReady() {
		return ""
	}
	cacheKey := Normalize(trimmed)
	if cacheKey == "" {
		return ""
	}

	e.mu.RLock()
	if cached, ok := e.platformCache[cacheKey]; ok {
		e.mu.RUnlock()
		return cached
	}
	e.mu.RUnlock()

	candidates := make([]string, 0, 8)
	candidates = append(candidates, trimmed)
	if mapped, ok := curatedPlatformAliases[cacheKey]; ok {
		candidates = append(candidates, mapped)
	}
	if e.catalogRepo != nil {
		if entry, err := e.catalogRepo.ResolveConsole(trimmed); err == nil {
			candidates = append(candidates, entry.Name)
			if mapped, ok := curatedPlatformAliases[Normalize(entry.Name)]; ok {
				candidates = append(candidates, mapped)
			}
			candidates = append(candidates, entry.CorrelativeNames...)
		}
	}

	conn := e.svc.getDB()
	resolved := ""
	seen := make(map[string]struct{}, len(candidates))
	for _, cand := range candidates {
		norm := Normalize(cand)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		if canonical, _, ok := e.svc.resolvePlatform(ctx, conn, cand); ok {
			resolved = canonical
			break
		}
	}

	e.mu.Lock()
	e.platformCache[cacheKey] = resolved
	e.mu.Unlock()
	return resolved
}

func (e *Enricher) matchGameSummary(ctx context.Context, rawTitle, rawPlatform string) (GameSummary, bool) {
	if !e.IsReady() {
		return GameSummary{}, false
	}

	nt := similarity.NormalizeTitle(rawTitle)
	cleanTitle := strings.TrimSpace(nt.DisplayClean)
	if cleanTitle == "" {
		cleanTitle = strings.TrimSpace(rawTitle)
	}
	if cleanTitle == "" {
		return GameSummary{}, false
	}

	resolvedPlatform := ""
	if strings.TrimSpace(rawPlatform) != "" {
		resolvedPlatform = e.resolvePlatformName(ctx, rawPlatform)
		if resolvedPlatform == "" {
			// Platform was explicitly given but does not map cleanly to any LaunchBox platform.
			return GameSummary{}, false
		}
	}

	cacheKey := Normalize(cleanTitle) + "\x00" + resolvedPlatform
	e.mu.RLock()
	if cached, hit := e.matchCache[cacheKey]; hit {
		e.mu.RUnlock()
		return cached.summary, cached.matched
	}
	e.mu.RUnlock()

	resp, err := e.svc.Search(ctx, SearchParams{
		Query:    cleanTitle,
		Platform: resolvedPlatform,
		Limit:    8,
		Page:     1,
	})
	if err != nil || len(resp.Results) == 0 {
		if !strings.EqualFold(cleanTitle, strings.TrimSpace(rawTitle)) {
			resp, err = e.svc.Search(ctx, SearchParams{
				Query:    strings.TrimSpace(rawTitle),
				Platform: resolvedPlatform,
				Limit:    8,
				Page:     1,
			})
		}
	}
	if err != nil || len(resp.Results) == 0 {
		e.storeMatchCache(cacheKey, cachedMatch{matched: false})
		return GameSummary{}, false
	}

	matched, ok := selectBestLaunchBoxCandidate(cleanTitle, resolvedPlatform != "", resp.Results)
	if !ok {
		e.storeMatchCache(cacheKey, cachedMatch{matched: false})
		return GameSummary{}, false
	}
	e.storeMatchCache(cacheKey, cachedMatch{matched: true, summary: matched})
	return matched, true
}

func (e *Enricher) storeMatchCache(key string, entry cachedMatch) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.matchCache) >= matchCacheMaxEntries {
		clear(e.matchCache)
	}
	e.matchCache[key] = entry
}

func selectBestLaunchBoxCandidate(cleanQuery string, hasPlatform bool, candidates []GameSummary) (GameSummary, bool) {
	if len(candidates) == 0 {
		return GameSummary{}, false
	}

	qNorm := Normalize(cleanQuery)
	qNT := similarity.NormalizeTitle(cleanQuery)

	bestIdx := -1
	bestScore := -1.0

	for i, cand := range candidates {
		// Exact or alternate exact matches on the canonical title win immediately when compatible.
		cNT := similarity.NormalizeTitle(cand.Name)
		if cand.MatchType == "exact" || cand.MatchType == "alternate_exact" {
			return cand, true
		}

		// Without a resolved platform, do not risk imprecise fuzzy cross-platform matching.
		if !hasPlatform {
			continue
		}

		cNorm := Normalize(cand.Name)
		sim := FuzzyScore(qNorm, cNorm)
		altMatched := false
		for _, alt := range cand.AlternateNames {
			altNorm := Normalize(alt)
			if altNorm == qNorm {
				return cand, true
			}
			if s := FuzzyScore(qNorm, altNorm); s > sim {
				sim = s
				altNT := similarity.NormalizeTitle(alt)
				if ok, _ := similarity.CheckCompatibility(qNT, altNT, nil, 0); ok {
					altMatched = true
				}
			}
		}

		if sim < 0.84 {
			continue
		}
		if !altMatched {
			if ok, _ := similarity.CheckCompatibility(qNT, cNT, nil, 0); !ok {
				continue
			}
		}

		rankScore := sim*1000 + cand.RelevanceScore*0.01
		if rankScore > bestScore {
			bestScore = rankScore
			bestIdx = i
		}
	}

	if bestIdx >= 0 {
		return candidates[bestIdx], true
	}
	return GameSummary{}, false
}

func coverRankScore(imageType, region string) int {
	typeRank := 90
	switch imageType {
	case "Box - Front":
		typeRank = 0
	case "Box - Front - Reconstructed":
		typeRank = 10
	case "Box - 3D":
		typeRank = 20
	case "Fanart - Box - Front":
		typeRank = 30
	case "Advertisement Flyer - Front":
		typeRank = 40
	case "Cart - Front":
		typeRank = 50
	case "Disc":
		typeRank = 60
	case "Clear Logo":
		typeRank = 70
	case "Screenshot - Game Title":
		typeRank = 80
	}

	regionRank := 4
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "north america", "united states", "world":
		regionRank = 0
	case "europe":
		regionRank = 1
	case "":
		regionRank = 2
	case "japan":
		regionRank = 3
	}

	return typeRank*10 + regionRank
}

func pickBestCoverFromGrouped(byType map[string][]ImageDTO) *string {
	if len(byType) == 0 {
		return nil
	}
	bestScore := math.MaxInt
	bestFileName := ""
	bestURL := ""

	for imgType, imgs := range byType {
		for _, img := range imgs {
			if strings.TrimSpace(img.URL) == "" {
				continue
			}
			reg := ""
			if img.Region != nil {
				reg = *img.Region
			}
			score := coverRankScore(imgType, reg)
			if score < bestScore || (score == bestScore && img.FileName < bestFileName) {
				bestScore = score
				bestFileName = img.FileName
				bestURL = img.URL
			}
		}
	}
	if bestURL == "" {
		return nil
	}
	return &bestURL
}

func regionRankScore(region string) int {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "north america", "united states":
		return 0
	case "world", "united kingdom", "australia", "canada", "oceania":
		return 1
	case "europe":
		return 2
	case "":
		return 3
	case "japan":
		return 4
	default:
		return 5
	}
}

func pickBox3DFromGrouped(byType map[string][]ImageDTO) *string {
	return pickBestImageOfType(byType, "Box - 3D")
}

func pickBannerFromGrouped(byType map[string][]ImageDTO) *string {
	return pickBestImageOfType(byType, "Banner")
}

func pickClearLogoFromGrouped(byType map[string][]ImageDTO) *string {
	return pickBestImageOfType(byType, "Clear Logo")
}

func pickBestImageOfType(byType map[string][]ImageDTO, imageType string) *string {
	if len(byType) == 0 {
		return nil
	}
	bestScore := math.MaxInt
	bestFileName := ""
	bestURL := ""

	for _, img := range byType[imageType] {
		if strings.TrimSpace(img.URL) == "" {
			continue
		}
		reg := ""
		if img.Region != nil {
			reg = *img.Region
		}
		score := regionRankScore(reg)
		if score < bestScore || (score == bestScore && img.FileName < bestFileName) {
			bestScore = score
			bestFileName = img.FileName
			bestURL = img.URL
		}
	}
	if bestURL == "" {
		return nil
	}
	return &bestURL
}

func pickFirstFanartBackground(byType map[string][]ImageDTO) *string {
	if len(byType) == 0 {
		return nil
	}
	for _, img := range byType["Fanart - Background"] {
		u := strings.TrimSpace(img.URL)
		if u != "" {
			return &u
		}
	}
	return nil
}

func pickScreenshots(byType map[string][]ImageDTO) []string {
	if len(byType) == 0 {
		return nil
	}
	priorityTypes := []string{
		"Screenshot - Gameplay",
		"Screenshot - Game Title",
		"Screenshot - Game Select",
		"Screenshot - Game Over",
	}
	seen := make(map[string]struct{}, 12)
	var out []string
	for _, imgType := range priorityTypes {
		for _, img := range byType[imgType] {
			u := strings.TrimSpace(img.URL)
			if u == "" {
				continue
			}
			if _, dup := seen[u]; dup {
				continue
			}
			seen[u] = struct{}{}
			out = append(out, u)
			if len(out) >= 12 {
				return out
			}
		}
	}
	return out
}

func formatReleaseDate(relDate *string, relYear *int) *string {
	if relDate != nil {
		trimmed := strings.TrimSpace(*relDate)
		if trimmed != "" {
			if idx := strings.IndexByte(trimmed, 'T'); idx > 0 {
				trimmed = trimmed[:idx]
			}
			return &trimmed
		}
	}
	if relYear != nil && *relYear > 0 {
		y := strconv.Itoa(*relYear)
		return &y
	}
	return nil
}

func formatRating(r *float64) *float64 {
	if r == nil || *r <= 0 {
		return nil
	}
	v := math.Round(*r*10) / 10
	return &v
}

func collectLaunchBoxRegions(detail GameDetail) []string {
	seen := make(map[string]struct{}, 4)
	var out []string
	add := func(r *string) {
		if r == nil || len(out) >= 4 {
			return
		}
		trimmed := strings.TrimSpace(*r)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}

	for _, alt := range detail.AlternateNames {
		add(alt.Region)
	}
	for _, img := range detail.ImagesByType["Box - Front"] {
		add(img.Region)
	}
	sort.Strings(out)
	return out
}

func isLaunchBoxImageURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, strings.ToLower(ImageBaseURL)) ||
		strings.HasPrefix(lower, "http://images.launchbox-app.com/")
}
