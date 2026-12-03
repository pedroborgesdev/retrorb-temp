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

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

var defaultAllowedProviders = map[string]string{
	"romsfun":   "romsfun.com",
	"romspure":  "romspure.cc",
	"romsgames": "www.romsgames.net",
	"wowroms":   "wowroms.com",
	"vimm":      "vimm.net",
}

var validSearchParamRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

// ProviderCatalogHost returns the expected catalog URL hostname for a registered provider.
func ProviderCatalogHost(prov ports.Provider) string {
	if ruled, ok := prov.(ports.ConsoleSearchRuleProvider); ok && ruled.CatalogHost() != "" {
		return ruled.CatalogHost()
	}
	return prov.Domain()
}

// FileRepository loads, strictly validates, and queries consoles-definitive.json.
type FileRepository struct {
	mu               sync.RWMutex
	path             string
	allowedHosts     map[string]string
	providerMappings map[string][]domain.ConsoleProvider
}

// NewFileRepository creates a repository backed by the given JSON file path using default provider hosts.
func NewFileRepository(path string) *FileRepository {
	return NewFileRepositoryForRegistry(path, nil)
}

// NewFileRepositoryForRegistry creates a repository dynamically accepting any provider registered in registry.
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
	return &FileRepository{path: path, allowedHosts: hosts}
}

// WithProviderMappings returns an immutable copy of the repository that overlays
// declarative provider console mappings onto the base catalog on every Load().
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
	}
}

// UpdateRuntime atomically replaces allowed provider hosts and declarative console overlays in-place.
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
	r.providerMappings = clonedMappings
	r.mu.Unlock()
}

// Load reads and validates the definitive console catalog from disk, applying any configured
// provider mapping overlays before final validation.
func (r *FileRepository) Load() (domain.ConsoleCatalog, error) {
	r.mu.RLock()
	path := r.path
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

	if len(hosts) == 0 {
		hosts = defaultAllowedProviders
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Não foi possível carregar o catálogo de consoles.", err)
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
	return validateCatalogWithHosts(cat, hosts)
}

func (r *FileRepository) hostsMap() map[string]string {
	if len(r.allowedHosts) > 0 {
		return r.allowedHosts
	}
	return defaultAllowedProviders
}

// ResolveConsole locates a unique console entry matching canonical or correlative names.
func (r *FileRepository) ResolveConsole(name string) (domain.ConsoleEntry, error) {
	if strings.TrimSpace(name) == "" {
		return domain.ConsoleEntry{}, domain.BadRequest("Informe o nome do console.")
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
		return domain.ConsoleEntry{}, domain.BadRequest(fmt.Sprintf("Console não encontrado: %q.", strings.TrimSpace(name)))
	}
	if len(matches) > 1 {
		return domain.ConsoleEntry{}, domain.BadRequest(fmt.Sprintf("Nome de console ambíguo: %q.", strings.TrimSpace(name)))
	}
	return matches[0], nil
}

// ParseAndValidateCatalog validates JSON structure strictly against default allowed hosts.
func ParseAndValidateCatalog(raw []byte) (domain.ConsoleCatalog, error) {
	return ParseAndValidateCatalogWithHosts(raw, defaultAllowedProviders)
}

// ParseAndValidateCatalogWithHosts validates JSON structure strictly against allowedHosts.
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
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("O catálogo de consoles possui estrutura inválida.", err)
	}
	if _, ok := top["consoles"]; !ok {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("O catálogo de consoles possui estrutura inválida.", nil)
	}

	var catalog domain.ConsoleCatalog
	if err := json.Unmarshal(raw, &catalog); err != nil || catalog.Consoles == nil {
		return domain.ConsoleCatalog{}, domain.ServiceUnavailable("O catálogo de consoles possui estrutura inválida.", err)
	}
	return catalog, nil
}

func validateCatalogWithHosts(catalog domain.ConsoleCatalog, allowedHosts map[string]string) (domain.ConsoleCatalog, error) {
	if len(allowedHosts) == 0 {
		allowedHosts = defaultAllowedProviders
	}

	for _, entry := range catalog.Consoles {
		if strings.TrimSpace(entry.Name) == "" || len(entry.CorrelativeNames) == 0 || entry.Providers == nil {
			return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Um console do catálogo possui valores inválidos.", nil)
		}
		for _, alias := range entry.CorrelativeNames {
			if strings.TrimSpace(alias) == "" {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Um console do catálogo possui valores inválidos.", nil)
			}
		}
		for _, prov := range entry.Providers {
			expectedHost, ok := allowedHosts[prov.Name]
			if !ok {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Provedor desconhecido no catálogo.", nil)
			}
			if strings.TrimSpace(prov.ConsoleName) == "" {
				return domain.ConsoleCatalog{}, domain.ServiceUnavailable("Um provedor do catálogo possui valores inválidos.", nil)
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
			return domain.ServiceUnavailable("Console canônico vazio no overlay de provedores.", nil)
		}
		matches := canonicalIndex[NormalizeName(canonical)]
		if len(matches) == 0 {
			return domain.ServiceUnavailable(fmt.Sprintf("Console canônico não encontrado no catálogo: %q.", canonical), nil)
		}
		if len(matches) > 1 {
			return domain.ServiceUnavailable(fmt.Sprintf("Console canônico ambíguo no catálogo: %q.", canonical), nil)
		}
		idx := matches[0]
		entry := &catalog.Consoles[idx]

		seen := make(map[string]struct{}, len(entry.Providers)+len(mappings[canonical]))
		for _, existing := range entry.Providers {
			seen[existing.Name] = struct{}{}
		}
		for _, prov := range mappings[canonical] {
			if _, exists := seen[prov.Name]; exists {
				return domain.ServiceUnavailable(
					fmt.Sprintf("Mapeamento duplicado ou colisão do provedor %q no console %q.", prov.Name, canonical),
					nil,
				)
			}
			seen[prov.Name] = struct{}{}
			entry.Providers = append(entry.Providers, cloneConsoleProvider(prov))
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

// PreparedRequest describes an expanded URL and query parameters for a catalog provider fetch.
type PreparedRequest struct {
	URL               string
	Params            map[string]string
	UnpaginatedSearch bool
	PageParam         string
	PaginationMode    string
}

// PrepareProviderRequest computes the concrete request URL and params using default allowed provider hosts.
func PrepareProviderRequest(prov domain.ConsoleProvider, page int, query string) (PreparedRequest, error) {
	expectedHost, ok := defaultAllowedProviders[prov.Name]
	if !ok {
		return PreparedRequest{}, domain.ServiceUnavailable("Provedor desconhecido no catálogo.", nil)
	}
	return PrepareProviderRequestWithHost(prov, expectedHost, page, query)
}

// PrepareProviderRequestWithHost computes the concrete request URL and params validated against expectedHost.
func PrepareProviderRequestWithHost(prov domain.ConsoleProvider, expectedHost string, page int, query string) (PreparedRequest, error) {
	if page < 1 {
		return PreparedRequest{}, domain.BadRequest("A página deve ser um inteiro positivo.")
	}
	if expectedHost == "" {
		return PreparedRequest{}, domain.ServiceUnavailable("Provedor desconhecido no catálogo.", nil)
	}
	if prov.Consult.Method != "GET" {
		return PreparedRequest{}, domain.ServiceUnavailable("A consulta do provedor é inválida.", nil)
	}
	if !isValidCatalogURL(prov.Consult.URL, expectedHost) {
		return PreparedRequest{}, domain.ServiceUnavailable(fmt.Sprintf("A URL de consulta do %s é inválida.", prov.Name), nil)
	}
	if prov.Consult.Params == nil {
		return PreparedRequest{}, domain.ServiceUnavailable("Os parâmetros de consulta são inválidos.", nil)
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
			return PreparedRequest{}, domain.ServiceUnavailable("O modelo de paginação é inválido.", nil)
		}
		if page > 1 {
			targetURL = strings.ReplaceAll(tmpl, "{page}", fmt.Sprintf("%d", page))
		}
	case "query":
		pageParam := prov.Consult.Pagination.PageParam
		if pageParam == "" {
			return PreparedRequest{}, domain.ServiceUnavailable("O parâmetro de paginação é inválido.", nil)
		}
		if page > 1 {
			params[pageParam] = fmt.Sprintf("%d", page)
		}
	default:
		return PreparedRequest{}, domain.ServiceUnavailable("O modo de paginação é inválido.", nil)
	}

	var unpaginatedSearch bool
	if prov.Consult.Search != nil {
		if !validSearchParamRe.MatchString(prov.Consult.Search.Param) {
			return PreparedRequest{}, domain.ServiceUnavailable("A configuração de busca do provedor é inválida.", nil)
		}
		if prov.Consult.Search.URL != "" && !isValidCatalogURL(prov.Consult.Search.URL, expectedHost) {
			return PreparedRequest{}, domain.ServiceUnavailable(fmt.Sprintf("A URL de consulta do %s é inválida.", prov.Name), nil)
		}
		if prov.Consult.Search.Paginated != nil && !*prov.Consult.Search.Paginated {
			unpaginatedSearch = query != ""
		}
	}

	if query != "" {
		if prov.Consult.Search == nil {
			return PreparedRequest{}, domain.ServiceUnavailable("O provedor não possui configuração de busca por título.", nil)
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

// NormalizeName collapses whitespace runs and folds case for alias comparisons.
func NormalizeName(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

// MatchesAnyName reports whether normalizedTarget matches the console's canonical name or any alias.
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
