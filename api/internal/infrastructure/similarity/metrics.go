package similarity

import (
	"math"
	"sort"
	"strings"

	"retromancy/api/internal/domain"
)

// TFIDFCorpus holds per-block dynamic IDF weights and sparse normalized term vectors.
type TFIDFCorpus struct {
	IDF       map[string]float64
	MedianIDF float64
	Vectors   []map[string]float64
}

// BuildTFIDF calculates IDF dynamically over the current block's documents without fixed word weights.
func BuildTFIDF(docs [][]string) TFIDFCorpus {
	n := len(docs)
	df := make(map[string]int)
	for _, doc := range docs {
		seen := make(map[string]struct{}, len(doc))
		for _, tok := range doc {
			if _, ok := seen[tok]; ok {
				continue
			}
			seen[tok] = struct{}{}
			df[tok]++
		}
	}

	idf := make(map[string]float64, len(df))
	idfVals := make([]float64, 0, len(df))
	for tok, freq := range df {
		w := math.Log(float64(n+1)/float64(freq+1)) + 1.0
		idf[tok] = w
		idfVals = append(idfVals, w)
	}
	sort.Float64s(idfVals)
	var median float64
	if len(idfVals) > 0 {
		median = idfVals[len(idfVals)/2]
	}

	vecs := make([]map[string]float64, n)
	for i, doc := range docs {
		tf := make(map[string]int, len(doc))
		for _, tok := range doc {
			tf[tok]++
		}
		vec := make(map[string]float64, len(tf))
		for tok, count := range tf {
			if len(doc) > 0 {
				vec[tok] = (float64(count) / float64(len(doc))) * idf[tok]
			}
		}
		vecs[i] = vec
	}

	return TFIDFCorpus{
		IDF:       idf,
		MedianIDF: median,
		Vectors:   vecs,
	}
}

// TFIDFCosineAligned computes cosine similarity in [0, 1] using dynamic block IDF weights,
// allowing 1-edit Damerau-Levenshtein typo token pairs (len >= 4) to align at 0.9 weight
// without changing exact-match scores or bridging distinct words.
func TFIDFCosineAligned(tokensA, tokensB []string, vecA, vecB map[string]float64, idf map[string]float64) float64 {
	if len(vecA) == 0 || len(vecB) == 0 {
		return 0
	}
	var normA, normB float64
	for _, va := range vecA {
		normA += va * va
	}
	for _, vb := range vecB {
		normB += vb * vb
	}
	if normA == 0 || normB == 0 {
		return 0
	}

	var dot float64
	usedA := make([]bool, len(tokensA))
	usedB := make([]bool, len(tokensB))
	seenExact := make(map[string]struct{})
	for i, ta := range tokensA {
		for j, tb := range tokensB {
			if !usedB[j] && ta == tb {
				usedA[i] = true
				usedB[j] = true
				if _, dup := seenExact[ta]; !dup {
					seenExact[ta] = struct{}{}
					dot += vecA[ta] * vecB[tb]
				}
				break
			}
		}
	}

	seenTypo := make(map[string]struct{})
	for i, ta := range tokensA {
		if usedA[i] || len([]rune(ta)) < 4 {
			continue
		}
		for j, tb := range tokensB {
			if usedB[j] || len([]rune(tb)) < 4 {
				continue
			}
			if DamerauLevenshtein(ta, tb) == 1 {
				usedA[i] = true
				usedB[j] = true
				pairKey := ta + "\x00" + tb
				if _, dup := seenTypo[pairKey]; !dup {
					seenTypo[pairKey] = struct{}{}
					// Compare using the lower (shared-concept) IDF weight across both tokens, discounted by 0.9.
					wMin := idf[ta]
					if idf[tb] < wMin {
						wMin = idf[tb]
					}
					tfA := 1.0 / float64(len(tokensA))
					tfB := 1.0 / float64(len(tokensB))
					dot += 0.9 * (tfA * wMin) * (tfB * wMin)
				}
				break
			}
		}
	}

	sim := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if sim > 1 {
		sim = 1
	}
	return sim
}

// CharNgrams extracts the set of character n-grams over normalized text (with spaces collapsed).
func CharNgrams(s string, n int) map[string]struct{} {
	clean := strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	runes := []rune(clean)
	out := make(map[string]struct{})
	if len(runes) == 0 {
		return out
	}
	if len(runes) <= n {
		out[string(runes)] = struct{}{}
		return out
	}
	for i := 0; i <= len(runes)-n; i++ {
		out[string(runes[i:i+n])] = struct{}{}
	}
	return out
}

// NgramJaccard computes Jaccard similarity over two n-gram sets in [0, 1].
func NgramJaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// DamerauLevenshtein computes optimal string alignment edit distance over runes.
func DamerauLevenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	cols := lb + 1
	d := make([]int, (la+1)*cols)
	for i := 0; i <= la; i++ {
		d[i*cols] = i
	}
	for j := 0; j <= lb; j++ {
		d[j] = j
	}
	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			del := d[(i-1)*cols+j] + 1
			ins := d[i*cols+(j-1)] + 1
			sub := d[(i-1)*cols+(j-1)] + cost
			best := del
			if ins < best {
				best = ins
			}
			if sub < best {
				best = sub
			}
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				if trans := d[(i-2)*cols+(j-2)] + 1; trans < best {
					best = trans
				}
			}
			d[i*cols+j] = best
		}
	}
	return d[la*cols+lb]
}

// DamerauLevenshteinRatio computes 1 - dist / max(len(a), len(b)).
func DamerauLevenshteinRatio(a, b string) float64 {
	if a == b {
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	m := max(len(ra), len(rb))
	if m == 0 {
		return 1
	}
	return 1.0 - float64(DamerauLevenshtein(a, b))/float64(m)
}

// JaroWinkler computes Jaro-Winkler similarity in [0, 1].
func JaroWinkler(a, b string) float64 {
	if a == b {
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 || lb == 0 {
		return 0
	}

	matchDist := max(la, lb)/2 - 1
	if matchDist < 0 {
		matchDist = 0
	}
	matchA := make([]bool, la)
	matchB := make([]bool, lb)
	matches := 0
	for i := 0; i < la; i++ {
		start := max(0, i-matchDist)
		end := min(lb, i+matchDist+1)
		for j := start; j < end; j++ {
			if !matchB[j] && ra[i] == rb[j] {
				matchA[i] = true
				matchB[j] = true
				matches++
				break
			}
		}
	}
	if matches == 0 {
		return 0
	}

	transpositions := 0
	k := 0
	for i := 0; i < la; i++ {
		if !matchA[i] {
			continue
		}
		for !matchB[k] {
			k++
		}
		if ra[i] != rb[k] {
			transpositions++
		}
		k++
	}

	jaro := (float64(matches)/float64(la) +
		float64(matches)/float64(lb) +
		(float64(matches)-float64(transpositions)/2.0)/float64(matches)) / 3.0

	prefix := 0
	maxPrefix := min(4, min(la, lb))
	for prefix < maxPrefix && ra[prefix] == rb[prefix] {
		prefix++
	}
	return jaro + float64(prefix)*0.1*(1.0-jaro)
}

// TokenSortRatio sorts tokens alphabetically before applying Damerau-Levenshtein ratio.
func TokenSortRatio(tokensA, tokensB []string) float64 {
	sa := append([]string(nil), tokensA...)
	sb := append([]string(nil), tokensB...)
	sort.Strings(sa)
	sort.Strings(sb)
	return DamerauLevenshteinRatio(strings.Join(sa, " "), strings.Join(sb, " "))
}

// TokenSetRatio measures shared token overlap between two titles in [0, 1].
func TokenSetRatio(tokensA, tokensB []string) float64 {
	setA := make(map[string]struct{}, len(tokensA))
	for _, t := range tokensA {
		setA[t] = struct{}{}
	}
	setB := make(map[string]struct{}, len(tokensB))
	for _, t := range tokensB {
		setB[t] = struct{}{}
	}
	if len(setA) == 0 && len(setB) == 0 {
		return 1
	}
	var inter, remA, remB []string
	for t := range setA {
		if _, ok := setB[t]; ok {
			inter = append(inter, t)
		} else {
			remA = append(remA, t)
		}
	}
	for t := range setB {
		if _, ok := setA[t]; !ok {
			remB = append(remB, t)
		}
	}
	sort.Strings(inter)
	sort.Strings(remA)
	sort.Strings(remB)

	interStr := strings.Join(inter, " ")
	combA := strings.TrimSpace(strings.Join(append(append([]string(nil), inter...), remA...), " "))
	combB := strings.TrimSpace(strings.Join(append(append([]string(nil), inter...), remB...), " "))

	best := DamerauLevenshteinRatio(combA, combB)
	if interStr != "" {
		if r := DamerauLevenshteinRatio(interStr, combA); r > best {
			best = r
		}
		if r := DamerauLevenshteinRatio(interStr, combB); r > best {
			best = r
		}
	}
	return best
}

// ComputePairMetrics computes all 6 similarity metrics and their unweighted primary mean.
func ComputePairMetrics(
	a, b NormalizedTitle,
	vecA, vecB map[string]float64,
	idf map[string]float64,
	gramsA, gramsB map[string]struct{},
) domain.AlgorithmMetrics {
	dl := DamerauLevenshteinRatio(a.Core, b.Core)
	tfidf := TFIDFCosineAligned(a.Tokens, b.Tokens, vecA, vecB, idf)
	jac := NgramJaccard(gramsA, gramsB)
	tsort := TokenSortRatio(a.Tokens, b.Tokens)
	tset := TokenSetRatio(a.Tokens, b.Tokens)
	jw := JaroWinkler(a.Core, b.Core)

	// Unweighted mean across the 4 primary algorithms (no arbitrary hand-tuned weights).
	combined := (dl + tfidf + jac + tsort) / 4.0
	return domain.AlgorithmMetrics{
		DamerauLevenshtein: round4(dl),
		TFIDFCosine:        round4(tfidf),
		NgramJaccard:       round4(jac),
		TokenSort:          round4(tsort),
		TokenSet:           round4(tset),
		JaroWinkler:        round4(jw),
		Combined:           round4(combined),
	}
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
