package similarity

import "slices"

func CheckCompatibility(
	a, b NormalizedTitle,
	idf map[string]float64,
	medianIDF float64,
) (bool, string) {
	if a.Core == "" || b.Core == "" {
		return false, "empty_title"
	}
	if a.HackFlag != b.HackFlag {
		return false, "hack_mismatch"
	}
	if !slices.Equal(a.SequenceNumbers, b.SequenceNumbers) {
		return false, "sequence_mismatch"
	}

	if a.Core == b.Core {
		return true, "exact_normalized"
	}

	matchedA := make([]bool, len(a.Tokens))
	matchedB := make([]bool, len(b.Tokens))
	typoPairs := 0

	for i, ta := range a.Tokens {
		for j, tb := range b.Tokens {
			if !matchedB[j] && ta == tb {
				matchedA[i] = true
				matchedB[j] = true
				break
			}
		}
	}

	for i, ta := range a.Tokens {
		if matchedA[i] || len([]rune(ta)) < 4 {
			continue
		}
		for j, tb := range b.Tokens {
			if matchedB[j] || len([]rune(tb)) < 4 {
				continue
			}
			if DamerauLevenshtein(ta, tb) == 1 {
				matchedA[i] = true
				matchedB[j] = true
				typoPairs++
				break
			}
		}
	}

	unmatchedA := unmatchedTokenIndices(matchedA)
	unmatchedB := unmatchedTokenIndices(matchedB)

	if len(unmatchedA) > 0 && len(unmatchedB) > 0 {
		return false, "distinct_tokens_conflict"
	}

	if len(unmatchedA) > 0 {
		if hasConflictingUnmatched(a.Tokens, matchedA, unmatchedA, idf, medianIDF) {
			return false, "distinct_modifier_conflict"
		}
	}
	if len(unmatchedB) > 0 {
		if hasConflictingUnmatched(b.Tokens, matchedB, unmatchedB, idf, medianIDF) {
			return false, "distinct_modifier_conflict"
		}
	}

	if typoPairs > 0 && len(unmatchedA) == 0 && len(unmatchedB) == 0 {
		return true, "typo_match"
	}
	if len(unmatchedA) == 0 && len(unmatchedB) == 0 {
		return true, "reordered_tokens"
	}
	return true, "compatible_variant"
}

func unmatchedTokenIndices(matched []bool) []int {
	var out []int
	for i, ok := range matched {
		if !ok {
			out = append(out, i)
		}
	}
	return out
}

func hasConflictingUnmatched(
	tokens []string,
	matched []bool,
	unmatchedIdx []int,
	idf map[string]float64,
	medianIDF float64,
) bool {
	lastMatched := -1
	matchedCount := 0
	for i, ok := range matched {
		if ok {
			lastMatched = i
			matchedCount++
		}
	}
	if matchedCount == 0 {
		return true
	}

	for _, idx := range unmatchedIdx {

		if idx < lastMatched {
			return true
		}

		if medianIDF > 0 && idf[tokens[idx]] > medianIDF {
			return true
		}
	}
	return false
}
