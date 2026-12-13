package declarative

import (
	"bytes"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/htmlutil"
)

type extractContext struct {
	root        *goquery.Selection
	htmlBody    string
	jsonPayload any
	jsonLoaded  bool
	jsonLDGame  map[string]any
	jsonLDAll   []any
	jsonLDReady bool
	pageURL     *url.URL
	vars        map[string]string
	budget      *docBudget
}

func newHTMLExtractContext(doc *goquery.Document, htmlBody string, pageURL *url.URL, vars map[string]string, budget *docBudget) *extractContext {
	var root *goquery.Selection
	if doc != nil {
		root = doc.Selection
	}
	return &extractContext{
		root:     root,
		htmlBody: htmlBody,
		pageURL:  pageURL,
		vars:     vars,
		budget:   budget,
	}
}

func (c *extractContext) withRoot(root *goquery.Selection) *extractContext {
	if c == nil {
		return &extractContext{root: root}
	}
	clone := *c
	clone.root = root
	return &clone
}

func (c *extractContext) ensureJSONLD() (map[string]any, []any) {
	if c.jsonLDReady {
		return c.jsonLDGame, c.jsonLDAll
	}
	c.jsonLDReady = true
	if c.root == nil {
		return nil, nil
	}
	c.root.Find(`script[type="application/ld+json"]`).Each(func(_ int, sel *goquery.Selection) {
		raw := strings.TrimSpace(stdhtml.UnescapeString(sel.Text()))
		if raw == "" {
			return
		}
		var payload any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			return
		}
		c.jsonLDAll = append(c.jsonLDAll, payload)
		if c.jsonLDGame == nil {
			c.jsonLDGame = findVideoGameObject(payload)
		}
	})
	return c.jsonLDGame, c.jsonLDAll
}

func (c *extractContext) ensureJSON() (any, bool) {
	if c.jsonLoaded {
		return c.jsonPayload, c.jsonPayload != nil
	}
	c.jsonLoaded = true
	if strings.TrimSpace(c.htmlBody) == "" {
		return nil, false
	}
	var payload any
	if err := json.Unmarshal([]byte(c.htmlBody), &payload); err != nil {
		return nil, false
	}
	c.jsonPayload = payload
	return c.jsonPayload, true
}

func findVideoGameObject(payload any) map[string]any {
	switch typed := payload.(type) {
	case []any:
		for _, item := range typed {
			if found := findVideoGameObject(item); found != nil {
				return found
			}
		}
	case map[string]any:
		if hasTypeValue(typed["@type"], "VideoGame") {
			return typed
		}
		if graph, ok := typed["@graph"]; ok {
			if found := findVideoGameObject(graph); found != nil {
				return found
			}
		}
	}
	return nil
}

func hasTypeValue(raw any, target string) bool {
	switch t := raw.(type) {
	case string:
		return strings.EqualFold(strings.TrimSpace(t), target)
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok && strings.EqualFold(strings.TrimSpace(s), target) {
				return true
			}
		}
	}
	return false
}

// ExtractSearchResults parses search result items from htmlBody using manifest.Search.Results.
// Zero matched nodes is a valid empty result. If matched nodes > 0 and every row fails required fields,
// ExtractSearchResults returns a CategoryExtractRequiredField error.
func ExtractSearchResults(m Manifest, htmlBody, effectiveURL string) ([]domain.SearchResult, error) {
	return extractSearchResultsWithBudget(m, htmlBody, effectiveURL, MaxDocumentBudgetBytes)
}

func extractSearchResultsWithBudget(m Manifest, htmlBody, effectiveURL string, budgetBytes int) ([]domain.SearchResult, error) {
	pageURL, err := parseEffectivePageURL(effectiveURL, m.Provider.BaseURL)
	if err != nil {
		return nil, err
	}
	col := m.Search.Results
	scopedHTML := sliceAfterText(htmlBody, col.AfterText)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(scopedHTML))
	if err != nil {
		return nil, &Error{
			Category: CategoryExtractRequiredField,
			Message:  "failed to parse search HTML",
			Err:      err,
		}
	}

	budget := newDocBudget(budgetBytes)
	maxItems := col.MaxItems
	if maxItems <= 0 {
		maxItems = DefaultSearchItems
	}
	if maxItems > MaxSearchItems {
		maxItems = MaxSearchItems
	}

	navHosts := hostSet([]string{m.Provider.Domain})
	imgHosts := hostSet(m.EffectiveImageHosts())

	nodes := doc.Find(col.Selector)
	totalMatched := nodes.Length()
	if totalMatched == 0 {
		return []domain.SearchResult{}, nil
	}

	baseCtx := newHTMLExtractContext(doc, scopedHTML, pageURL, nil, budget)
	results := make([]domain.SearchResult, 0, min(totalMatched, maxItems))
	var fatalErr error

	nodes.EachWithBreak(func(i int, item *goquery.Selection) bool {
		if i >= maxItems {
			return false
		}
		itemCtx := baseCtx.withRoot(item)
		res, keep, err := extractSearchItem(itemCtx, col, navHosts, imgHosts, m.Network.AllowAnyPublicImageHost)
		if err != nil {
			fatalErr = err
			return false
		}
		if keep {
			results = append(results, res)
		}
		return true
	})

	if fatalErr != nil {
		return nil, fatalErr
	}
	if totalMatched > 0 && len(results) == 0 {
		return nil, &Error{
			Category: CategoryExtractRequiredField,
			Field:    "search.results",
			Message:  "all matched search result rows failed required field extraction",
		}
	}
	return results, nil
}

// ExtractHasNextPage evaluates search.pagination.next against htmlBody.
func ExtractHasNextPage(m Manifest, htmlBody, effectiveURL string) bool {
	if m.Search.Unpaginated || m.Search.Pagination == nil || m.Search.Pagination.Next == nil {
		return false
	}
	pageURL, err := parseEffectivePageURL(effectiveURL, m.Provider.BaseURL)
	if err != nil {
		return false
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlBody))
	if err != nil {
		return false
	}
	ctx := newHTMLExtractContext(doc, htmlBody, pageURL, nil, newDocBudget(MaxDocumentBudgetBytes))
	val, found, err := extractSingleStringCtx(ctx, *m.Search.Pagination.Next)
	return err == nil && found && strings.TrimSpace(val) != ""
}

// ExtractGameDetails parses game metadata and downloads from htmlBody using manifest.Details.
func ExtractGameDetails(m Manifest, htmlBody, effectiveURL string) (domain.GameDetails, error) {
	return extractGameDetailsWithBudget(m, htmlBody, effectiveURL, MaxDocumentBudgetBytes)
}

func extractGameDetailsWithBudget(m Manifest, htmlBody, effectiveURL string, budgetBytes int) (domain.GameDetails, error) {
	pageURL, err := parseEffectivePageURL(effectiveURL, m.Provider.BaseURL)
	if err != nil {
		return domain.GameDetails{}, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlBody))
	if err != nil {
		return domain.GameDetails{}, &Error{
			Category: CategoryExtractRequiredField,
			Message:  "failed to parse details HTML",
			Err:      err,
		}
	}

	budget := newDocBudget(budgetBytes)
	ctx := newHTMLExtractContext(doc, htmlBody, pageURL, map[string]string{"game_url": pageURL.String()}, budget)
	imgHosts := hostSet(m.EffectiveImageHosts())
	dlHosts := hostSet(m.EffectiveDownloadHosts())

	details := domain.GameDetails{
		Regions:     []string{},
		Screenshots: []string{},
		Downloads:   []domain.DownloadDetails{},
	}

	for name, spec := range m.Details.Fields {
		switch name {
		case "name":
			ptr, err := extractDetailsStringField(ctx, name, spec)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.Name = ptr
		case "console":
			ptr, err := extractDetailsStringField(ctx, name, spec)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.Console = ptr
		case "description":
			ptr, err := extractDetailsStringField(ctx, name, spec)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.Description = ptr
		case "release_date":
			ptr, err := extractDetailsStringField(ctx, name, spec)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.ReleaseDate = ptr
		case "publisher":
			ptr, err := extractDetailsStringField(ctx, name, spec)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.Publisher = ptr
		case "icon":
			ptr, err := extractDetailsURLField(ctx, name, spec, imgHosts, m.Network.AllowAnyPublicImageHost)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.Icon = ptr
		case "reviews_count":
			ptr, err := extractDetailsIntField(ctx, name, spec)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.ReviewsCount = ptr
		case "stars_rate":
			ptr, err := extractDetailsFloatField(ctx, name, spec)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.StarsRate = ptr
		case "regions":
			vals, err := extractListStrings(ctx, name, spec, MaxRegions, nil, false)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.Regions = vals
		case "screenshots":
			vals, err := extractListStrings(ctx, name, spec, MaxImageItems, imgHosts, m.Network.AllowAnyPublicImageHost)
			if err != nil {
				return domain.GameDetails{}, err
			}
			details.Screenshots = vals
		}
	}

	if m.Details.Downloads != nil {
		col := *m.Details.Downloads
		maxItems := col.MaxItems
		if maxItems <= 0 {
			maxItems = DefaultDownloadItems
		}
		if maxItems > MaxDownloadItems {
			maxItems = MaxDownloadItems
		}

		scopedHTML := sliceAfterText(htmlBody, col.AfterText)
		scopedDoc := doc
		if col.AfterText != "" {
			if parsed, parseErr := goquery.NewDocumentFromReader(strings.NewReader(scopedHTML)); parseErr == nil {
				scopedDoc = parsed
			}
		}

		nodes := scopedDoc.Find(col.Selector)
		totalMatched := nodes.Length()
		downloads := make([]domain.DownloadDetails, 0, min(totalMatched, maxItems))
		var fatalErr error

		dlCtxBase := newHTMLExtractContext(scopedDoc, scopedHTML, pageURL, ctx.vars, budget)
		nodes.EachWithBreak(func(i int, item *goquery.Selection) bool {
			if i >= maxItems {
				return false
			}
			dl, keep, err := extractDownloadItem(dlCtxBase.withRoot(item), col.Fields, dlHosts, m.Network.AllowAnyPublicDownloadHost)
			if err != nil {
				fatalErr = err
				return false
			}
			if keep {
				downloads = append(downloads, dl)
			}
			return true
		})

		if fatalErr != nil {
			return domain.GameDetails{}, fatalErr
		}
		if totalMatched > 0 && len(downloads) == 0 {
			return domain.GameDetails{}, &Error{
				Category: CategoryExtractRequiredField,
				Field:    "details.downloads",
				Message:  "all matched download rows failed required field extraction",
			}
		}
		details.Downloads = downloads
	}

	return details, nil
}

func extractSearchItem(
	ctx *extractContext,
	col CollectionSpec,
	navHosts map[string]struct{},
	imgHosts map[string]struct{},
	allowAnyImageHost bool,
) (domain.SearchResult, bool, error) {
	var res domain.SearchResult
	for name, spec := range col.Fields {
		switch name {
		case "title", "console", "size":
			val, found, err := extractSingleStringCtx(ctx, spec)
			if isBudgetError(err) {
				return domain.SearchResult{}, false, err
			}
			if err != nil || !found || strings.TrimSpace(val) == "" {
				if spec.Required {
					return domain.SearchResult{}, false, nil
				}
				continue
			}
			v := val
			switch name {
			case "title":
				res.Title = &v
			case "console":
				res.Console = &v
			case "size":
				res.Size = &v
			}
		case "url":
			val, found, err := extractSingleStringCtx(ctx, spec)
			if isBudgetError(err) {
				return domain.SearchResult{}, false, err
			}
			if err == nil && found && strings.TrimSpace(val) != "" {
				val, err = ValidateExtractedURL(val, navHosts)
				if err == nil && !collectionURLAllowed(val, col, nil) {
					found = false
				}
			} else {
				found = false
			}
			if err != nil || !found {
				if spec.Required {
					return domain.SearchResult{}, false, nil
				}
				continue
			}
			v := val
			res.URL = &v
		case "icon":
			val, found, err := extractSingleStringCtx(ctx, spec)
			if isBudgetError(err) {
				return domain.SearchResult{}, false, err
			}
			if err == nil && found && strings.TrimSpace(val) != "" {
				val, err = validateFieldURL(val, imgHosts, allowAnyImageHost)
			} else {
				found = false
			}
			if err != nil || !found {
				if spec.Required {
					return domain.SearchResult{}, false, nil
				}
				continue
			}
			v := val
			res.Icon = &v
		case "downloads":
			n, found, err := extractSingleIntCtx(ctx, spec)
			if isBudgetError(err) {
				return domain.SearchResult{}, false, err
			}
			if err != nil || !found {
				if spec.Required {
					return domain.SearchResult{}, false, nil
				}
				continue
			}
			v := n
			res.Downloads = &v
		}
	}
	return res, true, nil
}

func collectionURLAllowed(raw string, col CollectionSpec, vars map[string]string) bool {
	markers := col.URLMustContainAny
	if len(markers) == 0 && col.URLMustContain != "" {
		markers = []string{col.URLMustContain}
	}
	if len(markers) == 0 {
		return true
	}
	for _, marker := range markers {
		if vars != nil {
			marker = ExpandDynamicTemplate(marker, vars)
		}
		if marker != "" && strings.Contains(raw, marker) {
			return true
		}
	}
	return false
}

func extractDownloadItem(
	ctx *extractContext,
	fields map[string]FieldSpec,
	dlHosts map[string]struct{},
	allowAnyDownloadHost bool,
) (domain.DownloadDetails, bool, error) {
	var dl domain.DownloadDetails
	for name, spec := range fields {
		switch name {
		case "filename", "type", "size":
			val, found, err := extractSingleStringCtx(ctx, spec)
			if isBudgetError(err) {
				return domain.DownloadDetails{}, false, err
			}
			if err != nil || !found || strings.TrimSpace(val) == "" {
				if spec.Required {
					return domain.DownloadDetails{}, false, nil
				}
				continue
			}
			v := val
			switch name {
			case "filename":
				dl.Filename = &v
			case "type":
				dl.Type = &v
			case "size":
				dl.Size = &v
			}
		case "download_url":
			val, found, err := extractSingleStringCtx(ctx, spec)
			if isBudgetError(err) {
				return domain.DownloadDetails{}, false, err
			}
			if err == nil && found && strings.TrimSpace(val) != "" {
				val, err = validateFieldURL(val, dlHosts, allowAnyDownloadHost)
			} else {
				found = false
			}
			if err != nil || !found {
				if spec.Required {
					return domain.DownloadDetails{}, false, nil
				}
				continue
			}
			v := val
			dl.DownloadURL = &v
		}
	}
	return dl, true, nil
}

func extractDetailsStringField(ctx *extractContext, name string, spec FieldSpec) (*string, error) {
	val, found, err := extractSingleStringCtx(ctx, spec)
	if isBudgetError(err) {
		return nil, err
	}
	if err != nil || !found || strings.TrimSpace(val) == "" {
		if spec.Required {
			return nil, &Error{
				Category: CategoryExtractRequiredField,
				Field:    "details.fields." + name,
				Message:  "required details field missing or invalid",
				Err:      err,
			}
		}
		return nil, nil
	}
	v := val
	return &v, nil
}

func extractDetailsURLField(ctx *extractContext, name string, spec FieldSpec, allowedHosts map[string]struct{}, allowAny bool) (*string, error) {
	val, found, err := extractSingleStringCtx(ctx, spec)
	if isBudgetError(err) {
		return nil, err
	}
	if err == nil && found && strings.TrimSpace(val) != "" {
		val, err = validateFieldURL(val, allowedHosts, allowAny)
	} else {
		found = false
	}
	if err != nil || !found {
		if spec.Required {
			return nil, &Error{
				Category: CategoryExtractRequiredField,
				Field:    "details.fields." + name,
				Message:  "required details URL field missing or unsafe",
				Err:      err,
			}
		}
		return nil, nil
	}
	v := val
	return &v, nil
}

func extractDetailsIntField(ctx *extractContext, name string, spec FieldSpec) (*int, error) {
	n, found, err := extractSingleIntCtx(ctx, spec)
	if isBudgetError(err) {
		return nil, err
	}
	if err != nil || !found {
		if spec.Required {
			return nil, &Error{
				Category: CategoryExtractRequiredField,
				Field:    "details.fields." + name,
				Message:  "required details integer field missing or invalid",
				Err:      err,
			}
		}
		return nil, nil
	}
	v := n
	return &v, nil
}

func extractDetailsFloatField(ctx *extractContext, name string, spec FieldSpec) (*float64, error) {
	f, found, err := extractSingleFloatCtx(ctx, spec)
	if isBudgetError(err) {
		return nil, err
	}
	if err != nil || !found {
		if spec.Required {
			return nil, &Error{
				Category: CategoryExtractRequiredField,
				Field:    "details.fields." + name,
				Message:  "required details float field missing or invalid",
				Err:      err,
			}
		}
		return nil, nil
	}
	v := f
	return &v, nil
}

func extractListStrings(
	ctx *extractContext,
	name string,
	spec FieldSpec,
	maxItems int,
	allowedHosts map[string]struct{},
	allowAnyHost bool,
) ([]string, error) {
	if !spec.All {
		val, found, err := extractSingleStringCtx(ctx, spec)
		if isBudgetError(err) {
			return nil, err
		}
		if err == nil && found && strings.TrimSpace(val) != "" {
			if allowedHosts != nil || allowAnyHost {
				val, err = validateFieldURL(val, allowedHosts, allowAnyHost)
			}
		} else {
			found = false
		}
		if err != nil || !found {
			if spec.Required {
				return nil, &Error{
					Category: CategoryExtractRequiredField,
					Field:    "details.fields." + name,
					Message:  "required list field missing or invalid",
					Err:      err,
				}
			}
			return []string{}, nil
		}
		return []string{val}, nil
	}

	scoped := scopeBySectionHeading(ctx.root, spec.SectionHeading)
	if scoped == nil || scoped.Length() == 0 {
		if spec.Fallback != nil {
			return extractListStrings(ctx, name, *spec.Fallback, maxItems, allowedHosts, allowAnyHost)
		}
		if spec.Required {
			return nil, &Error{
				Category: CategoryExtractRequiredField,
				Field:    "details.fields." + name,
				Message:  "required list field produced no valid items",
			}
		}
		return []string{}, nil
	}

	var rawValues []string
	switch spec.From {
	case "labeled_value":
		rawValues = extractLabeledValuesAll(scoped, spec)
	case "json_ld":
		rawValues = extractJSONLDList(ctx, spec.JSONPath)
	case "json":
		rawValues = extractJSONList(ctx, spec.JSONPath)
	case "regex":
		target := scoped
		if spec.Selector != "" {
			target = scoped.Find(spec.Selector).First()
		}
		if target.Length() > 0 {
			sourceStr := ctx.htmlBody
			if target != ctx.root {
				sourceStr, _ = target.Html()
			}
			if re, compileErr := regexp.Compile(spec.Pattern); compileErr == nil {
				for _, m := range re.FindAllStringSubmatch(sourceStr, maxItems*2) {
					if spec.Group >= 0 && spec.Group < len(m) {
						rawValues = append(rawValues, m[spec.Group])
					}
				}
			}
		}
	default:
		nodes := scoped
		if spec.Selector != "" {
			nodes = scoped.Find(spec.Selector)
		}
		nodes.EachWithBreak(func(_ int, sel *goquery.Selection) bool {
			if len(rawValues) >= maxItems*2 {
				return false
			}
			if spec.TextContains != "" && !strings.Contains(strings.ToLower(sel.Text()), strings.ToLower(spec.TextContains)) {
				return true
			}
			if raw, found := readNodeRawValue(sel, spec); found {
				rawValues = append(rawValues, raw)
			}
			return true
		})
	}

	out := make([]string, 0, min(len(rawValues), maxItems))
	seen := make(map[string]struct{}, len(rawValues))
	for _, raw := range rawValues {
		if len(out) >= maxItems {
			break
		}
		if err := ctx.budget.consume(len(raw)); err != nil {
			return nil, err
		}
		val, err := ApplyStringTransforms(raw, spec.Transforms, ctx.pageURL)
		if err != nil || strings.TrimSpace(val) == "" {
			continue
		}
		if containsExcluded(val, spec.ExcludeContains) {
			continue
		}
		if allowedHosts != nil || allowAnyHost {
			val, err = validateFieldURL(val, allowedHosts, allowAnyHost)
			if err != nil {
				continue
			}
		}
		if _, dup := seen[val]; dup {
			continue
		}
		if err := ctx.budget.consume(len(val)); err != nil {
			return nil, err
		}
		seen[val] = struct{}{}
		out = append(out, val)
	}

	if len(out) == 0 && spec.Fallback != nil {
		return extractListStrings(ctx, name, *spec.Fallback, maxItems, allowedHosts, allowAnyHost)
	}
	if len(out) == 0 && spec.Required {
		return nil, &Error{
			Category: CategoryExtractRequiredField,
			Field:    "details.fields." + name,
			Message:  "required list field produced no valid items",
		}
	}
	return out, nil
}

func extractSingleStringCtx(ctx *extractContext, spec FieldSpec) (string, bool, error) {
	raw, found := extractRawSingleCtx(ctx, spec)
	if !found {
		if spec.Fallback != nil {
			return extractSingleStringCtx(ctx, *spec.Fallback)
		}
		return "", false, nil
	}
	if err := ctx.budget.consume(len(raw)); err != nil {
		return "", false, err
	}
	val, err := ApplyStringTransforms(raw, spec.Transforms, ctx.pageURL)
	if err != nil || strings.TrimSpace(val) == "" || containsExcluded(val, spec.ExcludeContains) {
		if spec.Fallback != nil {
			return extractSingleStringCtx(ctx, *spec.Fallback)
		}
		if err != nil {
			return "", false, err
		}
		return "", false, nil
	}
	if err := ctx.budget.consume(len(val)); err != nil {
		return "", false, err
	}
	return val, true, nil
}

func extractSingleIntCtx(ctx *extractContext, spec FieldSpec) (int, bool, error) {
	raw, found := extractRawSingleCtx(ctx, spec)
	if !found {
		if spec.Fallback != nil {
			return extractSingleIntCtx(ctx, *spec.Fallback)
		}
		return 0, false, nil
	}
	if err := ctx.budget.consume(len(raw)); err != nil {
		return 0, false, err
	}
	n, err := ApplyIntTransforms(raw, spec.Transforms, ctx.pageURL)
	if err != nil {
		if spec.Fallback != nil {
			return extractSingleIntCtx(ctx, *spec.Fallback)
		}
		return 0, false, err
	}
	return n, true, nil
}

func extractSingleFloatCtx(ctx *extractContext, spec FieldSpec) (float64, bool, error) {
	raw, found := extractRawSingleCtx(ctx, spec)
	if !found {
		if spec.Fallback != nil {
			return extractSingleFloatCtx(ctx, *spec.Fallback)
		}
		return 0, false, nil
	}
	if err := ctx.budget.consume(len(raw)); err != nil {
		return 0, false, err
	}
	f, err := ApplyFloatTransforms(raw, spec.Transforms, ctx.pageURL)
	if err != nil {
		if spec.Fallback != nil {
			return extractSingleFloatCtx(ctx, *spec.Fallback)
		}
		return 0, false, err
	}
	return f, true, nil
}

func extractSingleString(root *goquery.Selection, spec FieldSpec, pageURL *url.URL, budget *docBudget) (string, bool, error) {
	return extractSingleStringCtx(&extractContext{root: root, pageURL: pageURL, budget: budget}, spec)
}

func extractRawSingleCtx(ctx *extractContext, spec FieldSpec) (string, bool) {
	switch spec.From {
	case "constant":
		return spec.Value, true
	case "var":
		if ctx.vars == nil {
			return "", false
		}
		val, ok := ctx.vars[spec.Value]
		if !ok || val == "" {
			return "", false
		}
		return val, true
	case "page_url":
		if ctx.pageURL == nil {
			return "", false
		}
		return ctx.pageURL.String(), true
	case "regex":
		re, err := regexp.Compile(spec.Pattern)
		if err != nil {
			return "", false
		}
		sourceStr := ctx.htmlBody
		if spec.Selector != "" && ctx.root != nil {
			target := scopeBySectionHeading(ctx.root, spec.SectionHeading).Find(spec.Selector).First()
			if target.Length() == 0 {
				return "", false
			}
			sourceStr, _ = target.Html()
		} else if sourceStr == "" && ctx.root != nil {
			sourceStr, _ = ctx.root.Html()
		}
		m := re.FindStringSubmatch(sourceStr)
		if len(m) == 0 || spec.Group < 0 || spec.Group >= len(m) {
			return "", false
		}
		return m[spec.Group], true
	case "json_ld":
		gameObj, allObjs := ctx.ensureJSONLD()
		if gameObj != nil {
			if val, ok := lookupJSONPathScalar(gameObj, spec.JSONPath); ok {
				return val, true
			}
		}
		for _, obj := range allObjs {
			if val, ok := lookupJSONPathScalar(obj, spec.JSONPath); ok {
				return val, true
			}
		}
		return "", false
	case "json":
		payload, ok := ctx.ensureJSON()
		if !ok {
			return "", false
		}
		return lookupJSONPathScalar(payload, spec.JSONPath)
	case "labeled_value":
		scoped := scopeBySectionHeading(ctx.root, spec.SectionHeading)
		if scoped == nil || scoped.Length() == 0 {
			return "", false
		}
		vals := extractLabeledValuesAll(scoped, spec)
		if len(vals) == 0 {
			return "", false
		}
		return vals[0], true
	default:
		scoped := scopeBySectionHeading(ctx.root, spec.SectionHeading)
		if scoped == nil || scoped.Length() == 0 {
			return "", false
		}
		target := scoped
		if spec.Selector != "" {
			if spec.TextContains != "" {
				var matched *goquery.Selection
				needle := strings.ToLower(spec.TextContains)
				scoped.Find(spec.Selector).EachWithBreak(func(_ int, sel *goquery.Selection) bool {
					if strings.Contains(strings.ToLower(sel.Text()), needle) {
						matched = sel
						return false
					}
					return true
				})
				if matched == nil {
					return "", false
				}
				target = matched
			} else {
				target = scoped.Find(spec.Selector).First()
			}
		} else if spec.TextContains != "" {
			if !strings.Contains(strings.ToLower(target.Text()), strings.ToLower(spec.TextContains)) {
				return "", false
			}
		}
		if target.Length() == 0 {
			return "", false
		}
		return readNodeRawValue(target, spec)
	}
}

func scopeBySectionHeading(root *goquery.Selection, headings []string) *goquery.Selection {
	if root == nil || len(headings) == 0 {
		return root
	}
	wanted := make(map[string]struct{}, len(headings))
	for _, h := range headings {
		wanted[strings.ToLower(strings.TrimSpace(h))] = struct{}{}
	}
	var matched *goquery.Selection
	root.Find("section").EachWithBreak(func(_ int, sec *goquery.Selection) bool {
		h := sec.Find("h1, h2, h3, h4, h5, h6").First()
		if h.Length() == 0 {
			return true
		}
		key := strings.ToLower(strings.TrimSpace(h.Text()))
		if _, ok := wanted[key]; ok {
			matched = sec
			return false
		}
		return true
	})
	return matched
}

func extractLabeledValuesAll(root *goquery.Selection, spec FieldSpec) []string {
	if root == nil {
		return nil
	}
	wantExact := strings.TrimSpace(strings.TrimSuffix(spec.LabelExact, ":"))
	wantContains := strings.TrimSpace(spec.LabelContains)
	var out []string
	root.Find(spec.RowSelector).Each(func(_ int, row *goquery.Selection) {
		lbl := row.Find(spec.LabelSelector).First()
		if lbl.Length() == 0 {
			return
		}
		lblText := strings.TrimSpace(strings.TrimSuffix(strings.Join(strings.Fields(lbl.Text()), " "), ":"))
		if wantExact != "" && !strings.EqualFold(lblText, wantExact) {
			return
		}
		if wantContains != "" && !strings.Contains(strings.ToLower(lblText), strings.ToLower(wantContains)) {
			return
		}
		var vals *goquery.Selection
		if spec.ValueSelector != "" {
			vals = row.Find(spec.ValueSelector)
		} else {
			vals = row
		}
		vals.Each(func(_ int, v *goquery.Selection) {
			if spec.Attribute != "" {
				if attr, ok := v.Attr(spec.Attribute); ok && strings.TrimSpace(attr) != "" {
					out = append(out, attr)
				}
				return
			}
			if txt := strings.TrimSpace(v.Text()); txt != "" {
				out = append(out, txt)
			}
		})
	})
	return out
}

func readNodeRawValue(sel *goquery.Selection, spec FieldSpec) (string, bool) {
	switch spec.From {
	case "text":
		return sel.Text(), true
	case "paragraph_text":
		if sel.Length() == 0 {
			return "", false
		}
		txt := htmlutil.ParagraphText(sel.Get(0))
		if strings.TrimSpace(txt) == "" {
			return "", false
		}
		return txt, true
	case "html":
		rawHTML, err := sel.Html()
		if err != nil {
			return "", false
		}
		return sanitizeHTMLFragment(rawHTML), true
	case "attribute":
		val, exists := sel.Attr(spec.Attribute)
		if !exists {
			return "", false
		}
		return val, true
	case "constant":
		return spec.Value, true
	default:
		return "", false
	}
}

func containsExcluded(val string, excludes []string) bool {
	if len(excludes) == 0 {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(val))
	for _, ex := range excludes {
		trimmed := strings.ToLower(strings.TrimSpace(ex))
		if trimmed != "" && strings.Contains(lower, trimmed) {
			return true
		}
	}
	return false
}

func sliceAfterText(htmlBody, marker string) string {
	trimmed := strings.TrimSpace(marker)
	if trimmed == "" {
		return htmlBody
	}
	idx := strings.Index(strings.ToLower(htmlBody), strings.ToLower(trimmed))
	if idx < 0 {
		return ""
	}
	return htmlBody[idx:]
}

func extractJSONLDList(ctx *extractContext, path string) []string {
	gameObj, allObjs := ctx.ensureJSONLD()
	if gameObj != nil {
		if vals := lookupJSONPathList(gameObj, path); len(vals) > 0 {
			return vals
		}
	}
	for _, obj := range allObjs {
		if vals := lookupJSONPathList(obj, path); len(vals) > 0 {
			return vals
		}
	}
	return nil
}

func extractJSONList(ctx *extractContext, path string) []string {
	payload, ok := ctx.ensureJSON()
	if !ok {
		return nil
	}
	return lookupJSONPathList(payload, path)
}

func lookupJSONPathScalar(root any, path string) (string, bool) {
	val, ok := resolveJSONPath(root, path)
	if !ok || val == nil {
		return "", false
	}
	return jsonValueToString(val)
}

func lookupJSONPathList(root any, path string) []string {
	val, ok := resolveJSONPath(root, path)
	if !ok || val == nil {
		return nil
	}
	var out []string
	switch typed := val.(type) {
	case []any:
		for _, item := range typed {
			if s, ok := jsonValueToString(item); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	default:
		if s, ok := jsonValueToString(typed); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func jsonValueToString(val any) (string, bool) {
	switch typed := val.(type) {
	case string:
		return typed, typed != ""
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), true
	case int:
		return strconv.Itoa(typed), true
	case bool:
		return strconv.FormatBool(typed), true
	default:
		return "", false
	}
}

func resolveJSONPath(root any, rawPath string) (any, bool) {
	path := strings.TrimSpace(rawPath)
	if root == nil || path == "" {
		return nil, false
	}
	if strings.HasPrefix(path, "..") {
		rest := strings.TrimPrefix(path, "..")
		segments := splitPathSegments(rest)
		if len(segments) == 0 {
			return nil, false
		}
		return resolveJSONPathRecursive(root, segments)
	}
	return stepJSONPath(root, splitPathSegments(path))
}

type pathSegment struct {
	key        string
	filterKey  string
	filterWant string
}

func splitPathSegments(path string) []pathSegment {
	parts := strings.Split(path, ".")
	out := make([]pathSegment, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		seg := pathSegment{key: p}
		if lb := strings.IndexByte(p, '['); lb >= 0 && strings.HasSuffix(p, "]") {
			seg.key = p[:lb]
			inner := p[lb+1 : len(p)-1]
			if eq := strings.IndexByte(inner, '='); eq > 0 {
				seg.filterKey = strings.TrimSpace(inner[:eq])
				seg.filterWant = strings.TrimSpace(inner[eq+1:])
			}
		}
		out = append(out, seg)
	}
	return out
}

func resolveJSONPathRecursive(node any, segs []pathSegment) (any, bool) {
	if res, ok := stepJSONPath(node, segs); ok {
		return res, true
	}
	switch typed := node.(type) {
	case map[string]any:
		for _, v := range typed {
			if res, ok := resolveJSONPathRecursive(v, segs); ok {
				return res, true
			}
		}
	case []any:
		for _, v := range typed {
			if res, ok := resolveJSONPathRecursive(v, segs); ok {
				return res, true
			}
		}
	}
	return nil, false
}

func stepJSONPath(cur any, segs []pathSegment) (any, bool) {
	if len(segs) == 0 {
		return cur, cur != nil
	}
	seg := segs[0]
	var next any
	switch typed := cur.(type) {
	case map[string]any:
		if seg.key != "" {
			v, exists := typed[seg.key]
			if !exists {
				return nil, false
			}
			next = v
		} else {
			next = typed
		}
	case []any:
		idx, err := strconv.Atoi(seg.key)
		if err != nil || idx < 0 || idx >= len(typed) {
			return nil, false
		}
		next = typed[idx]
	default:
		return nil, false
	}

	if seg.filterKey != "" {
		filtered, ok := applyJSONFilter(next, seg.filterKey, seg.filterWant)
		if !ok {
			return nil, false
		}
		next = filtered
	}
	return stepJSONPath(next, segs[1:])
}

func applyJSONFilter(node any, key, want string) (any, bool) {
	matchesObj := func(obj map[string]any) bool {
		val, exists := obj[key]
		if !exists {
			return false
		}
		switch v := val.(type) {
		case string:
			return strings.EqualFold(strings.TrimSpace(v), want)
		case map[string]any:
			if t, ok := v["@type"].(string); ok {
				return strings.EqualFold(strings.TrimSpace(t), want)
			}
		}
		return false
	}
	switch typed := node.(type) {
	case map[string]any:
		if matchesObj(typed) {
			return typed, true
		}
	case []any:
		for _, item := range typed {
			if obj, ok := item.(map[string]any); ok && matchesObj(obj) {
				return obj, true
			}
		}
	}
	return nil, false
}

// sanitizeHTMLFragment removes executable/active elements and strips all attributes from HTML fragments.
func sanitizeHTMLFragment(raw string) string {
	nodes, err := html.ParseFragment(strings.NewReader(raw), &html.Node{
		Type:     html.ElementNode,
		Data:     "div",
		DataAtom: atom.Div,
	})
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	for _, n := range nodes {
		renderSafeNode(&buf, n)
	}
	return buf.String()
}

var dropSubtreeTags = map[string]struct{}{
	"script":   {},
	"style":    {},
	"iframe":   {},
	"object":   {},
	"embed":    {},
	"svg":      {},
	"noscript": {},
	"form":     {},
}

var allowedFormatTags = map[string]struct{}{
	"p":      {},
	"br":     {},
	"b":      {},
	"strong": {},
	"i":      {},
	"em":     {},
	"ul":     {},
	"ol":     {},
	"li":     {},
}

func renderSafeNode(buf *bytes.Buffer, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		buf.WriteString(html.EscapeString(n.Data))
	case html.ElementNode:
		tag := strings.ToLower(n.Data)
		if _, drop := dropSubtreeTags[tag]; drop {
			return
		}
		_, keepTag := allowedFormatTags[tag]
		if keepTag {
			buf.WriteByte('<')
			buf.WriteString(tag)
			buf.WriteByte('>')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderSafeNode(buf, c)
		}
		if keepTag && tag != "br" {
			buf.WriteString("</")
			buf.WriteString(tag)
			buf.WriteByte('>')
		}
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderSafeNode(buf, c)
		}
	}
}

func validateFieldURL(raw string, allowedHosts map[string]struct{}, allowAnyPublic bool) (string, error) {
	if allowAnyPublic {
		return ValidateAnyPublicURL(raw)
	}
	return ValidateExtractedURL(raw, allowedHosts)
}

// ValidateAnyPublicURL enforces HTTPS-only, no userinfo, no fragment, no backslashes/controls,
// default HTTPS port only, and valid public FQDN hostname (without restricting to a host list).
func ValidateAnyPublicURL(raw string) (string, error) {
	return validateExtractedURLInternal(raw, nil)
}

// ValidateExtractedURL enforces HTTPS-only, no userinfo, no fragment, no backslashes/controls,
// default HTTPS port only, and exact normalized host match against allowedHosts.
func ValidateExtractedURL(raw string, allowedHosts map[string]struct{}) (string, error) {
	if allowedHosts == nil {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "allowedHosts is required",
		}
	}
	return validateExtractedURLInternal(raw, allowedHosts)
}

func validateExtractedURLInternal(raw string, allowedHosts map[string]struct{}) (string, error) {
	if raw == "" || hasControlChars(raw) || strings.Contains(raw, "\\") {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "extracted URL contains forbidden characters",
		}
	}
	if decoded, err := url.PathUnescape(raw); err == nil {
		if hasControlChars(decoded) || strings.Contains(decoded, "\\") {
			return "", &Error{
				Category: CategoryUnsafeURL,
				Message:  "extracted URL decoded path contains forbidden characters",
			}
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "invalid extracted URL",
			Err:      err,
		}
	}
	if parsed.Scheme != "https" {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "extracted URL must use https scheme",
		}
	}
	if parsed.User != nil {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "extracted URL must not contain userinfo",
		}
	}
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "extracted URL must not contain a fragment",
		}
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "extracted URL uses disallowed port",
		}
	}
	host, err := validateHostname(parsed.Hostname())
	if err != nil {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "extracted URL has invalid host",
			Err:      err,
		}
	}
	if allowedHosts != nil {
		if _, ok := allowedHosts[host]; !ok {
			return "", &Error{
				Category: CategoryUnsafeURL,
				Message:  fmt.Sprintf("extracted URL host %q is not in allowlist", host),
			}
		}
	}
	return parsed.String(), nil
}

func parseEffectivePageURL(effectiveURL, fallbackBaseURL string) (*url.URL, error) {
	raw := strings.TrimSpace(effectiveURL)
	if raw == "" {
		raw = strings.TrimSpace(fallbackBaseURL)
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, &Error{
			Category: CategoryUnsafeURL,
			Message:  "invalid effective page URL",
			Err:      err,
		}
	}
	return parsed, nil
}

func hostSet(hosts []string) map[string]struct{} {
	if hosts == nil {
		return nil
	}
	set := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		if norm := normalizeHost(h); norm != "" {
			set[norm] = struct{}{}
		}
	}
	return set
}

func isBudgetError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "document extraction budget")
}
