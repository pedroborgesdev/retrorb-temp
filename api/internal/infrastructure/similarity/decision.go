package similarity

import (
	"math"
	"sort"

	"retromancy/api/internal/domain"
)

// OtsuThreshold computes a dynamic separation threshold from a set of similarity scores
// without any hardcoded percentage cutoffs. Returns ok=false if the distribution lacks spread.
// OtsuThreshold computes a dynamic separation threshold from a set of similarity scores
// without any hardcoded percentage cutoffs. Returns ok=false if the distribution lacks
// contrast (e.g. too few pairs or no distinct non-matching lower mode).
func OtsuThreshold(scores []float64, hasConflicts bool) (float64, bool) {
	if len(scores) < 6 {
		return 0, false
	}
	sorted := append([]float64(nil), scores...)
	sort.Float64s(sorted)

	minV, maxV := sorted[0], sorted[len(sorted)-1]
	if !hasConflicts && len(scores) <= 10 {
		return 0, false
	}
	if minV >= 0.50 || maxV-minV < 0.15 {
		return 0, false
	}

	const bins = 32
	var hist [bins]int
	span := maxV - minV
	for _, v := range sorted {
		idx := int(((v - minV) / span) * float64(bins-1))
		if idx < 0 {
			idx = 0
		} else if idx >= bins {
			idx = bins - 1
		}
		hist[idx]++
	}

	total := float64(len(sorted))
	var sumTotal float64
	for i, cnt := range hist {
		center := minV + (float64(i)+0.5)*span/float64(bins)
		sumTotal += float64(cnt) * center
	}

	var weightBG, sumBG float64
	bestVar := -1.0
	bestThresh := 0.0
	for i := 0; i < bins-1; i++ {
		weightBG += float64(hist[i])
		if weightBG == 0 {
			continue
		}
		weightFG := total - weightBG
		if weightFG == 0 {
			break
		}
		center := minV + (float64(i)+0.5)*span/float64(bins)
		sumBG += float64(hist[i]) * center

		meanBG := sumBG / weightBG
		meanFG := (sumTotal - sumBG) / weightFG
		betweenVar := weightBG * weightFG * (meanBG - meanFG) * (meanBG - meanFG)
		if betweenVar > bestVar {
			bestVar = betweenVar
			bestThresh = minV + float64(i+1)*span/float64(bins)
		}
	}

	if bestVar <= 0 || math.IsNaN(bestThresh) {
		return 0, false
	}
	return round4(bestThresh), true
}

type evaluatedPair struct {
	i, j    int
	reason  string
	metrics domain.AlgorithmMetrics
}

// buildCandidatePairs uses an inverted 3-gram index inside a platform block to avoid O(n^2) comparisons.
func buildCandidatePairs(norm []NormalizedTitle, grams []map[string]struct{}) [][2]int {
	inv := make(map[string][]int)
	exact := make(map[string][]int)
	for i, nt := range norm {
		if nt.Core != "" {
			exact[nt.Core] = append(exact[nt.Core], i)
		}
		for g := range grams[i] {
			inv[g] = append(inv[g], i)
		}
	}

	seen := make(map[uint64]struct{})
	var pairs [][2]int
	addPair := func(a, b int) {
		if a == b {
			return
		}
		if a > b {
			a, b = b, a
		}
		key := uint64(a)<<32 | uint64(uint32(b))
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		pairs = append(pairs, [2]int{a, b})
	}

	for _, idxs := range exact {
		for a := 0; a < len(idxs); a++ {
			for b := a + 1; b < len(idxs); b++ {
				addPair(idxs[a], idxs[b])
			}
		}
	}
	for _, idxs := range inv {
		if len(idxs) < 2 || len(idxs) > 64 {
			continue
		}
		for a := 0; a < len(idxs); a++ {
			for b := a + 1; b < len(idxs); b++ {
				addPair(idxs[a], idxs[b])
			}
		}
	}

	sort.Slice(pairs, func(a, b int) bool {
		if pairs[a][0] != pairs[b][0] {
			return pairs[a][0] < pairs[b][0]
		}
		return pairs[a][1] < pairs[b][1]
	})
	return pairs
}
