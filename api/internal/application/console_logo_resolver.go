package application

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/cache"
	"retrorb/api/internal/ports"
)

const (
	consoleLogosCacheNamespace = "console_logos"
	consoleLogosCacheKey       = "github_catalog_v1"
	consoleLogosCacheTTL       = 14 * 24 * time.Hour
	consoleLogosMemTTL         = 10 * time.Minute
	consoleLogosRetryCooldown  = 5 * time.Minute
	consoleLogosRequestTimeout = 5 * time.Second
	consoleLogosMinScore       = 85.0
	maxGitHubCatalogBodyBytes  = 16 << 20
	maxGitHubContentsDirs      = 200
)

// ConsoleLogoSource identifies a GitHub repository folder indexed dynamically for console PNG logos.
type ConsoleLogoSource struct {
	Repo   string
	Branch string
	Folder string
	Name   string
}

var defaultConsoleLogoSources = []ConsoleLogoSource{
	{
		Repo:   "PRO100BYTE/console-logos",
		Branch: "main",
		Folder: "Recommended Versions (Normal) (1 Per Platform) v2.1",
		Name:   "Dan Patrick (coloridas)",
	},
	{
		Repo:   "HVR88/Monochrome-Gaming-Logos",
		Branch: "main",
		Folder: "png",
		Name:   "Monochrome Gaming Logos",
	},
}

type indexedConsoleLogo struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	URL     string `json:"url"`
	Repo    string `json:"repo"`
	Source  string `json:"source"`
	RelPath string `json:"relpath"`
}

type cachedLogoCatalog struct {
	Repos     [][]indexedConsoleLogo `json:"repos"`
	FetchedAt int64                  `json:"fetched_at"`
}

var alnumTokenRe = regexp.MustCompile(`[a-z0-9]+`)

var extrasIgnoraveis = map[string]struct{}{
	"logo": {}, "logos": {}, "official": {}, "original": {}, "black": {}, "white": {}, "outline": {},
	"monochrome": {}, "flat": {}, "transparent": {}, "colorized": {}, "coloured": {}, "colored": {},
	"colour": {}, "light": {}, "dark": {}, "version": {}, "recommended": {}, "image": {}, "icon": {},
	"alt": {}, "alternative": {}, "default": {}, "standard": {}, "us": {}, "usa": {},
	"pal": {}, "jpn": {}, "japan": {}, "europe": {}, "european": {}, "american": {}, "eu": {},
	"north": {}, "america": {}, "jp": {}, "v1": {}, "v2": {}, "v3": {}, "1perplatform": {},
}

var distincoes = map[string]struct{}{
	"2": {}, "3": {}, "4": {}, "5": {}, "64": {}, "2600": {}, "5200": {}, "7800": {}, "360": {}, "32x": {},
	"color": {}, "pocket": {}, "advance": {}, "sp": {}, "micro": {}, "lite": {}, "xl": {}, "2ds": {},
	"3ds": {}, "dsi": {}, "wii": {}, "u": {}, "switch": {}, "series": {}, "one": {}, "x": {}, "s": {},
	"cd": {}, "mini": {}, "neo": {}, "new": {}, "plus": {}, "pro": {}, "aes": {}, "mvs": {}, "classic": {}, "ii": {}, "iii": {},
}

var consoleLogoAliasGroups = [][]string{
	{"Nintendo Entertainment System", "NES", "Nintendo NES", "Famicom NES"},
	{"Nintendo Famicom", "Family Computer", "Nintendo Family Computer", "Famicom"},
	{"Super Nintendo", "SNES", "Super Nintendo Entertainment System", "Nintendo SNES"},
	{"Super Famicom", "Nintendo Super Famicom", "SFC"},
	{"Nintendo 64", "N64", "Nintendo N64"},
	{"Nintendo GameCube", "GameCube", "NGC"},
	{"Nintendo Wii", "Wii"},
	{"Nintendo Wii U", "Wii U", "WiiU"},
	{"Nintendo Switch", "Switch"},
	{"Nintendo Switch 2", "Switch 2"},
	{"Nintendo Virtual Boy", "Virtual Boy"},
	{"Nintendo Famicom Disk System", "Famicom Disk System", "FDS"},
	{"Nintendo Pokemon Mini", "Pokemon Mini"},
	{"Nintendo Game & Watch", "Game and Watch", "Game & Watch"},
	{"Nintendo Game Boy", "Game Boy", "GameBoy", "GB"},
	{"Nintendo Game Boy Pocket", "Game Boy Pocket", "GBP"},
	{"Nintendo Game Boy Color", "Game Boy Color", "GameBoy Color", "GBC"},
	{"Nintendo Game Boy Advance", "Game Boy Advance", "GBA"},
	{"Nintendo Game Boy Advance SP", "Game Boy Advance SP", "GBA SP"},
	{"Nintendo Game Boy Micro", "Game Boy Micro"},
	{"Nintendo DS", "Nintendo Dual Screen", "NDS"},
	{"Nintendo DS Lite", "DS Lite", "NDS Lite"},
	{"Nintendo DSi", "DSi"},
	{"Nintendo 3DS", "3DS"},
	{"Nintendo 3DS XL", "3DS XL"},
	{"Nintendo 2DS", "2DS"},
	{"New Nintendo 3DS", "New 3DS"},
	{"New Nintendo 3DS XL", "New 3DS XL"},
	{"New Nintendo 2DS XL", "New 2DS XL"},
	{"Sony PlayStation", "PlayStation", "PlayStation 1", "PS1", "PSX", "Sony PlayStation 1"},
	{"Sony PlayStation 2", "PlayStation 2", "PS2"},
	{"Sony PlayStation 3", "PlayStation 3", "PS3"},
	{"Sony PlayStation 4", "PlayStation 4", "PS4"},
	{"Sony PlayStation 5", "PlayStation 5", "PS5"},
	{"Sony PSP", "PlayStation Portable", "PSP"},
	{"Sony PlayStation Vita", "PlayStation Vita", "PS Vita", "PSVita", "PSV"},
	{"Sony PocketStation", "PocketStation"},
	{"Sony PlayStation Classic", "PlayStation Classic"},
	{"Microsoft Xbox", "Xbox", "Xbox Original", "Original Xbox", "Xbox Classic"},
	{"Microsoft Xbox 360", "Xbox 360"},
	{"Microsoft Xbox One", "Xbox One"},
	{"Microsoft Xbox Series X", "Xbox Series X"},
	{"Microsoft Xbox Series S", "Xbox Series S"},
	{"Sega SG-1000", "SG-1000", "SG1000"},
	{"Sega Master System", "Master System", "SMS"},
	{"Sega Genesis", "Genesis", "Sega Mega Drive", "Mega Drive"},
	{"Sega Mega Drive", "Mega Drive", "Sega Genesis", "Genesis"},
	{"Sega CD", "Mega CD", "Sega Mega CD"},
	{"Sega 32X", "32X", "Mega 32X"},
	{"Sega Saturn", "Saturn"},
	{"Sega Dreamcast", "Dreamcast"},
	{"Sega Game Gear", "Game Gear"},
	{"Sega Nomad", "Nomad"},
	{"Sega Pico", "Pico"},
	{"Sega Naomi", "Naomi"},
	{"Sega Model 2", "Model 2"},
	{"Sega Model 3", "Model 3"},
	{"Atari 2600", "Atari VCS", "Atari Video Computer System"},
	{"Atari 5200"},
	{"Atari 7800"},
	{"Atari Jaguar", "Jaguar"},
	{"Atari Jaguar CD", "Jaguar CD"},
	{"Atari Lynx", "Lynx"},
	{"Atari 8-bit", "Atari 8 Bit"},
	{"NEC PC Engine", "PC Engine", "TurboGrafx-16", "TurboGrafx 16"},
	{"NEC PC Engine CD", "PC Engine CD", "TurboGrafx CD", "Turbo CD"},
	{"NEC SuperGrafx", "SuperGrafx"},
	{"NEC PC-FX", "PC FX", "PC-FX"},
	{"SNK Neo Geo AES", "Neo Geo", "Neo Geo AES"},
	{"SNK Neo Geo MVS", "Neo Geo MVS"},
	{"SNK Neo Geo CD", "Neo Geo CD"},
	{"SNK Neo Geo Pocket", "Neo Geo Pocket", "NGP"},
	{"SNK Neo Geo Pocket Color", "Neo Geo Pocket Color", "NGPC"},
	{"Bandai WonderSwan", "WonderSwan"},
	{"Bandai WonderSwan Color", "WonderSwan Color"},
	{"Bandai SwanCrystal", "SwanCrystal"},
	{"3DO Interactive Multiplayer", "3DO", "Panasonic 3DO"},
	{"Philips CD-i", "CD-i", "Philips CDI"},
	{"Magnavox Odyssey", "Odyssey"},
	{"Magnavox Odyssey 2", "Odyssey 2", "Videopac G7000"},
	{"ColecoVision", "Coleco Vision"},
	{"Intellivision", "Mattel Intellivision"},
	{"Vectrex"},
	{"Fairchild Channel F", "Channel F"},
	{"Amstrad GX4000", "GX4000"},
	{"Commodore 64", "C64"},
	{"Commodore Amiga", "Amiga"},
	{"MSX"},
	{"MSX2", "MSX 2"},
	{"ZX Spectrum", "Sinclair ZX Spectrum"},
	{"Apple II", "Apple 2"},
	{"Arcade MAME", "MAME", "Arcade"},
}

var aliasLookup map[string][]string

func init() {
	aliasLookup = make(map[string][]string, len(consoleLogoAliasGroups)*3)
	for _, group := range consoleLogoAliasGroups {
		for _, member := range group {
			key := normLogoText(member)
			if key == "" {
				continue
			}
			existing := aliasLookup[key]
			seen := make(map[string]struct{}, len(existing)+len(group))
			for _, cur := range existing {
				seen[normLogoText(cur)] = struct{}{}
			}
			for _, candidate := range group {
				normCand := normLogoText(candidate)
				if normCand == "" {
					continue
				}
				if _, dup := seen[normCand]; !dup {
					seen[normCand] = struct{}{}
					existing = append(existing, candidate)
				}
			}
			aliasLookup[key] = existing
		}
	}
}

// ConsoleLogoResolver dynamically indexes GitHub console-logo repositories, caches the
// repository directory index in LocalCache, and resolves matching PNG URLs per console.
type ConsoleLogoResolver struct {
	client      ports.HTTPDoer
	cache       ports.LocalCache
	githubToken string
	sources     []ConsoleLogoSource
	apiBaseURL  string
	rawBaseURL  string
	logger      *slog.Logger

	sf           cache.SingleFlight[[][]indexedConsoleLogo]
	mu           sync.RWMutex
	memRepos     [][]indexedConsoleLogo
	memExpiresAt time.Time
	retryAfter   time.Time
}

// NewConsoleLogoResolver builds a ConsoleLogoResolver using the supplied HTTP client and LocalCache.
func NewConsoleLogoResolver(
	client ports.HTTPDoer,
	localCache ports.LocalCache,
	githubToken string,
	logger *slog.Logger,
) *ConsoleLogoResolver {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	sourcesCopy := make([]ConsoleLogoSource, len(defaultConsoleLogoSources))
	copy(sourcesCopy, defaultConsoleLogoSources)

	return &ConsoleLogoResolver{
		client:      client,
		cache:       localCache,
		githubToken: strings.TrimSpace(githubToken),
		sources:     sourcesCopy,
		apiBaseURL:  "https://api.github.com",
		rawBaseURL:  "https://raw.githubusercontent.com",
		logger:      logger,
	}
}

// ClearCache drops the in-memory repository index and cooldown state so subsequent requests re-read LocalCache or GitHub.
func (r *ConsoleLogoResolver) ClearCache() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.memRepos = nil
	r.memExpiresAt = time.Time{}
	r.retryAfter = time.Time{}
	r.mu.Unlock()
}

// Warmup best-effort populates the console logo index in the background when cache is cold.
func (r *ConsoleLogoResolver) Warmup(ctx context.Context) {
	if r == nil {
		return
	}
	if _, ok := r.loadCatalog(ctx); !ok && r.logger != nil && ctx.Err() == nil {
		r.logger.Debug("console logo catalog warmup did not populate cache")
	}
}

// ResolveCatalog assigns matching PNG logo URLs onto consoles using the cached/GitHub logo index.
// When offline and no cached index exists, consoles are left unchanged as a graceful fallback.
func (r *ConsoleLogoResolver) ResolveCatalog(ctx context.Context, consoles []domain.ConsoleEntry) {
	if r == nil || len(consoles) == 0 {
		return
	}
	repos, ok := r.loadCatalog(ctx)
	if !ok {
		return
	}
	for i := range consoles {
		matched := r.matchConsole(consoles[i], repos)
		if matched != "" {
			u := matched
			consoles[i].Image = &u
		} else {
			consoles[i].Image = nil
		}
	}
}

func (r *ConsoleLogoResolver) loadCatalog(ctx context.Context) ([][]indexedConsoleLogo, bool) {
	now := time.Now()
	r.mu.RLock()
	if len(r.memRepos) > 0 && now.Before(r.memExpiresAt) {
		repos := r.memRepos
		r.mu.RUnlock()
		return repos, true
	}
	expiredInMem := len(r.memRepos) > 0 && !now.Before(r.memExpiresAt)
	cooldownActive := !r.retryAfter.IsZero() && now.Before(r.retryAfter)
	r.mu.RUnlock()

	if expiredInMem && r.cache != nil {
		r.mu.Lock()
		if len(r.memRepos) > 0 && !time.Now().Before(r.memExpiresAt) {
			r.memRepos = nil
			r.memExpiresAt = time.Time{}
		}
		r.mu.Unlock()
	}

	if r.cache != nil {
		var cached cachedLogoCatalog
		if r.cache.GetJSON(ctx, consoleLogosCacheNamespace, consoleLogosCacheKey, &cached) && hasIndexedLogos(cached.Repos) {
			r.mu.Lock()
			r.memRepos = cached.Repos
			r.memExpiresAt = time.Now().Add(consoleLogosMemTTL)
			r.retryAfter = time.Time{}
			r.mu.Unlock()
			return cached.Repos, true
		}
	}

	if cooldownActive || ctx.Err() != nil {
		return nil, false
	}

	repos, err := r.sf.Do(consoleLogosCacheKey, func() ([][]indexedConsoleLogo, error) {
		// Re-check memory and persistent cache once inside SingleFlight.
		r.mu.RLock()
		if len(r.memRepos) > 0 && time.Now().Before(r.memExpiresAt) {
			mem := r.memRepos
			r.mu.RUnlock()
			return mem, nil
		}
		r.mu.RUnlock()

		fetchCtx, cancel := context.WithTimeout(ctx, consoleLogosRequestTimeout)
		defer cancel()

		collected := make([][]indexedConsoleLogo, len(r.sources))
		for idx, src := range r.sources {
			if fetchCtx.Err() != nil {
				break
			}
			items, fetchErr := r.fetchRepoPNGs(fetchCtx, src)
			if fetchErr != nil {
				if r.logger != nil {
					r.logger.Debug("console logo source fetch failed", "repo", src.Repo, "error", fetchErr)
				}
				continue
			}
			collected[idx] = items
		}

		if !hasIndexedLogos(collected) {
			r.mu.Lock()
			r.retryAfter = time.Now().Add(consoleLogosRetryCooldown)
			r.mu.Unlock()
			return nil, fmt.Errorf("no console logo catalog sources available")
		}

		if r.cache != nil {
			payload := cachedLogoCatalog{
				Repos:     collected,
				FetchedAt: time.Now().Unix(),
			}
			r.cache.SetJSON(context.Background(), consoleLogosCacheNamespace, consoleLogosCacheKey, payload, consoleLogosCacheTTL)
		}

		r.mu.Lock()
		r.memRepos = collected
		r.memExpiresAt = time.Now().Add(consoleLogosMemTTL)
		r.retryAfter = time.Time{}
		r.mu.Unlock()
		return collected, nil
	})
	if err != nil {
		return nil, false
	}
	return repos, true
}

func hasIndexedLogos(repos [][]indexedConsoleLogo) bool {
	for _, repo := range repos {
		if len(repo) > 0 {
			return true
		}
	}
	return false
}

func (r *ConsoleLogoResolver) matchConsole(entry domain.ConsoleEntry, repos [][]indexedConsoleLogo) string {
	names := candidateNamesForEntry(entry)
	if len(names) == 0 {
		return ""
	}

	for _, repoFiles := range repos {
		var bestURL string
		var bestPath string
		bestScore := -1.0

		for _, file := range repoFiles {
			score := scoreLogoCandidate(file, names)
			if score < consoleLogosMinScore {
				continue
			}
			if score > bestScore || (score == bestScore && (bestPath == "" || file.Path < bestPath)) {
				bestScore = score
				bestURL = file.URL
				bestPath = file.Path
			}
		}
		if bestURL != "" {
			return bestURL
		}
	}
	return ""
}

func candidateNamesForEntry(entry domain.ConsoleEntry) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		key := normLogoText(trimmed)
		if key == "" {
			return
		}
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			out = append(out, trimmed)
		}
		if aliases, found := aliasLookup[key]; found {
			for _, alias := range aliases {
				ak := normLogoText(alias)
				if ak == "" {
					continue
				}
				if _, ok := seen[ak]; !ok {
					seen[ak] = struct{}{}
					out = append(out, alias)
				}
			}
		}
	}

	addWithSplits := func(raw string) {
		add(raw)
		if strings.Contains(raw, "/") {
			for _, part := range strings.Split(raw, "/") {
				add(part)
			}
		}
	}

	addWithSplits(entry.Name)
	for _, alias := range entry.CorrelativeNames {
		addWithSplits(alias)
	}
	return out
}

func scoreLogoCandidate(file indexedConsoleLogo, names []string) float64 {
	stem := stemWithoutExt(file.Name)
	if stem == "" {
		return -1
	}
	fileTokens := strings.Fields(stem)
	if len(fileTokens) == 0 {
		return -1
	}
	fileSet := make(map[string]struct{}, len(fileTokens))
	for _, tok := range fileTokens {
		fileSet[tok] = struct{}{}
	}

	best := -1.0
	for _, name := range names {
		targetTokens := strings.Fields(normLogoText(name))
		if len(targetTokens) == 0 {
			continue
		}
		targetSet := make(map[string]struct{}, len(targetTokens))
		subset := true
		for _, tok := range targetTokens {
			targetSet[tok] = struct{}{}
			if _, ok := fileSet[tok]; !ok {
				subset = false
				break
			}
		}
		if !subset {
			continue
		}

		unknownExtra := 0
		ignoredExtra := 0
		hasDistinct := false
		hasAlt := false
		hasOutline := false
		for tok := range fileSet {
			if _, inTarget := targetSet[tok]; inTarget {
				continue
			}
			if _, isDistinct := distincoes[tok]; isDistinct {
				hasDistinct = true
				break
			}
			if tok == "alt" || tok == "alternative" {
				hasAlt = true
			}
			if tok == "outline" {
				hasOutline = true
			}
			if _, isIgnored := extrasIgnoraveis[tok]; isIgnored {
				ignoredExtra++
			} else {
				unknownExtra++
			}
		}
		if hasDistinct {
			continue
		}

		score := 100.0 - float64(unknownExtra)*15.0 - float64(ignoredExtra)*1.5
		if len(fileSet) == len(targetSet) {
			score += 20
		}
		if hasAlt {
			score -= 12
		}
		if hasOutline {
			score -= 5
		}

		rel := file.RelPath
		if strings.Contains(rel, "color") || strings.Contains(rel, "colour") {
			score += 4
		}
		if strings.Contains(rel, "light") {
			score += 2
		}
		if strings.Contains(rel, "black & white") || strings.Contains(rel, "just white") || strings.Contains(rel, "just black") {
			score -= 6
		}
		if score > best {
			best = score
		}
	}
	return best
}

func normLogoText(s string) string {
	decomposed := norm.NFKD.String(s)
	var b strings.Builder
	b.Grow(len(decomposed))
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	cleaned := b.String()
	cleaned = strings.ReplaceAll(cleaned, "&", " and ")
	cleaned = strings.ReplaceAll(cleaned, "gameboy", "game boy")
	cleaned = strings.ReplaceAll(cleaned, "wiiu", "wii u")
	tokens := alnumTokenRe.FindAllString(cleaned, -1)
	return strings.Join(tokens, " ")
}

func stemWithoutExt(filename string) string {
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	return normLogoText(stem)
}

func (r *ConsoleLogoResolver) fetchRepoPNGs(ctx context.Context, src ConsoleLogoSource) ([]indexedConsoleLogo, error) {
	items, treeErr := r.fetchRepoPNGsViaTree(ctx, src)
	if treeErr == nil {
		return items, nil
	}
	return r.fetchRepoPNGsViaContents(ctx, src)
}

type githubTreeResponse struct {
	Truncated bool `json:"truncated"`
	Tree      []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	} `json:"tree"`
}

func (r *ConsoleLogoResolver) fetchRepoPNGsViaTree(ctx context.Context, src ConsoleLogoSource) ([]indexedConsoleLogo, error) {
	endpoint := fmt.Sprintf(
		"%s/repos/%s/git/trees/%s?recursive=1",
		strings.TrimRight(r.apiBaseURL, "/"),
		src.Repo,
		url.PathEscape(src.Branch),
	)
	var payload githubTreeResponse
	if err := r.githubGetJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}
	if payload.Truncated {
		return nil, fmt.Errorf("github git tree response truncated")
	}

	folder := strings.Trim(src.Folder, "/")
	prefix := ""
	if folder != "" {
		prefix = folder + "/"
	}

	var results []indexedConsoleLogo
	for _, node := range payload.Tree {
		if node.Type != "blob" {
			continue
		}
		if prefix != "" && !strings.HasPrefix(node.Path, prefix) {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(node.Path), ".png") {
			continue
		}
		rel := strings.ToLower(strings.Trim(strings.TrimPrefix(node.Path, prefix), "/"))
		results = append(results, indexedConsoleLogo{
			Name:    path.Base(node.Path),
			Path:    node.Path,
			URL:     rawGitHubFileURL(r.rawBaseURL, src.Repo, src.Branch, node.Path),
			Repo:    src.Repo,
			Source:  src.Name,
			RelPath: rel,
		})
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Path < results[j].Path })
	return results, nil
}

type githubContentEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Type        string `json:"type"`
	DownloadURL string `json:"download_url"`
}

func (r *ConsoleLogoResolver) fetchRepoPNGsViaContents(ctx context.Context, src ConsoleLogoSource) ([]indexedConsoleLogo, error) {
	startFolder := strings.Trim(src.Folder, "/")
	pending := []string{startFolder}
	visited := make(map[string]struct{})
	prefix := ""
	if startFolder != "" {
		prefix = startFolder + "/"
	}

	var results []indexedConsoleLogo
	successCount := 0
	var lastErr error

	for len(pending) > 0 && len(visited) < maxGitHubContentsDirs {
		if ctx.Err() != nil {
			break
		}
		dir := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if _, seen := visited[dir]; seen {
			continue
		}
		visited[dir] = struct{}{}

		endpoint := fmt.Sprintf(
			"%s/repos/%s/contents/%s?ref=%s",
			strings.TrimRight(r.apiBaseURL, "/"),
			src.Repo,
			escapeRepoPath(dir),
			url.QueryEscape(src.Branch),
		)
		var entries []githubContentEntry
		if err := r.githubGetJSON(ctx, endpoint, &entries); err != nil {
			lastErr = err
			continue
		}
		successCount++

		for _, item := range entries {
			switch item.Type {
			case "dir":
				pending = append(pending, item.Path)
			case "file":
				if !strings.HasSuffix(strings.ToLower(item.Name), ".png") {
					continue
				}
				fileURL := strings.TrimSpace(item.DownloadURL)
				if fileURL == "" {
					fileURL = rawGitHubFileURL(r.rawBaseURL, src.Repo, src.Branch, item.Path)
				}
				rel := strings.ToLower(strings.Trim(strings.TrimPrefix(item.Path, prefix), "/"))
				results = append(results, indexedConsoleLogo{
					Name:    item.Name,
					Path:    item.Path,
					URL:     fileURL,
					Repo:    src.Repo,
					Source:  src.Name,
					RelPath: rel,
				})
			}
		}
	}

	if successCount == 0 && lastErr != nil {
		return nil, lastErr
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Path < results[j].Path })
	return results, nil
}

func (r *ConsoleLogoResolver) githubGetJSON(ctx context.Context, targetURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Retrorb-ConsoleLogoFetcher/1.0")
	if r.githubToken != "" {
		req.Header.Set("Authorization", "Bearer "+r.githubToken)
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return fmt.Errorf("github api rate limit exceeded")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github api returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubCatalogBodyBytes))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dst)
}

func rawGitHubFileURL(rawBaseURL, repo, branch, filePath string) string {
	return fmt.Sprintf(
		"%s/%s/%s/%s",
		strings.TrimRight(rawBaseURL, "/"),
		strings.Trim(repo, "/"),
		url.PathEscape(branch),
		escapeRepoPath(filePath),
	)
}

func escapeRepoPath(p string) string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
