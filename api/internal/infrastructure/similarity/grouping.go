package similarity

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"retromancy/api/internal/domain"
)

const (
	// MetadataPolicyFirstProvider marks groups whose complementary metadata temporarily
	// uses the first provider in the group until LaunchBox integration is connected.
	MetadataPolicyFirstProvider = "first_provider"

	// MetadataPolicyNote explains the temporary metadata policy in API responses.
	MetadataPolicyNote = "Usando temporariamente os dados complementares do primeiro provedor da lista até a integração com o LaunchBox."

	// MetadataPolicyLaunchBox marks grouped results enriched with LaunchBox metadata (with per-field fallback).
	MetadataPolicyLaunchBox = "launchbox_with_fallback"

	// MetadataPolicyLaunchBoxNote explains LaunchBox enrichment + first-provider fallback policy.
	MetadataPolicyLaunchBoxNote = "Metadados enriquecidos via LaunchBox com fallback automático para os dados do primeiro provedor."
)

// InputItem is a single provider result submitted to the in-memory similarity engine.
type InputItem struct {
	Provider      string
	ProviderLabel string
	Result        domain.SearchResult
}

type blockItem struct {
	originalIdx int
	item        InputItem
	norm        NormalizedTitle
	platformKey string
}

// Group normalizes, blocks by platform, validates incompatibilities, applies adaptive
// Complete Linkage clustering, and chooses a Medoid representative title per group.
// All temporary indices exist strictly in memory during the call.
func Group(items []InputItem, contextConsole string) []domain.GroupedGame {
	if len(items) == 0 {
		return []domain.GroupedGame{}
	}

	ctxPlatformNorm := NormalizePlatform(contextConsole)
	blocksOrder := make([]string, 0, len(items))
	blocks := make(map[string][]blockItem)

	for idx, it := range items {
		rawPlatform := ""
		if it.Result.Console != nil {
			rawPlatform = strings.TrimSpace(*it.Result.Console)
		}
		if rawPlatform == "" {
			rawPlatform = strings.TrimSpace(contextConsole)
		}
		pNorm := NormalizePlatform(rawPlatform)
		var bKey string
		if pNorm != "" {
			bKey = "platform:" + pNorm
		} else if ctxPlatformNorm != "" {
			bKey = "platform:" + ctxPlatformNorm
		} else {
			// Unknown platform: isolate so cross-platform merges cannot happen accidentally.
			bKey = fmt.Sprintf("unknown:%d", idx)
		}

		titleStr := ""
		if it.Result.Title != nil {
			titleStr = *it.Result.Title
		}
		nt := NormalizeTitle(titleStr)

		if _, exists := blocks[bKey]; !exists {
			blocksOrder = append(blocksOrder, bKey)
		}
		blocks[bKey] = append(blocks[bKey], blockItem{
			originalIdx: idx,
			item:        it,
			norm:        nt,
			platformKey: bKey,
		})
	}

	// Preserve deterministic block order matching first appearance, and keep original appearance order for final groups.
	type positionedGroup struct {
		firstIdx int
		group    domain.GroupedGame
	}
	var allGroups []positionedGroup
	for _, bKey := range blocksOrder {
		block := blocks[bKey]
		groups := clusterBlock(bKey, block, contextConsole)
		for _, g := range groups {
			allGroups = append(allGroups, g)
		}
	}

	sort.Slice(allGroups, func(i, j int) bool {
		return allGroups[i].firstIdx < allGroups[j].firstIdx
	})

	out := make([]domain.GroupedGame, len(allGroups))
	for i, pg := range allGroups {
		out[i] = pg.group
	}
	return out
}

func clusterBlock(bKey string, block []blockItem, contextConsole string) []struct {
	firstIdx int
	group    domain.GroupedGame
} {
	n := len(block)
	if n == 1 {
		return []struct {
			firstIdx int
			group    domain.GroupedGame
		}{{
			firstIdx: block[0].originalIdx,
			group:    buildGroupedGame(bKey, "single_item", nil, block, nil, contextConsole),
		}}
	}

	norms := make([]NormalizedTitle, n)
	docs := make([][]string, n)
	grams := make([]map[string]struct{}, n)
	for i, bi := range block {
		norms[i] = bi.norm
		docs[i] = bi.norm.Tokens
		grams[i] = CharNgrams(bi.norm.Core, 3)
	}

	corpus := BuildTFIDF(docs)
	candPairs := buildCandidatePairs(norms, grams)

	// Evaluate all candidate pairs and track raw scores for adaptive Otsu separation.
	allScores := make([]float64, 0, len(candPairs))
	evaluated := make([]evaluatedPair, 0, len(candPairs))
	for _, pair := range candPairs {
		i, j := pair[0], pair[1]
		ok, reason := CheckCompatibility(norms[i], norms[j], corpus.IDF, corpus.MedianIDF)
		metrics := ComputePairMetrics(norms[i], norms[j], corpus.Vectors[i], corpus.Vectors[j], corpus.IDF, grams[i], grams[j])
		allScores = append(allScores, metrics.Combined)
		if !ok {
			continue
		}
		evaluated = append(evaluated, evaluatedPair{
			i:       i,
			j:       j,
			reason:  reason,
			metrics: metrics,
		})
	}

	hasConflicts := len(evaluated) < len(allScores)
	threshold, hasOtsu := OtsuThreshold(allScores, hasConflicts)
	decisionMethod := "structural_and_reciprocal"
	var thresholdPtr *float64
	if hasOtsu {
		decisionMethod = "otsu_adaptive"
		tCopy := threshold
		thresholdPtr = &tCopy
	}

	// Reciprocal best scores among compatible pairs (used as safeguard when Otsu isn't bimodal).
	bestFor := make([]float64, n)
	for _, ep := range evaluated {
		if ep.metrics.Combined > bestFor[ep.i] {
			bestFor[ep.i] = ep.metrics.Combined
		}
		if ep.metrics.Combined > bestFor[ep.j] {
			bestFor[ep.j] = ep.metrics.Combined
		}
	}

	compat := make(map[uint64]evaluatedPair)
	validMerges := make([]evaluatedPair, 0, len(evaluated))
	for _, ep := range evaluated {
		merge := false
		switch {
		case ep.reason == "exact_normalized" || ep.reason == "reordered_tokens":
			merge = true
		case ep.reason == "typo_match":
			// Allow reciprocal typo matches or pairs passing Otsu separation.
			reciprocal := ep.metrics.Combined == bestFor[ep.i] && ep.metrics.Combined == bestFor[ep.j]
			if hasOtsu {
				merge = ep.metrics.Combined >= threshold || (reciprocal && ep.metrics.NgramJaccard > 0)
			} else {
				merge = reciprocal || ep.metrics.NgramJaccard >= 0.4
			}
		case ep.reason == "compatible_variant":
			// Trailing shared-modifier variants (e.g. "Sapphire" vs "Sapphire Version", or with a 1-edit typo).
			if hasOtsu {
				merge = ep.metrics.Combined >= threshold && ep.metrics.NgramJaccard > 0
			} else {
				merge = ep.metrics.NgramJaccard >= 0.45 && ep.metrics.TokenSet >= 0.60
			}
		}
		if merge {
			key := pairKey(ep.i, ep.j)
			compat[key] = ep
			validMerges = append(validMerges, ep)
		}
	}

	// Sort merges descending by combined similarity with deterministic index tie-break.
	sort.Slice(validMerges, func(a, b int) bool {
		if validMerges[a].metrics.Combined != validMerges[b].metrics.Combined {
			return validMerges[a].metrics.Combined > validMerges[b].metrics.Combined
		}
		if validMerges[a].i != validMerges[b].i {
			return validMerges[a].i < validMerges[b].i
		}
		return validMerges[a].j < validMerges[b].j
	})

	// Complete Linkage agglomerative clustering: merge cluster(i) and cluster(j) ONLY if
	// every member pair across both clusters is compatible.
	clusterOf := make([]int, n)
	clusters := make([][]int, n)
	for i := 0; i < n; i++ {
		clusterOf[i] = i
		clusters[i] = []int{i}
	}

	for _, ep := range validMerges {
		ca, cb := clusterOf[ep.i], clusterOf[ep.j]
		if ca == cb {
			continue
		}
		if !allCrossPairsCompatible(clusters[ca], clusters[cb], compat) {
			continue
		}
		// Merge into the cluster with the lower minimum originalIdx for stability.
		if block[clusters[cb][0]].originalIdx < block[clusters[ca][0]].originalIdx {
			ca, cb = cb, ca
		}
		for _, member := range clusters[cb] {
			clusterOf[member] = ca
			clusters[ca] = append(clusters[ca], member)
		}
		clusters[cb] = nil
	}

	var result []struct {
		firstIdx int
		group    domain.GroupedGame
	}
	for _, members := range clusters {
		if len(members) == 0 {
			continue
		}
		// Keep member variants sorted by their original provider/search order (first provider wins policy).
		sort.Slice(members, func(a, b int) bool {
			return block[members[a]].originalIdx < block[members[b]].originalIdx
		})

		sub := make([]blockItem, len(members))
		for k, idx := range members {
			sub[k] = block[idx]
		}
		var pairEvs []domain.PairEvidence
		for a := 0; a < len(members); a++ {
			for b := a + 1; b < len(members); b++ {
				if ep, ok := compat[pairKey(members[a], members[b])]; ok {
					pairEvs = append(pairEvs, domain.PairEvidence{
						LeftTitle:  block[members[a]].norm.Original,
						RightTitle: block[members[b]].norm.Original,
						Reason:     ep.reason,
						Metrics:    ep.metrics,
					})
				}
			}
		}

		result = append(result, struct {
			firstIdx int
			group    domain.GroupedGame
		}{
			firstIdx: sub[0].originalIdx,
			group:    buildGroupedGame(bKey, decisionMethod, thresholdPtr, sub, pairEvs, contextConsole),
		})
	}
	return result
}

func allCrossPairsCompatible(ca, cb []int, compat map[uint64]evaluatedPair) bool {
	for _, a := range ca {
		for _, b := range cb {
			if _, ok := compat[pairKey(a, b)]; !ok {
				return false
			}
		}
	}
	return true
}

func pairKey(a, b int) uint64 {
	if a > b {
		a, b = b, a
	}
	return uint64(a)<<32 | uint64(uint32(b))
}

func buildGroupedGame(
	bKey string,
	method string,
	threshold *float64,
	members []blockItem,
	pairs []domain.PairEvidence,
	contextConsole string,
) domain.GroupedGame {
	medoidIdx := selectMedoid(members)
	medoidTitle := members[medoidIdx].norm.DisplayClean
	if medoidTitle == "" {
		medoidTitle = members[medoidIdx].norm.Original
	}
	canonicalQuery := members[medoidIdx].norm.Core
	if canonicalQuery == "" {
		canonicalQuery = FoldASCII(medoidTitle)
	}

	first := members[0]
	var platform *string
	for _, m := range members {
		if m.item.Result.Console != nil && strings.TrimSpace(*m.item.Result.Console) != "" {
			c := strings.TrimSpace(*m.item.Result.Console)
			platform = &c
			break
		}
	}
	if platform == nil && strings.TrimSpace(contextConsole) != "" {
		c := strings.TrimSpace(contextConsole)
		platform = &c
	}

	variants := make([]domain.GroupedVariant, len(members))
	for i, m := range members {
		label := m.item.ProviderLabel
		if label == "" {
			label = m.item.Provider
		}
		variants[i] = domain.GroupedVariant{
			OriginalTitle: m.norm.Original,
			Provider:      m.item.Provider,
			ProviderLabel: label,
			URL:           m.item.Result.URL,
			Icon:          m.item.Result.Icon,
			Console:       m.item.Result.Console,
			Size:          m.item.Result.Size,
			Downloads:     m.item.Result.Downloads,
			Region:        m.norm.Region,
			Tags:          m.norm.Tags,
		}
	}

	firstLabel := first.item.ProviderLabel
	if firstLabel == "" {
		firstLabel = first.item.Provider
	}

	sum := sha1.Sum([]byte(bKey + "\x00" + canonicalQuery))
	groupID := hex.EncodeToString(sum[:8])

	return domain.GroupedGame{
		ID:             groupID,
		Title:          medoidTitle,
		CanonicalQuery: canonicalQuery,
		Platform:       platform,
		Icon:           first.item.Result.Icon,
		Size:           first.item.Result.Size,
		Downloads:      first.item.Result.Downloads,
		MetadataSource: domain.GroupMetadataSource{
			Provider: first.item.Provider,
			Label:    firstLabel,
			Policy:   MetadataPolicyFirstProvider,
			Note:     MetadataPolicyNote,
		},
		Variants: variants,
		Evidence: domain.SimilarityEvidence{
			BlockingKey:       bKey,
			DecisionMethod:    method,
			AdaptiveThreshold: threshold,
			Pairs:             pairs,
		},
	}
}

// selectMedoid picks the existing member index whose clean title has the highest
// aggregate similarity to all other members of the cluster.
func selectMedoid(members []blockItem) int {
	if len(members) <= 1 {
		return 0
	}
	docs := make([][]string, len(members))
	grams := make([]map[string]struct{}, len(members))
	for i, m := range members {
		docs[i] = m.norm.Tokens
		grams[i] = CharNgrams(m.norm.Core, 3)
	}
	corpus := BuildTFIDF(docs)

	bestIdx := 0
	bestScore := -1.0
	for i := range members {
		var sum float64
		for j := range members {
			if i == j {
				continue
			}
			m := ComputePairMetrics(members[i].norm, members[j].norm, corpus.Vectors[i], corpus.Vectors[j], corpus.IDF, grams[i], grams[j])
			sum += m.Combined
		}
		// Tie-break toward cleaner non-all-caps diacritic-preserving titles, then lower originalIdx.
		if sum > bestScore+1e-9 || (absDiff(sum, bestScore) <= 1e-9 && members[i].norm.DisplayClean > members[bestIdx].norm.DisplayClean) {
			bestScore = sum
			bestIdx = i
		}
	}
	return bestIdx
}

func absDiff(a, b float64) float64 {
	if a < b {
		return b - a
	}
	return a - b
}
