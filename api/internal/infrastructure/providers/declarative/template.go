package declarative

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"retrorb/api/internal/infrastructure/netsec"
)

// TemplateScope defines which placeholders are permitted when expanding a request template.
type TemplateScope int

const (
	// ScopeSearch allows {{query}} and {{page}} in path and query templates.
	ScopeSearch TemplateScope = iota
	// ScopeConsoleSearch allows {{query}}, {{page}}, and {{console}} in path and query templates.
	ScopeConsoleSearch
	// ScopeDetails allows only URL == "{{game_url}}".
	ScopeDetails
)

// TemplateVars carries runtime values for allowed URL placeholders.
type TemplateVars struct {
	Query   string
	Page    int
	Console string
	GameURL string
}

// RequestTemplate describes the URL components of a declarative GET or POST request.
type RequestTemplate struct {
	Method          string
	Path            string
	PagePath        string
	URL             string
	Query           map[string]string
	OmitPageOnFirst bool
}

// ExpandRequestURL expands tmpl against baseURL using component-level escaping.
// It never performs raw substitution over a full URL string before parsing.
func ExpandRequestURL(baseURL string, tmpl RequestTemplate, scope TemplateScope, vars TemplateVars) (string, error) {
	parsedBase, err := validateBaseURL(baseURL)
	if err != nil {
		return "", err
	}

	method := strings.ToUpper(strings.TrimSpace(tmpl.Method))
	if method != "" && method != "GET" && (method != "POST" || scope == ScopeDetails) {
		return "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     netsec.NormalizeHostname(parsedBase.Hostname()),
			Message:  fmt.Sprintf("unsupported request method %q", tmpl.Method),
		}
	}

	baseHost := netsec.NormalizeHostname(parsedBase.Hostname())

	if scope == ScopeDetails {
		return expandDetailsURL(baseHost, tmpl, vars)
	}

	if strings.TrimSpace(tmpl.URL) != "" {
		return "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     baseHost,
			Message:  "url template is only allowed in details requests",
		}
	}

	allowed := allowedPlaceholdersForScope(scope)

	selectedPath := tmpl.Path
	if tmpl.PagePath != "" && vars.Page > 1 {
		selectedPath = tmpl.PagePath
	}

	decodedPath, rawPath, err := expandPathTemplate(parsedBase.Path, selectedPath, allowed, vars, baseHost)
	if err != nil {
		return "", err
	}

	queryValues, err := expandQueryTemplate(tmpl.Query, allowed, vars, baseHost, tmpl.OmitPageOnFirst)
	if err != nil {
		return "", err
	}

	out := &url.URL{
		Scheme:   "https",
		Host:     parsedBase.Host,
		Path:     decodedPath,
		RawQuery: queryValues.Encode(),
	}
	if rawPath != decodedPath {
		out.RawPath = rawPath
	}

	finalURL := out.String()
	verified, verifyErr := netsec.ValidateHTTPSURL(finalURL)
	if verifyErr != nil || netsec.NormalizeHostname(verified.Hostname()) != baseHost {
		return "", &RequestError{
			Category: ErrCategoryUnsafeURL,
			Host:     baseHost,
			Message:  "expanded request URL failed host or scheme validation",
			Err:      verifyErr,
		}
	}
	return finalURL, nil
}

// ExpandConsolePath expands only {{console}} in pathTemplate against baseURL.
// It is used when compiling console_search mappings into domain.ConsoleProvider.
func ExpandConsolePath(baseURL string, pathTemplate string, consoleValue string) (string, error) {
	parsedBase, err := validateBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	baseHost := netsec.NormalizeHostname(parsedBase.Hostname())

	allowed := map[string]struct{}{"console": {}}
	decodedPath, rawPath, err := expandPathTemplate(
		parsedBase.Path,
		pathTemplate,
		allowed,
		TemplateVars{Console: consoleValue},
		baseHost,
	)
	if err != nil {
		return "", err
	}

	out := &url.URL{
		Scheme: "https",
		Host:   parsedBase.Host,
		Path:   decodedPath,
	}
	if rawPath != decodedPath {
		out.RawPath = rawPath
	}
	return out.String(), nil
}

func validateBaseURL(baseURL string) (*url.URL, error) {
	parsed, err := netsec.ValidateHTTPSURL(baseURL)
	if err != nil {
		return nil, &RequestError{
			Category: ErrCategoryRequestBuild,
			Message:  "invalid base_url",
			Err:      err,
		}
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     netsec.NormalizeHostname(parsed.Hostname()),
			Message:  "base_url must not contain query or fragment",
		}
	}
	return parsed, nil
}

func expandDetailsURL(baseHost string, tmpl RequestTemplate, vars TemplateVars) (string, error) {
	if strings.TrimSpace(tmpl.Path) != "" || len(tmpl.Query) > 0 {
		return "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     baseHost,
			Message:  "details request must use url template only",
		}
	}
	if strings.TrimSpace(tmpl.URL) != "{{game_url}}" {
		return "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     baseHost,
			Message:  "details request url must be exactly {{game_url}}",
		}
	}
	parsedGame, err := netsec.ValidateHTTPSURL(vars.GameURL)
	if err != nil {
		return "", &RequestError{
			Category: ErrCategoryUnsafeURL,
			Host:     baseHost,
			Message:  "invalid game_url",
			Err:      err,
		}
	}
	gameHost := netsec.NormalizeHostname(parsedGame.Hostname())
	if gameHost != baseHost {
		return "", &RequestError{
			Category: ErrCategoryUnsafeURL,
			Host:     gameHost,
			Message:  "game_url host does not match provider domain",
		}
	}
	return parsedGame.String(), nil
}

func allowedPlaceholdersForScope(scope TemplateScope) map[string]struct{} {
	switch scope {
	case ScopeSearch:
		return map[string]struct{}{
			"query": {},
			"page":  {},
		}
	case ScopeConsoleSearch:
		return map[string]struct{}{
			"query":   {},
			"page":    {},
			"console": {},
		}
	default:
		return map[string]struct{}{}
	}
}

func expandPathTemplate(
	basePath string,
	pathTemplate string,
	allowed map[string]struct{},
	vars TemplateVars,
	host string,
) (decodedPath string, rawPath string, err error) {
	if strings.ContainsAny(pathTemplate, "?#\\") || containsControlChars(pathTemplate) {
		return "", "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     host,
			Message:  "path template contains forbidden characters",
		}
	}

	trimmedBase := strings.TrimRight(basePath, "/")
	if pathTemplate == "" {
		if trimmedBase == "" {
			return "/", "/", nil
		}
		return trimmedBase, trimmedBase, nil
	}
	if !strings.HasPrefix(pathTemplate, "/") {
		return "", "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     host,
			Message:  "path template must start with '/'",
		}
	}

	segments := strings.Split(pathTemplate, "/")
	decodedSegs := make([]string, len(segments))
	rawSegs := make([]string, len(segments))

	for i, seg := range segments {
		if seg == "" {
			decodedSegs[i] = ""
			rawSegs[i] = ""
			continue
		}
		dec, raw, hadPlaceholder, segErr := expandSegment(seg, allowed, vars, host)
		if segErr != nil {
			return "", "", segErr
		}
		if hadPlaceholder && (dec == "." || dec == "..") {
			raw = strings.ReplaceAll(raw, ".", "%2E")
		}
		decodedSegs[i] = dec
		rawSegs[i] = raw
	}

	joinedDecoded := strings.Join(decodedSegs, "/")
	joinedRaw := strings.Join(rawSegs, "/")
	if trimmedBase != "" {
		joinedDecoded = trimmedBase + joinedDecoded
		joinedRaw = trimmedBase + joinedRaw
	}
	return joinedDecoded, joinedRaw, nil
}

func expandSegment(
	segment string,
	allowed map[string]struct{},
	vars TemplateVars,
	host string,
) (decoded string, raw string, hadPlaceholder bool, err error) {
	var decBuf strings.Builder
	var rawBuf strings.Builder

	rest := segment
	for len(rest) > 0 {
		openIdx := strings.Index(rest, "{{")
		closeIdx := strings.Index(rest, "}}")
		if closeIdx >= 0 && (openIdx < 0 || closeIdx < openIdx) {
			return "", "", false, &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  "unmatched closing placeholder delimiter in path",
			}
		}
		if openIdx < 0 {
			decBuf.WriteString(rest)
			rawBuf.WriteString(rest)
			break
		}
		if openIdx > 0 {
			literal := rest[:openIdx]
			decBuf.WriteString(literal)
			rawBuf.WriteString(literal)
		}
		afterOpen := rest[openIdx+2:]
		endRel := strings.Index(afterOpen, "}}")
		if endRel < 0 {
			return "", "", false, &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  "unclosed placeholder delimiter in path",
			}
		}
		name := afterOpen[:endRel]
		val, valErr := resolvePlaceholder(name, allowed, vars, host)
		if valErr != nil {
			return "", "", false, valErr
		}
		hadPlaceholder = true
		decBuf.WriteString(val)
		rawBuf.WriteString(url.PathEscape(val))
		rest = afterOpen[endRel+2:]
	}

	return decBuf.String(), rawBuf.String(), hadPlaceholder, nil
}

func expandQueryTemplate(
	queryTemplates map[string]string,
	allowed map[string]struct{},
	vars TemplateVars,
	host string,
	omitPageOnFirst bool,
) (url.Values, error) {
	values := url.Values{}
	for key, tmplVal := range queryTemplates {
		if key == "" || containsControlChars(key) {
			return nil, &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  "invalid query parameter name",
			}
		}
		if containsControlChars(tmplVal) {
			return nil, &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  fmt.Sprintf("query parameter %q contains control characters", key),
			}
		}
		if omitPageOnFirst && vars.Page <= 1 && strings.TrimSpace(tmplVal) == "{{page}}" {
			continue
		}
		expanded, err := expandPlainTemplate(tmplVal, allowed, vars, host)
		if err != nil {
			return nil, err
		}
		values.Set(key, expanded)
	}
	return values, nil
}

func expandPlainTemplate(
	tmpl string,
	allowed map[string]struct{},
	vars TemplateVars,
	host string,
) (string, error) {
	var buf strings.Builder
	rest := tmpl
	for len(rest) > 0 {
		openIdx := strings.Index(rest, "{{")
		closeIdx := strings.Index(rest, "}}")
		if closeIdx >= 0 && (openIdx < 0 || closeIdx < openIdx) {
			return "", &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  "unmatched closing placeholder delimiter in query",
			}
		}
		if openIdx < 0 {
			buf.WriteString(rest)
			break
		}
		if openIdx > 0 {
			buf.WriteString(rest[:openIdx])
		}
		afterOpen := rest[openIdx+2:]
		endRel := strings.Index(afterOpen, "}}")
		if endRel < 0 {
			return "", &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  "unclosed placeholder delimiter in query",
			}
		}
		name := afterOpen[:endRel]
		val, err := resolvePlaceholder(name, allowed, vars, host)
		if err != nil {
			return "", err
		}
		buf.WriteString(val)
		rest = afterOpen[endRel+2:]
	}
	return buf.String(), nil
}

func resolvePlaceholder(name string, allowed map[string]struct{}, vars TemplateVars, host string) (string, error) {
	if _, ok := allowed[name]; !ok {
		return "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     host,
			Message:  fmt.Sprintf("placeholder {{%s}} is not allowed in this context", name),
		}
	}
	switch name {
	case "query":
		return vars.Query, nil
	case "page":
		if vars.Page < 1 {
			return "", &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  "page must be a positive integer",
			}
		}
		return strconv.Itoa(vars.Page), nil
	case "console":
		if strings.TrimSpace(vars.Console) == "" {
			return "", &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     host,
				Message:  "console placeholder requires a non-empty value",
			}
		}
		return vars.Console, nil
	default:
		return "", &RequestError{
			Category: ErrCategoryRequestBuild,
			Host:     host,
			Message:  fmt.Sprintf("unknown placeholder {{%s}}", name),
		}
	}
}

func containsControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] == 127 {
			return true
		}
	}
	return false
}

// ExpandDynamicTemplate substitutes {{var_name}}, {{now_ms}}, and {{md5_now_ms}} placeholders.
func ExpandDynamicTemplate(tmpl string, vars map[string]string) string {
	if tmpl == "" || !strings.Contains(tmpl, "{{") {
		return tmpl
	}
	nowStr := strconv.FormatInt(time.Now().UnixMilli(), 10)
	sum := md5.Sum([]byte(nowStr))
	md5Str := hex.EncodeToString(sum[:])

	var out strings.Builder
	rest := tmpl
	for len(rest) > 0 {
		openIdx := strings.Index(rest, "{{")
		if openIdx < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:openIdx])
		afterOpen := rest[openIdx+2:]
		endRel := strings.Index(afterOpen, "}}")
		if endRel < 0 {
			out.WriteString(rest[openIdx:])
			break
		}
		key := strings.TrimSpace(afterOpen[:endRel])
		switch key {
		case "now_ms":
			out.WriteString(nowStr)
		case "md5_now_ms":
			out.WriteString(md5Str)
		default:
			if vars != nil {
				if val, ok := vars[key]; ok {
					out.WriteString(val)
				}
			}
		}
		rest = afterOpen[endRel+2:]
	}
	return out.String()
}

// ExpandStepRequest builds a validated HTTPS URL, query, form body, and extra headers
// for a declarative pipeline step while enforcing exact navigation-host boundaries.
func ExpandStepRequest(
	baseURL string,
	req RequestSpec,
	allowedNavHosts map[string]struct{},
	vars map[string]string,
) (targetURL string, method string, formValues url.Values, headers map[string]string, err error) {
	method = strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = "GET"
	}
	if method != "GET" && method != "POST" {
		return "", "", nil, nil, &RequestError{
			Category: ErrCategoryRequestBuild,
			Message:  fmt.Sprintf("unsupported step method %q", req.Method),
		}
	}

	rawTarget := strings.TrimSpace(req.URL)
	if rawTarget != "" {
		rawTarget = ExpandDynamicTemplate(rawTarget, vars)
	} else {
		parsedBase, baseErr := validateBaseURL(baseURL)
		if baseErr != nil {
			return "", "", nil, nil, baseErr
		}
		expandedPath := ExpandDynamicTemplate(strings.TrimSpace(req.Path), vars)
		if !strings.HasPrefix(expandedPath, "/") {
			return "", "", nil, nil, &RequestError{
				Category: ErrCategoryRequestBuild,
				Message:  "step path must start with /",
			}
		}
		rawTarget = strings.TrimRight(parsedBase.String(), "/") + expandedPath
	}

	if containsControlChars(rawTarget) || strings.Contains(rawTarget, "\\") {
		return "", "", nil, nil, &RequestError{
			Category: ErrCategoryUnsafeURL,
			Message:  "step URL contains forbidden characters",
		}
	}

	parsedTarget, parseErr := netsec.ValidateHTTPSURL(rawTarget)
	if parseErr != nil {
		return "", "", nil, nil, &RequestError{
			Category: ErrCategoryUnsafeURL,
			Message:  "step URL failed HTTPS validation",
			Err:      parseErr,
		}
	}
	host := netsec.NormalizeHostname(parsedTarget.Hostname())
	if !netsec.IsAllowedHost(host, allowedNavHosts) {
		return "", "", nil, nil, &RequestError{
			Category: ErrCategoryUnsafeURL,
			Host:     host,
			Message:  "step target host is not in allowed navigation host list",
		}
	}

	if len(req.Query) > 0 {
		q := parsedTarget.Query()
		for k, v := range req.Query {
			expandedVal := ExpandDynamicTemplate(v, vars)
			if containsControlChars(expandedVal) {
				return "", "", nil, nil, &RequestError{
					Category: ErrCategoryRequestBuild,
					Host:     host,
					Message:  fmt.Sprintf("step query parameter %q contains control characters", k),
				}
			}
			q.Set(k, expandedVal)
		}
		parsedTarget.RawQuery = q.Encode()
	}

	if len(req.Form) > 0 {
		formValues = url.Values{}
		for k, v := range req.Form {
			expandedVal := ExpandDynamicTemplate(v, vars)
			if containsControlChars(expandedVal) {
				return "", "", nil, nil, &RequestError{
					Category: ErrCategoryRequestBuild,
					Host:     host,
					Message:  fmt.Sprintf("step form parameter %q contains control characters", k),
				}
			}
			formValues.Set(k, expandedVal)
		}
	}

	if len(req.Headers) > 0 {
		headers = make(map[string]string, len(req.Headers))
		for k, v := range req.Headers {
			expandedVal := ExpandDynamicTemplate(v, vars)
			if containsControlChars(expandedVal) {
				return "", "", nil, nil, &RequestError{
					Category: ErrCategoryRequestBuild,
					Host:     host,
					Message:  fmt.Sprintf("step header %q contains control characters", k),
				}
			}
			headers[k] = expandedVal
		}
	}

	return parsedTarget.String(), method, formValues, headers, nil
}
