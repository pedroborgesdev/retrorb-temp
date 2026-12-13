package declarative

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/PuerkitoBio/goquery"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/providers"
)

type pipelineItem struct {
	download   domain.DownloadDetails
	vars       map[string]string
	hasForm    bool
	referer    string
	extraQuery map[string]string
	extraForm  map[string]string
}

type extractedFormatVariant struct {
	Label string
	Value string
}

func executeDetailsWithPipeline(
	ctx context.Context,
	p *Provider,
	gameURL string,
	emit func(domain.GameDetails),
) (domain.GameDetails, error) {
	sessionRunner := p.runner.NewSessionRunner()
	targetURL, err := ExpandRequestURL(
		p.manifest.Provider.BaseURL,
		toRequestTemplate(p.manifest.Details.Request),
		ScopeDetails,
		TemplateVars{GameURL: gameURL},
	)
	if err != nil {
		return domain.GameDetails{}, err
	}

	// Direct file results have no HTML detail page. Keep URL-based extraction and
	// the normal download validation/resolution pipeline without fetching the file.
	resp := Response{FinalURL: targetURL}
	if p.manifest.Details.FetchPage == nil || *p.manifest.Details.FetchPage {
		resp, err = sessionRunner.DoGet(ctx, targetURL, nil)
		if err != nil {
			return domain.GameDetails{}, err
		}
	}

	gameHTML := string(resp.Body)
	details, err := ExtractGameDetails(p.manifest, gameHTML, resp.FinalURL)
	if err != nil {
		return domain.GameDetails{}, err
	}
	if emit != nil {
		emit(providers.CloneGameDetails(details))
	}

	pipe := p.manifest.Details.DownloadPipeline
	if pipe == nil {
		return details, nil
	}

	pageURL, _ := parseEffectivePageURL(resp.FinalURL, p.manifest.Provider.BaseURL)
	dlHosts := hostSet(p.manifest.EffectiveDownloadHosts())
	budget := newDocBudget(MaxDocumentBudgetBytes)

	vars := map[string]string{
		"base_url": strings.TrimRight(p.manifest.Provider.BaseURL, "/"),
		"game_url": strings.TrimRight(resp.FinalURL, "/"),
	}
	activeHTML := gameHTML
	activeURL := pageURL
	doc, parseErr := goquery.NewDocumentFromReader(strings.NewReader(activeHTML))
	if parseErr != nil {
		return details, nil
	}
	docCtx := newHTMLExtractContext(doc, activeHTML, activeURL, vars, budget)
	extractStepVars(docCtx, p.manifest.Details.Vars, vars)

	// 1. Sequential page_steps (e.g., navigate from game page -> /download/ page).
	for _, step := range pipe.PageSteps {
		if !shouldRunPipelineStep(step, vars, nil) {
			continue
		}
		stepHTML, stepURL, stepRespType, ok := executeStepNetwork(ctx, p, sessionRunner, activeHTML, activeURL, step, vars)
		if !ok {
			continue
		}
		stepParsedURL, _ := parseEffectivePageURL(stepURL, activeURL.String())
		var stepDoc *goquery.Document
		if stepRespType == "html" {
			stepDoc, _ = goquery.NewDocumentFromReader(strings.NewReader(stepHTML))
		}
		stepCtx := newHTMLExtractContext(stepDoc, stepHTML, stepParsedURL, vars, budget)
		if step.ExpectJSONTrue != "" {
			payload, okJSON := stepCtx.ensureJSON()
			if !okJSON || !isJSONPathTrue(payload, step.ExpectJSONTrue) {
				continue
			}
		}
		extractStepVars(stepCtx, step.ExtractVars, vars)

		updateDoc := stepRespType == "html"
		if step.UpdateDocument != nil {
			updateDoc = *step.UpdateDocument
		}
		if updateDoc && stepDoc != nil {
			activeHTML = stepHTML
			activeURL = stepParsedURL
			doc = stepDoc
			docCtx = stepCtx
		}
	}

	// 2. Collect download items from items collection and/or initial_item.
	items := collectPipelineItems(pipe, doc, activeHTML, activeURL, vars, dlHosts, p.manifest.Network.AllowAnyPublicDownloadHost, budget)
	if len(items) == 0 {
		return details, nil
	}

	details.Downloads = snapshotPipelineDownloads(items, false)
	if emit != nil {
		emit(providers.CloneGameDetails(details))
	}

	if len(items) > 0 && items[0].vars["option_url"] != "" {
		vars["first_option_url"] = items[0].vars["option_url"]
	}

	// 3. Before-resolve steps (e.g. fetch shared AJAX nonce, or load fallback download page / form).
	var sharedForm map[string]string
	var sharedProbeReferer string
	for _, step := range pipe.BeforeResolveSteps {
		var checkItem *pipelineItem
		if len(items) > 0 {
			checkItem = &items[0]
		}
		if !shouldRunPipelineStep(step, vars, checkItem) {
			continue
		}
		stepHTML := activeHTML
		stepURL := activeURL.String()
		stepRespType := strings.ToLower(strings.TrimSpace(step.ResponseType))
		if stepRespType == "" {
			stepRespType = "html"
		}
		if step.Request != nil {
			var ok bool
			stepHTML, stepURL, stepRespType, ok = executeStepNetwork(ctx, p, sessionRunner, activeHTML, activeURL, step, vars)
			if !ok {
				continue
			}
		}
		stepParsedURL, _ := parseEffectivePageURL(stepURL, activeURL.String())
		var stepDoc *goquery.Document
		if stepRespType == "html" {
			stepDoc, _ = goquery.NewDocumentFromReader(strings.NewReader(stepHTML))
		}
		stepCtx := newHTMLExtractContext(stepDoc, stepHTML, stepParsedURL, vars, budget)
		if step.ExpectJSONTrue != "" {
			payload, okJSON := stepCtx.ensureJSON()
			if !okJSON || !isJSONPathTrue(payload, step.ExpectJSONTrue) {
				continue
			}
		}
		extractStepVars(stepCtx, step.ExtractVars, vars)
		if step.ExtractFormSelector != "" && stepDoc != nil {
			if form := extractFormInputs(stepDoc, step.ExtractFormSelector); len(form) > 0 {
				sharedForm = form
			}
		}
		if step.SetProbeReferer != "" {
			if ref := strings.TrimSpace(ExpandDynamicTemplate(step.SetProbeReferer, vars)); ref != "" {
				sharedProbeReferer = ref
			}
		}
	}

	if len(sharedForm) > 0 || sharedProbeReferer != "" {
		for i := range items {
			if len(sharedForm) > 0 && !items[i].hasForm {
				items[i].download.ProbeFormData = maps.Clone(sharedForm)
				items[i].download.ProbeMethod = "POST"
				items[i].hasForm = true
			}
			if sharedProbeReferer != "" && items[i].download.ProbeReferer == "" {
				items[i].download.ProbeReferer = sharedProbeReferer
				items[i].referer = sharedProbeReferer
			}
		}
	}

	if len(pipe.PerItemSteps) == 0 {
		for i := range items {
			applyFormatParamsToItem(&items[i], dlHosts, p.manifest.Network.AllowAnyPublicDownloadHost)
		}
		details.Downloads = snapshotPipelineDownloads(items, false)
		return details, nil
	}

	// 4. Per-item resolution with bounded concurrency and progressive SSE emission.
	workers := pipe.MaxWorkers
	if workers <= 0 || workers > MaxPipelineWorkers {
		workers = MaxPipelineWorkers
	}

	var mu sync.Mutex
	resolvedFlags := make([]bool, len(items))
	onlyEmitResolved := pipe.Items != nil && pipe.Items.FromRegex != nil

	providers.ResolveConcurrently(ctx, len(items), workers, func(i int) {
		itemVars := make(map[string]string, len(vars)+len(items[i].vars))
		maps.Copy(itemVars, vars)
		maps.Copy(itemVars, items[i].vars)
		itemState := items[i]
		itemState.vars = itemVars

		for _, step := range pipe.PerItemSteps {
			if !shouldRunPipelineStep(step, itemState.vars, &itemState) {
				continue
			}
			stepHTML := activeHTML
			stepURL := activeURL.String()
			respType := strings.ToLower(strings.TrimSpace(step.ResponseType))
			if respType == "" {
				respType = "html"
			}
			if step.Request != nil {
				var ok bool
				stepHTML, stepURL, respType, ok = executeStepNetwork(ctx, p, sessionRunner, activeHTML, activeURL, step, itemState.vars)
				if !ok {
					continue
				}
			}
			stepParsedURL, _ := parseEffectivePageURL(stepURL, activeURL.String())
			var stepDoc *goquery.Document
			if respType == "html" {
				stepDoc, _ = goquery.NewDocumentFromReader(strings.NewReader(stepHTML))
			}
			stepCtx := newHTMLExtractContext(stepDoc, stepHTML, stepParsedURL, itemState.vars, newDocBudget(MaxDocumentBudgetBytes))
			if step.ExpectJSONTrue != "" {
				payload, ok := stepCtx.ensureJSON()
				if !ok || !isJSONPathTrue(payload, step.ExpectJSONTrue) {
					continue
				}
			}
			extractStepVars(stepCtx, step.ExtractVars, itemState.vars)
			applyExtractedDownloadFields(stepCtx, step.ExtractFields, &itemState.download, dlHosts, p.manifest.Network.AllowAnyPublicDownloadHost)
			if step.ExtractFormSelector != "" && stepDoc != nil {
				if form := extractFormInputs(stepDoc, step.ExtractFormSelector); len(form) > 0 {
					itemState.download.ProbeFormData = form
					itemState.download.ProbeMethod = "POST"
					itemState.hasForm = true
				}
			}
			if step.SetProbeReferer != "" {
				if ref := strings.TrimSpace(ExpandDynamicTemplate(step.SetProbeReferer, itemState.vars)); ref != "" {
					itemState.download.ProbeReferer = ref
					itemState.referer = ref
				}
			}
			if step.SetDownloadURL != "" {
				rawURL := strings.TrimSpace(ExpandDynamicTemplate(step.SetDownloadURL, itemState.vars))
				if safeURL, urlErr := validateFieldURL(rawURL, dlHosts, p.manifest.Network.AllowAnyPublicDownloadHost); urlErr == nil {
					itemState.download.DownloadURL = &safeURL
				}
			}
			if method := strings.ToUpper(strings.TrimSpace(step.SetProbeMethod)); method != "" {
				itemState.download.ProbeMethod = method
			}
			if len(step.SetQuery) > 0 && itemState.download.DownloadURL != nil {
				target, err := url.Parse(*itemState.download.DownloadURL)
				if err == nil {
					query := target.Query()
					for key, value := range step.SetQuery {
						query.Set(key, ExpandDynamicTemplate(value, itemState.vars))
					}
					target.RawQuery = query.Encode()
					safeURL, err := validateFieldURL(target.String(), dlHosts, p.manifest.Network.AllowAnyPublicDownloadHost)
					if err == nil {
						itemState.download.DownloadURL = &safeURL
					} else {
						itemState.download.DownloadURL = nil
					}
				} else {
					itemState.download.DownloadURL = nil
				}
			}
			if len(step.SetForm) > 0 {
				form := make(map[string]string, len(step.SetForm))
				for key, value := range step.SetForm {
					form[key] = ExpandDynamicTemplate(value, itemState.vars)
				}
				itemState.download.ProbeFormData = form
				itemState.hasForm = true
				if itemState.download.ProbeMethod == "" {
					itemState.download.ProbeMethod = http.MethodPost
				}
			}
		}

		applyFormatParamsToItem(&itemState, dlHosts, p.manifest.Network.AllowAnyPublicDownloadHost)

		mu.Lock()
		items[i] = itemState
		resolvedFlags[i] = true
		var snap domain.GameDetails
		shouldEmit := false
		if emit != nil {
			if onlyEmitResolved {
				partial := make([]domain.DownloadDetails, 0, len(items))
				for j := range items {
					if resolvedFlags[j] && (items[j].download.Filename != nil || items[j].download.DownloadURL != nil) {
						partial = append(partial, items[j].download)
					}
				}
				if len(partial) > 0 {
					snap = providers.CloneGameDetails(details)
					snap.Downloads = partial
					shouldEmit = true
				}
			} else if itemState.download.DownloadURL != nil {
				snap = providers.CloneGameDetails(details)
				snap.Downloads = snapshotPipelineDownloads(items, false)
				shouldEmit = true
			}
		}
		mu.Unlock()
		if shouldEmit {
			emit(snap)
		}
	})

	details.Downloads = snapshotPipelineDownloads(items, onlyEmitResolved)
	return details, nil
}

func executeResolveDownload(
	ctx context.Context,
	p *Provider,
	gameURL string,
	fileIndex int,
	expectedFilename *string,
) (domain.ProviderDownload, error) {
	if fileIndex < 0 {
		return domain.ProviderDownload{}, domain.NotFound("File unavailable.")
	}
	details, err := p.DetailsStream(ctx, gameURL, nil)
	if err != nil {
		return domain.ProviderDownload{}, domain.BadGateway("Could not load game details.", err)
	}
	if fileIndex >= len(details.Downloads) {
		return domain.ProviderDownload{}, domain.NotFound("File unavailable.")
	}

	selected := details.Downloads[fileIndex]
	if selected.DownloadURL == nil || strings.TrimSpace(*selected.DownloadURL) == "" {
		return domain.ProviderDownload{}, domain.NotFound("File unavailable.")
	}
	normalizedURL, err := netsec.NormalizeDownloadURL(*selected.DownloadURL)
	if err != nil {
		return domain.ProviderDownload{}, err
	}
	rawFilename := netsec.SanitizeFilename(selected.Filename, "download.zip")
	filename := netsec.ResolveDownloadFilename(selected.Filename, &normalizedURL)
	if expectedFilename != nil {
		expectedClean := netsec.SanitizeFilename(expectedFilename, "download.zip")
		if expectedClean != filename && expectedClean != rawFilename {
			return domain.ProviderDownload{}, domain.Conflict("The file list has changed. Reload the game page.")
		}
	}
	method := strings.ToUpper(strings.TrimSpace(selected.ProbeMethod))
	if method == "" {
		if len(selected.ProbeFormData) > 0 {
			method = http.MethodPost
		} else {
			method = http.MethodGet
		}
	}
	referer := selected.ProbeReferer
	if referer == "" {
		referer = gameURL
	}
	return domain.ProviderDownload{
		URL:       normalizedURL,
		Filename:  filename,
		MediaType: selected.Type,
		Size:      selected.Size,
		Method:    method,
		FormData:  selected.ProbeFormData,
		Referer:   referer,
	}, nil
}

func executeSearchEnrich(
	ctx context.Context,
	p *Provider,
	results []domain.SearchResult,
	hasMoreTime func() bool,
) []domain.SearchResult {
	spec := p.manifest.Search.Enrich
	if spec == nil || len(results) == 0 {
		return results
	}
	workers := spec.MaxWorkers
	if workers <= 0 || workers > MaxEnrichWorkers {
		workers = MaxEnrichWorkers
	}
	imgHosts := hostSet(p.manifest.EffectiveImageHosts())

	providers.ResolveConcurrently(ctx, len(results), workers, func(i int) {
		if results[i].URL == nil || !p.ValidateResultURL(*results[i].URL) {
			return
		}
		if (hasMoreTime != nil && !hasMoreTime()) || ctx.Err() != nil {
			return
		}
		if !resultNeedsEnrich(results[i], spec.OnlyIfMissing) {
			return
		}
		resp, err := p.runner.DoGet(ctx, *results[i].URL, map[string]string{"Referer": p.manifest.Provider.BaseURL + "/"})
		if err != nil {
			return
		}
		pageURL, err := parseEffectivePageURL(resp.FinalURL, p.manifest.Provider.BaseURL)
		if err != nil {
			return
		}
		htmlBody := string(resp.Body)
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlBody))
		if err != nil {
			return
		}
		ectx := newHTMLExtractContext(doc, htmlBody, pageURL, nil, newDocBudget(MaxDocumentBudgetBytes))

		for fieldName, fieldSpec := range spec.Fields {
			switch fieldName {
			case "console":
				if val, found, err := extractSingleStringCtx(ectx, fieldSpec); err == nil && found && strings.TrimSpace(val) != "" {
					v := val
					results[i].Console = &v
				}
			case "size":
				if val, found, err := extractSingleStringCtx(ectx, fieldSpec); err == nil && found && strings.TrimSpace(val) != "" {
					v := val
					results[i].Size = &v
				}
			case "downloads":
				if n, found, err := extractSingleIntCtx(ectx, fieldSpec); err == nil && found {
					v := n
					results[i].Downloads = &v
				}
			case "icon":
				if results[i].Icon == nil {
					if val, found, err := extractSingleStringCtx(ectx, fieldSpec); err == nil && found && strings.TrimSpace(val) != "" {
						if safe, urlErr := validateFieldURL(val, imgHosts, p.manifest.Network.AllowAnyPublicImageHost); urlErr == nil {
							results[i].Icon = &safe
						}
					}
				}
			}
		}
	})

	return results
}

func resultNeedsEnrich(res domain.SearchResult, onlyIfMissing []string) bool {
	if len(onlyIfMissing) == 0 {
		return true
	}
	for _, key := range onlyIfMissing {
		switch key {
		case "console":
			if res.Console == nil || strings.TrimSpace(*res.Console) == "" {
				return true
			}
		case "size":
			if res.Size == nil || strings.TrimSpace(*res.Size) == "" {
				return true
			}
		case "downloads":
			if res.Downloads == nil {
				return true
			}
		case "icon":
			if res.Icon == nil || strings.TrimSpace(*res.Icon) == "" {
				return true
			}
		}
	}
	return false
}

func collectPipelineItems(
	pipe *DownloadPipelineSpec,
	doc *goquery.Document,
	htmlBody string,
	pageURL *url.URL,
	pageVars map[string]string,
	dlHosts map[string]struct{},
	allowAnyDownloadHost bool,
	budget *docBudget,
) []pipelineItem {
	var items []pipelineItem
	formats := extractFormatVariants(pipe.Formats, doc, htmlBody, pageURL, pageVars, budget)

	if pipe.Items != nil {
		col := *pipe.Items
		maxItems := col.MaxItems
		if maxItems <= 0 {
			maxItems = DefaultDownloadItems
		}
		if maxItems > MaxDownloadItems {
			maxItems = MaxDownloadItems
		}

		if col.FromJSON != nil {
			re, err := regexp.Compile(col.FromJSON.Pattern)
			if err != nil {
				return nil
			}
			match := re.FindStringSubmatch(htmlBody)
			if len(match) == 0 || col.FromJSON.Group < 0 || col.FromJSON.Group >= len(match) {
				return nil
			}
			var decoded any
			if err := json.Unmarshal([]byte(match[col.FromJSON.Group]), &decoded); err != nil {
				return nil
			}
			var values []any
			switch value := decoded.(type) {
			case []any:
				values = value
			case map[string]any:
				keys := make([]string, 0, len(value))
				for key := range value {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				for _, key := range keys {
					values = append(values, value[key])
				}
			}
			for _, value := range values {
				if len(items) >= maxItems {
					break
				}
				raw, err := json.Marshal(value)
				if err != nil {
					continue
				}
				itemCtx := newHTMLExtractContext(nil, string(raw), pageURL, pageVars, newDocBudget(MaxDocumentBudgetBytes))
				dl, keep, err := extractDownloadItem(itemCtx, col.Fields, dlHosts, allowAnyDownloadHost)
				if err != nil || !keep {
					continue
				}
				itemVars := make(map[string]string, len(col.Vars))
				if !extractRequiredStepVars(itemCtx, col.Vars, itemVars) {
					continue
				}
				expanded := expandPipelineItemFormats(pipe.Formats, formats, itemCtx, dl, itemVars)
				for _, expItem := range expanded {
					if len(items) >= maxItems {
						break
					}
					items = append(items, expItem)
				}
			}
			return items
		}

		if col.FromRegex != nil {
			re, err := regexp.Compile(col.FromRegex.Pattern)
			if err == nil {
				seen := make(map[string]struct{})
				for _, m := range re.FindAllStringSubmatch(htmlBody, -1) {
					if len(items) >= maxItems {
						break
					}
					if col.FromRegex.Group < 0 || col.FromRegex.Group >= len(m) {
						continue
					}
					val := m[col.FromRegex.Group]
					if col.FromRegex.Dedupe {
						if _, dup := seen[val]; dup {
							continue
						}
						seen[val] = struct{}{}
					}
					itemVars := map[string]string{col.FromRegex.VarName: val}
					items = append(items, pipelineItem{vars: itemVars})
				}
			}
			return items
		}

		scopedHTML := sliceAfterText(htmlBody, col.AfterText)
		scopedDoc := doc
		if col.AfterText != "" {
			if scopedHTML == "" {
				return nil
			}
			if parsed, err := goquery.NewDocumentFromReader(strings.NewReader(scopedHTML)); err == nil {
				scopedDoc = parsed
			}
		}

		if scopedDoc != nil {
			ctxBase := newHTMLExtractContext(scopedDoc, scopedHTML, pageURL, pageVars, budget)
			scopedDoc.Find(col.Selector).EachWithBreak(func(_ int, sel *goquery.Selection) bool {
				if len(items) >= maxItems {
					return false
				}
				selCtx := ctxBase.withRoot(sel)
				dl, keep, err := extractDownloadItem(selCtx, col.Fields, dlHosts, allowAnyDownloadHost)
				if err != nil || !keep {
					return true
				}
				itemVars := make(map[string]string, len(col.Vars))
				if !extractRequiredStepVars(selCtx, col.Vars, itemVars) {
					return true
				}
				if opt := itemVars["option_url"]; opt != "" && !collectionURLAllowed(opt, col, pageVars) {
					return true
				} else if opt == "" && (col.URLMustContain != "" || len(col.URLMustContainAny) > 0) {
					return true
				}
				expanded := expandPipelineItemFormats(pipe.Formats, formats, selCtx, dl, itemVars)
				for _, expItem := range expanded {
					if len(items) >= maxItems {
						return false
					}
					items = append(items, expItem)
				}
				return true
			})
		}
	}

	if len(items) == 0 && len(pipe.InitialItem) > 0 && doc != nil {
		ctx := newHTMLExtractContext(doc, htmlBody, pageURL, pageVars, budget)
		dl, keep, err := extractDownloadItem(ctx, pipe.InitialItem, dlHosts, allowAnyDownloadHost)
		if err == nil && keep && (dl.Filename != nil || dl.Size != nil || dl.DownloadURL != nil || pageVars["ajax_url"] != "" || pageVars["download_page_url"] != "") {
			items = append(items, expandPipelineItemFormats(pipe.Formats, formats, ctx, dl, map[string]string{})...)
		}
	}

	return items
}

func extractFormatVariants(
	spec *FormatVariantsSpec,
	doc *goquery.Document,
	htmlBody string,
	pageURL *url.URL,
	pageVars map[string]string,
	budget *docBudget,
) []extractedFormatVariant {
	if spec == nil || doc == nil || strings.TrimSpace(spec.Selector) == "" {
		return nil
	}
	excluded := make(map[string]struct{}, len(spec.ExcludeValues))
	for _, ex := range spec.ExcludeValues {
		excluded[strings.TrimSpace(ex)] = struct{}{}
	}
	ctxBase := newHTMLExtractContext(doc, htmlBody, pageURL, pageVars, budget)
	seen := make(map[string]struct{})
	var out []extractedFormatVariant

	doc.Find(spec.Selector).Each(func(_ int, sel *goquery.Selection) {
		selCtx := ctxBase.withRoot(sel)
		val, okVal, _ := extractSingleStringCtx(selCtx, spec.Value)
		lbl, okLbl, _ := extractSingleStringCtx(selCtx, spec.Label)
		val = strings.TrimSpace(val)
		lbl = strings.TrimSpace(lbl)
		if !okVal || !okLbl || lbl == "" {
			return
		}
		if _, skip := excluded[val]; skip {
			return
		}
		if _, dup := seen[val]; dup {
			return
		}
		seen[val] = struct{}{}
		out = append(out, extractedFormatVariant{Label: lbl, Value: val})
	})
	return out
}

func expandPipelineItemFormats(
	spec *FormatVariantsSpec,
	formats []extractedFormatVariant,
	itemCtx *extractContext,
	baseDL domain.DownloadDetails,
	baseVars map[string]string,
) []pipelineItem {
	if spec == nil || len(formats) == 0 {
		return []pipelineItem{{download: baseDL, vars: baseVars}}
	}

	omitSet := make(map[string]struct{}, len(spec.OmitParamValues))
	for _, v := range spec.OmitParamValues {
		omitSet[strings.TrimSpace(v)] = struct{}{}
	}

	out := make([]pipelineItem, 0, len(formats))
	for _, fmtOpt := range formats {
		if availSpec, hasAvail := spec.AvailableByValue[fmtOpt.Value]; hasAvail && itemCtx != nil {
			rawAvail, found, err := extractSingleStringCtx(itemCtx, availSpec)
			trimmed := strings.TrimSpace(rawAvail)
			if err != nil || !found || trimmed == "" || trimmed == "0" || strings.EqualFold(trimmed, "false") {
				continue
			}
		}

		dlCopy := cloneDownloadDetails(baseDL)
		varsCopy := make(map[string]string, len(baseVars)+2)
		maps.Copy(varsCopy, baseVars)
		varsCopy["format_value"] = fmtOpt.Value
		varsCopy["format_label"] = fmtOpt.Label

		cleanType := normalizeFormatLabel(fmtOpt.Label)
		if cleanType != "" {
			dlCopy.Type = &cleanType
			if spec.ReplaceFilenameExtension && dlCopy.Filename != nil && *dlCopy.Filename != "" {
				updatedName := replaceFilenameExtension(*dlCopy.Filename, cleanType)
				dlCopy.Filename = &updatedName
			}
		}

		if sizeSpec, hasSize := spec.SizeByValue[fmtOpt.Value]; hasSize && itemCtx != nil {
			if rawSize, found, err := extractSingleStringCtx(itemCtx, sizeSpec); err == nil && found {
				trimmed := strings.TrimSpace(rawSize)
				if trimmed != "" && !strings.EqualFold(trimmed, "0 KB") && !strings.EqualFold(trimmed, "0 B") {
					dlCopy.Size = &trimmed
				}
			}
		}

		var extraQuery map[string]string
		var extraForm map[string]string
		if _, omit := omitSet[fmtOpt.Value]; !omit {
			if spec.QueryParam != "" {
				extraQuery = map[string]string{spec.QueryParam: fmtOpt.Value}
			}
			if spec.FormParam != "" {
				extraForm = map[string]string{spec.FormParam: fmtOpt.Value}
			}
		}

		out = append(out, pipelineItem{
			download:   dlCopy,
			vars:       varsCopy,
			extraQuery: extraQuery,
			extraForm:  extraForm,
		})
	}

	if len(out) == 0 {
		return []pipelineItem{{download: baseDL, vars: baseVars}}
	}
	return out
}

func normalizeFormatLabel(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, ".")
	return strings.ToUpper(strings.TrimSpace(trimmed))
}

func replaceFilenameExtension(filename, normalizedExt string) string {
	ext := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(normalizedExt, ".")))
	if ext == "" {
		return filename
	}
	dot := strings.LastIndexByte(filename, '.')
	slash := strings.LastIndexAny(filename, "/\\")
	if dot > slash && dot > 0 {
		return filename[:dot] + "." + ext
	}
	return filename + "." + ext
}

func cloneDownloadDetails(in domain.DownloadDetails) domain.DownloadDetails {
	out := in
	if in.Filename != nil {
		v := *in.Filename
		out.Filename = &v
	}
	if in.Type != nil {
		v := *in.Type
		out.Type = &v
	}
	if in.Size != nil {
		v := *in.Size
		out.Size = &v
	}
	if in.DownloadURL != nil {
		v := *in.DownloadURL
		out.DownloadURL = &v
	}
	if len(in.ProbeFormData) > 0 {
		out.ProbeFormData = maps.Clone(in.ProbeFormData)
	}
	return out
}

func applyFormatParamsToItem(item *pipelineItem, dlHosts map[string]struct{}, allowAnyDownloadHost bool) {
	if item == nil {
		return
	}
	if len(item.extraQuery) > 0 && item.download.DownloadURL != nil {
		if target, err := url.Parse(*item.download.DownloadURL); err == nil {
			query := target.Query()
			for key, value := range item.extraQuery {
				query.Set(key, value)
			}
			target.RawQuery = query.Encode()
			if safeURL, err := validateFieldURL(target.String(), dlHosts, allowAnyDownloadHost); err == nil {
				item.download.DownloadURL = &safeURL
			}
		}
	}
	if len(item.extraForm) > 0 {
		if item.download.ProbeFormData == nil {
			item.download.ProbeFormData = make(map[string]string, len(item.extraForm))
		}
		for key, value := range item.extraForm {
			item.download.ProbeFormData[key] = value
		}
		item.hasForm = true
		if item.download.ProbeMethod == "" {
			item.download.ProbeMethod = http.MethodPost
		}
	}
}

func snapshotPipelineDownloads(items []pipelineItem, onlyWithData bool) []domain.DownloadDetails {
	out := make([]domain.DownloadDetails, 0, len(items))
	for _, it := range items {
		if onlyWithData && it.download.Filename == nil && it.download.DownloadURL == nil && it.download.Size == nil {
			continue
		}
		out = append(out, it.download)
	}
	return out
}

func shouldRunPipelineStep(step PipelineStepSpec, vars map[string]string, item *pipelineItem) bool {
	if step.IfPresent != "" && strings.TrimSpace(vars[step.IfPresent]) == "" {
		return false
	}
	if len(step.IfMissing) > 0 {
		anyMissing := false
		for _, key := range step.IfMissing {
			if isKeyMissing(key, vars, item) {
				anyMissing = true
				break
			}
		}
		if !anyMissing {
			return false
		}
	}
	return true
}

func isKeyMissing(key string, vars map[string]string, item *pipelineItem) bool {
	if item != nil {
		switch key {
		case "download_url":
			return item.download.DownloadURL == nil || strings.TrimSpace(*item.download.DownloadURL) == ""
		case "filename":
			return item.download.Filename == nil || strings.TrimSpace(*item.download.Filename) == ""
		case "type":
			return item.download.Type == nil || strings.TrimSpace(*item.download.Type) == ""
		case "size":
			return item.download.Size == nil || strings.TrimSpace(*item.download.Size) == ""
		case "form_data":
			return !item.hasForm && len(item.download.ProbeFormData) == 0
		}
	}
	return strings.TrimSpace(vars[key]) == ""
}

func executeStepNetwork(
	ctx context.Context,
	p *Provider,
	runner *RequestRunner,
	activeHTML string,
	activeURL *url.URL,
	step PipelineStepSpec,
	vars map[string]string,
) (string, string, string, bool) {
	if step.Request == nil {
		respType := strings.ToLower(strings.TrimSpace(step.ResponseType))
		if respType == "" {
			respType = "html"
		}
		return activeHTML, activeURL.String(), respType, true
	}

	targetURL, method, formValues, headers, err := ExpandStepRequest(p.manifest.Provider.BaseURL, *step.Request, p.navHosts, vars)
	if err != nil {
		return "", "", "", false
	}

	var resp Response
	if method == http.MethodPost {
		resp, err = runner.DoPostForm(ctx, targetURL, formValues, headers)
	} else {
		resp, err = runner.DoGet(ctx, targetURL, headers)
	}
	if err != nil {
		return "", "", "", false
	}

	respType := strings.ToLower(strings.TrimSpace(step.ResponseType))
	if respType == "" {
		respType = "html"
	}
	return string(resp.Body), resp.FinalURL, respType, true
}

func extractStepVars(ctx *extractContext, specs map[string]FieldSpec, dst map[string]string) {
	for name, spec := range specs {
		if val, found, err := extractSingleStringCtx(ctx, spec); err == nil && found && strings.TrimSpace(val) != "" {
			dst[name] = val
		}
	}
}

func extractRequiredStepVars(ctx *extractContext, specs map[string]FieldSpec, dst map[string]string) bool {
	for name, spec := range specs {
		val, found, err := extractSingleStringCtx(ctx, spec)
		if err != nil || !found || strings.TrimSpace(val) == "" {
			if spec.Required {
				return false
			}
			continue
		}
		dst[name] = val
	}
	return true
}

func applyExtractedDownloadFields(
	ctx *extractContext,
	specs map[string]FieldSpec,
	dl *domain.DownloadDetails,
	dlHosts map[string]struct{},
	allowAnyDownloadHost bool,
) {
	for name, spec := range specs {
		switch name {
		case "filename":
			if val, found, err := extractSingleStringCtx(ctx, spec); err == nil && found && strings.TrimSpace(val) != "" {
				v := val
				dl.Filename = &v
			}
		case "type":
			if val, found, err := extractSingleStringCtx(ctx, spec); err == nil && found && strings.TrimSpace(val) != "" {
				v := val
				dl.Type = &v
			}
		case "size":
			if val, found, err := extractSingleStringCtx(ctx, spec); err == nil && found && strings.TrimSpace(val) != "" {
				v := val
				dl.Size = &v
			}
		case "download_url":
			if val, found, err := extractSingleStringCtx(ctx, spec); err == nil && found && strings.TrimSpace(val) != "" {
				if safe, urlErr := validateFieldURL(val, dlHosts, allowAnyDownloadHost); urlErr == nil {
					dl.DownloadURL = &safe
				}
			}
		}
	}
}

func extractFormInputs(doc *goquery.Document, selector string) map[string]string {
	form := doc.Find(selector).First()
	if form.Length() == 0 {
		return nil
	}
	data := make(map[string]string)
	form.Find("input").Each(func(_ int, sel *goquery.Selection) {
		name, ok := sel.Attr("name")
		if !ok || strings.TrimSpace(name) == "" {
			return
		}
		val, _ := sel.Attr("value")
		data[name] = val
	})
	if len(data) == 0 {
		return nil
	}
	return data
}

func isJSONPathTrue(payload any, path string) bool {
	val, ok := resolveJSONPath(payload, path)
	if !ok {
		return false
	}
	b, ok := val.(bool)
	return ok && b
}
