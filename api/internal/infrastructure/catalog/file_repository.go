package catalog

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

var defaultAllowedProviders = map[string]string{
	"romsfun":   "romsfun.com",
	"romspure":  "romspure.cc",
	"romsgames": "www.romsgames.net",
	"wowroms":   "wowroms.com",
	"vimm":      "vimm.net",
}

var validSearchParamRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

func ProviderCatalogHost(prov ports.Provider) string {
	if ruled, ok := prov.(ports.ConsoleSearchRuleProvider); ok && ruled.CatalogHost() != "" {
		return ruled.CatalogHost()
	}
	return prov.Domain()
}

type FileRepository struct {
	mu               sync.RWMutex
	path             string
	allowedHosts     map[string]string
	providerMappings map[string][]domain.ConsoleProvider
	aliases          map[string]string
	runtimeGen       uint64
	cachedCatalog    domain.ConsoleCatalog
	cachedModTime    time.Time
	cachedSize       int64
	cachedValid      bool
}

func NewFileRepository(path string) *FileRepository {
	return NewFileRepositoryForRegistry(path, nil)
}

func NewFileRepositoryForRegistry(path string, registry ports.ProviderRegistry) *FileRepository {
	hosts := make(map[string]string, len(defaultAllowedProviders)+4)
	for k, v := range defaultAllowedProviders {
		hosts[k] = v
	}
	if registry != nil {
		for _, prov := range registry.All() {
			hosts[prov.ID()] = ProviderCatalogHost(prov)
		}
	}
	return &FileRepository{path: path, allowedHosts: hosts, aliases: catalogAliases(registry)}
}

func (r *FileRepository) WithProviderMappings(mappings map[string][]domain.ConsoleProvider) *FileRepository {
	hostsCopy := make(map[string]string, len(r.allowedHosts))
	for k, v := range r.allowedHosts {
		hostsCopy[k] = v
	}

	merged := make(map[string][]domain.ConsoleProvider, len(r.providerMappings)+len(mappings))
	for canonical, list := range r.providerMappings {
		cloned := make([]domain.ConsoleProvider, len(list))
		for i, p := range list {
			cloned[i] = cloneConsoleProvider(p)
		}
		merged[canonical] = cloned
	}
	for canonical, list := range mappings {
		dst := merged[canonical]
		for _, p := range list {
			dst = append(dst, cloneConsoleProvider(p))
		}
		merged[canonical] = dst
	}

	return &FileRepository{
		path:             r.path,
		allowedHosts:     hostsCopy,
		providerMappings: merged,
		aliases:          r.aliases,
	}
}

func (r *FileRepository) UpdateRuntime(registry ports.ProviderRegistry, mappings map[string][]domain.ConsoleProvider) {
	hosts := make(map[string]string, len(defaultAllowedProviders)+4)
	for k, v := range defaultAllowedProviders {
		hosts[k] = v
	}
	if registry != nil {
		for _, prov := range registry.All() {
			hosts[prov.ID()] = ProviderCatalogHost(prov)
		}
	}
	clonedMappings := make(map[string][]domain.ConsoleProvider, len(mappings))
	for canonical, list := range mappings {
		cloned := make([]domain.ConsoleProvider, len(list))
		for i, p := range list {
			cloned[i] = cloneConsoleProvider(p)
		}
		clonedMappings[canonical] = cloned
	}

	r.mu.Lock()
	r.allowedHosts = hosts
	r.aliases = catalogAliases(registry)
	r.providerMappings = clonedMappings
	r.runtimeGen++
	r.cachedValid = false
	r.cachedCatalog = domain.ConsoleCatalog{}
	r.mu.Unlock()
}

func cloneConsoleCatalog(cat domain.ConsoleCatalog) domain.ConsoleCatalog {
	if len(cat.Consoles) == 0 {
		return domain.ConsoleCatalog{Consoles: append([]domain.ConsoleEntry(nil), cat.Consoles...)}
	}
	consoles := make([]domain.ConsoleEntry, len(cat.Consoles))
	for i, entry := range cat.Consoles {
		cloned := entry
		if entry.Image != nil {
			img := *entry.Image
			cloned.Image = &img
		}
		if entry.CorrelativeNames != nil {
			cloned.CorrelativeNames = append([]string(nil), entry.CorrelativeNames...)
		}
		if entry.Providers != nil {
			provs := make([]domain.ConsoleProvider, len(entry.Providers))
			for j, p := range entry.Providers {
				provs[j] = cloneConsoleProvider(p)
			}
			cloned.Providers = provs
		}
		consoles[i] = cloned
	}
	return domain.ConsoleCatalog{Consoles: consoles}
}

func (r *FileRepository) Load() (domain.ConsoleCatalog, error) {
	r.mu.RLock()
	path := r.path
	gen := r.runtimeGen
	info, statErr := os.Stat(path)
	if statErr == nil && r.cachedValid && info.ModTime().Equal(r.cachedModTime) && info.Size() == r.cachedSize {
		cached := cloneConsoleCatalog(r.cachedCatalog)
		r.mu.RUnlock()
		return cached, nil
	}
	aliases := make(map[string]string, len(r.aliases))
	for id, source := range r.aliases {
		aliases[id] = source
	}
	hosts := make(map[string]string, len(r.allowedHosts))
	for k, v := range r.allowedHosts {
		hosts[k] = v
	}
	mappings := make(map[string][]domain.ConsoleProvider, len(r.providerMappings))
	for canonical, list := range r.providerMappings {
		cloned := make([]domain.ConsoleProvider, len(list))
		for i, p := range list {
			cloned[i] = cloneConsoleProvider(p)
		}
		mappings[canonical] = cloned
	}
	r.mu.RUnlock()

	if statErr != nil {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Could not load console catalog.", statErr)
	}
	if len(hosts) == 0 {
		hosts = defaultAllowedProviders
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Could not load console catalog.", err)
	}
	cat, err := parseCatalogJSON(raw)
	if err != nil {
		return domain.ConsoleCatalog{}, err
	}
	if len(mappings) > 0 {
		if err := applyProviderMappings(&cat, mappings); err != nil {
			return domain.ConsoleCatalog{}, err
		}
	}
	if err := applyCatalogAliases(&cat, aliases, hosts); err != nil {
		return domain.ConsoleCatalog{}, err
	}
	validated, err := validateCatalogWithHosts(cat, hosts)
	if err != nil {
		return domain.ConsoleCatalog{}, err
	}

	r.mu.Lock()
	if r.runtimeGen == gen {
		r.cachedCatalog = cloneConsoleCatalog(validated)
		r.cachedModTime = info.ModTime()
		r.cachedSize = info.Size()
		r.cachedValid = true
	}
	r.mu.Unlock()

	return validated, nil
}

func (r *FileRepository) ResolveConsole(name string) (domain.ConsoleEntry, error) {
	if strings.TrimSpace(name) == "" {
		return domain.ConsoleEntry{}, domain.BadRequest("Provide the console name.")
	}
	catalog, err := r.Load()
	if err != nil {
		return domain.ConsoleEntry{}, err
	}
	searched := NormalizeName(name)
	matches := make([]domain.ConsoleEntry, 0, 1)
	for _, entry := range catalog.Consoles {
		if MatchesAnyName(entry, searched) {
			matches = append(matches, entry)
		}
	}
	if len(matches) == 0 {
		return domain.ConsoleEntry{}, domain.BadRequest(fmt.Sprintf("Console not found: %q.", strings.TrimSpace(name)))
	}
	if len(matches) > 1 {
		return domain.ConsoleEntry{}, domain.BadRequest(fmt.Sprintf("Ambiguous console name: %q.", strings.TrimSpace(name)))
	}
	return matches[0], nil
}

func ParseAndValidateCatalogWithHosts(raw []byte, allowedHosts map[string]string) (domain.ConsoleCatalog, error) {
	catalog, err := parseCatalogJSON(raw)
	if err != nil {
		return domain.ConsoleCatalog{}, err
	}
	return validateCatalogWithHosts(catalog, allowedHosts)
}

func parseCatalogJSON(raw []byte) (domain.ConsoleCatalog, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || len(top) != 1 {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Console catalog has invalid structure.", err)
	}
	consolesRaw, ok := top["consoles"]
	if !ok {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Console catalog has invalid structure.", nil)
	}

	var names []string
	if err := json.Unmarshal(consolesRaw, &names); err == nil && names != nil {
		seen := make(map[string]struct{}, len(names))
		consoles := make([]domain.ConsoleEntry, 0, len(names))
		for _, rawName := range names {
			trimmed := strings.TrimSpace(rawName)
			if trimmed == "" {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable("A catalog console entry has invalid values.", nil)
			}
			key := NormalizeName(trimmed)
			if _, dup := seen[key]; dup {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable(fmt.Sprintf("Duplicate console in catalog: %q.", trimmed), nil)
			}
			seen[key] = struct{}{}
			consoles = append(consoles, domain.ConsoleEntry{
				Name:             trimmed,
				Image:            nil,
				CorrelativeNames: []string{trimmed},
				Providers:        []domain.ConsoleProvider{},
			})
		}
		return domain.ConsoleCatalog{Consoles: consoles}, nil
	}

	var consoles []domain.ConsoleEntry
	if err := json.Unmarshal(consolesRaw, &consoles); err != nil || consoles == nil {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Console catalog has invalid structure.", err)
	}
	seen := make(map[string]struct{}, len(consoles))
	for i := range consoles {
		trimmed := strings.TrimSpace(consoles[i].Name)
		if trimmed == "" {
			return domain.ConsoleCatalog{}, domain.ServiceUnavailable("A catalog console entry has invalid values.", nil)
		}
		key := NormalizeName(trimmed)
		if _, dup := seen[key]; dup {
			return domain.ConsoleCatalog{}, domain.ServiceUnavailable(fmt.Sprintf("Duplicate console in catalog: %q.", trimmed), nil)
		}
		seen[key] = struct{}{}
		consoles[i].Name = trimmed
		if consoles[i].Image != nil {
			img := strings.TrimSpace(*consoles[i].Image)
			if img == "" {
				consoles[i].Image = nil
			} else {
				consoles[i].Image = &img
			}
		}
		if len(consoles[i].CorrelativeNames) == 0 {
			consoles[i].CorrelativeNames = []string{trimmed}
		}
		if consoles[i].Providers == nil {
			consoles[i].Providers = []domain.ConsoleProvider{}
		}
	}
	return domain.ConsoleCatalog{Consoles: consoles}, nil
}

func validateCatalogWithHosts(catalog domain.ConsoleCatalog, allowedHosts map[string]string) (domain.ConsoleCatalog, error) {
	if len(allowedHosts) == 0 {
		allowedHosts = defaultAllowedProviders
	}

	for _, entry := range catalog.Consoles {
		if strings.TrimSpace(entry.Name) == "" || len(entry.CorrelativeNames) == 0 || entry.Providers == nil {
			return domain.ConsoleCatalog{}, domain.ServiceUnavailable("A catalog console entry has invalid values.", nil)
		}
		for _, alias := range entry.CorrelativeNames {
			if strings.TrimSpace(alias) == "" {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable("A catalog console entry has invalid values.", nil)
			}
		}
		for _, prov := range entry.Providers {
			expectedHost, ok := allowedHosts[prov.Name]
			if !ok {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Unknown provider in catalog.", nil)
			}
			if strings.TrimSpace(prov.ConsoleName) == "" {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable("A catalog provider entry has invalid values.", nil)
			}
			if _, err := PrepareProviderRequestWithHost(prov, expectedHost, 1, ""); err != nil {
				return domain.ConsoleCatalog{}, err
			}
		}
	}
	return catalog, nil
}

func applyProviderMappings(catalog *domain.ConsoleCatalog, mappings map[string][]domain.ConsoleProvider) error {
	canonicalIndex := make(map[string][]int, len(catalog.Consoles))
	for i, entry := range catalog.Consoles {
		key := NormalizeName(entry.Name)
		canonicalIndex[key] = append(canonicalIndex[key], i)
	}

	keys := make([]string, 0, len(mappings))
	for canonical := range mappings {
		keys = append(keys, canonical)
	}
	sort.Strings(keys)

	for _, canonical := range keys {
		if strings.TrimSpace(canonical) == "" {
			return domain.ServiceUnavailable("Empty canonical console in provider overlay.", nil)
		}
		matches := canonicalIndex[NormalizeName(canonical)]
		if len(matches) == 0 {
			return domain.ServiceUnavailable(fmt.Sprintf("Canonical console not found in catalog: %q.", canonical), nil)
		}
		if len(matches) > 1 {
			return domain.ServiceUnavailable(fmt.Sprintf("Ambiguous canonical console in catalog: %q.", canonical), nil)
		}
		idx := matches[0]
		entry := &catalog.Consoles[idx]

		seen := make(map[string]struct{}, len(entry.Providers)+len(mappings[canonical]))
		for _, existing := range entry.Providers {
			seen[existing.Name] = struct{}{}
		}
		seenAliases := make(map[string]struct{}, len(entry.CorrelativeNames)+len(mappings[canonical])+1)
		if key := NormalizeName(entry.Name); key != "" {
			seenAliases[key] = struct{}{}
		}
		for _, alias := range entry.CorrelativeNames {
			if key := NormalizeName(alias); key != "" {
				seenAliases[key] = struct{}{}
			}
		}
		for _, prov := range mappings[canonical] {
			if _, exists := seen[prov.Name]; exists {
				return domain.ServiceUnavailable(
					fmt.Sprintf("Duplicate mapping or provider collision for %q in console %q.", prov.Name, canonical),
					nil,
				)
			}
			seen[prov.Name] = struct{}{}
			entry.Providers = append(entry.Providers, cloneConsoleProvider(prov))
			if alias := strings.TrimSpace(prov.ConsoleName); alias != "" {
				if key := NormalizeName(alias); key != "" {
					if _, hasAlias := seenAliases[key]; !hasAlias {
						seenAliases[key] = struct{}{}
						entry.CorrelativeNames = append(entry.CorrelativeNames, alias)
					}
				}
			}
		}
	}
	return nil
}

func cloneConsoleProvider(p domain.ConsoleProvider) domain.ConsoleProvider {
	cloned := p
	if p.Consult.Params != nil {
		params := make(map[string]string, len(p.Consult.Params))
		for k, v := range p.Consult.Params {
			params[k] = v
		}
		cloned.Consult.Params = params
	}
	if p.Consult.Search != nil {
		s := *p.Consult.Search
		if p.Consult.Search.Paginated != nil {
			v := *p.Consult.Search.Paginated
			s.Paginated = &v
		}
		cloned.Consult.Search = &s
	}
	return cloned
}

type PreparedRequest struct {
	URL               string
	Params            map[string]string
	UnpaginatedSearch bool
	PageParam         string
	PaginationMode    string
}

func PrepareProviderRequestWithHost(prov domain.ConsoleProvider, expectedHost string, page int, query string) (PreparedRequest, error) {
	if page < 1 {
		return PreparedRequest{}, domain.BadRequest("Page must be a positive integer.")
	}
	if expectedHost == "" {
		return PreparedRequest{}, domain.ServiceUnavailable("Unknown provider in catalog.", nil)
	}
	if prov.Consult.Method != "GET" {
		return PreparedRequest{}, domain.ServiceUnavailable("Provider query method is invalid.", nil)
	}
	if !isValidCatalogURL(prov.Consult.URL, expectedHost) {
		return PreparedRequest{}, domain.ServiceUnavailable(fmt.Sprintf("Query URL for %s is invalid.", prov.Name), nil)
	}
	if prov.Consult.Params == nil {
		return PreparedRequest{}, domain.ServiceUnavailable("Query parameters are invalid.", nil)
	}

	targetURL := prov.Consult.URL
	params := make(map[string]string, len(prov.Consult.Params)+2)
	for k, v := range prov.Consult.Params {
		params[k] = v
	}

	mode := prov.Consult.Pagination.Mode
	switch mode {
	case "path":
		tmpl := prov.Consult.Pagination.URLTemplate
		if !isValidCatalogURL(tmpl, expectedHost) || !strings.Contains(tmpl, "{page}") {
			return PreparedRequest{}, domain.ServiceUnavailable("Pagination template is invalid.", nil)
		}
		if page > 1 {
			targetURL = strings.ReplaceAll(tmpl, "{page}", fmt.Sprintf("%d", page))
		}
	case "query":
		pageParam := prov.Consult.Pagination.PageParam
		if pageParam == "" {
			return PreparedRequest{}, domain.ServiceUnavailable("Pagination parameter is invalid.", nil)
		}
		if page > 1 {
			params[pageParam] = fmt.Sprintf("%d", page)
		}
	default:
		return PreparedRequest{}, domain.ServiceUnavailable("Pagination mode is invalid.", nil)
	}

	var unpaginatedSearch bool
	if prov.Consult.Search != nil {
		if !validSearchParamRe.MatchString(prov.Consult.Search.Param) {
			return PreparedRequest{}, domain.ServiceUnavailable("Provider search configuration is invalid.", nil)
		}
		if prov.Consult.Search.URL != "" && !isValidCatalogURL(prov.Consult.Search.URL, expectedHost) {
			return PreparedRequest{}, domain.ServiceUnavailable(fmt.Sprintf("Query URL for %s is invalid.", prov.Name), nil)
		}
		if prov.Consult.Search.Paginated != nil && !*prov.Consult.Search.Paginated {
			unpaginatedSearch = query != ""
		}
	}

	if query != "" {
		if prov.Consult.Search == nil {
			return PreparedRequest{}, domain.ServiceUnavailable("Provider has no title search configuration.", nil)
		}
		if prov.Consult.Search.URL != "" {
			targetURL = prov.Consult.Search.URL
			params = make(map[string]string, 1)
		}
		params[prov.Consult.Search.Param] = query
	}

	return PreparedRequest{
		URL:               targetURL,
		Params:            params,
		UnpaginatedSearch: unpaginatedSearch,
		PageParam:         prov.Consult.Pagination.PageParam,
		PaginationMode:    mode,
	}, nil
}

func isValidCatalogURL(raw, expectedHost string) bool {
	if raw == "" {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return parsed.Scheme == "https" &&
		parsed.Hostname() == expectedHost &&
		parsed.User == nil &&
		parsed.Port() == ""
}

func NormalizeName(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func MatchesAnyName(entry domain.ConsoleEntry, normalizedTarget string) bool {
	if NormalizeName(entry.Name) == normalizedTarget {
		return true
	}
	for _, alias := range entry.CorrelativeNames {
		if NormalizeName(alias) == normalizedTarget {
			return true
		}
	}
	return false
}

func catalogAliases(registry ports.ProviderRegistry) map[string]string {
	aliases := make(map[string]string)
	if registry != nil {
		for _, p := range registry.All() {
			if alias, ok := p.(ports.CatalogSourceProvider); ok && alias.CatalogSource() != "" {
				aliases[p.ID()] = alias.CatalogSource()
			}
		}
	}
	return aliases
}

func applyCatalogAliases(cat *domain.ConsoleCatalog, aliases, hosts map[string]string) error {
	ids := make([]string, 0, len(aliases))
	for id, source := range aliases {
		if hosts[id] == "" || hosts[id] != hosts[source] {
			return domain.ServiceUnavailable("Catalog variant must use the same domain as the original source.", nil)
		}
		if _, chained := aliases[source]; chained {
			return domain.ServiceUnavailable("Chained catalog aliases are not allowed.", nil)
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for i := range cat.Consoles {
		entry := &cat.Consoles[i]
		original := append([]domain.ConsoleProvider(nil), entry.Providers...)
		for _, id := range ids {
			exists := false
			for _, p := range original {
				if p.Name == id {
					exists = true
				}
			}
			if exists {
				continue
			}
			for _, p := range original {
				if p.Name == aliases[id] {
					clone := cloneConsoleProvider(p)
					clone.Name = id
					entry.Providers = append(entry.Providers, clone)
				}
			}
		}
	}
	return nil
}
