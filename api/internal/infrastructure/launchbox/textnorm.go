package launchbox

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Normalize folds accents (NFD), lowercases text, strips punctuation into spaces,
// and collapses repeated whitespace so comparisons are accent- and case-insensitive.
func Normalize(s string) string {
	if s == "" {
		return ""
	}
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, s)
	if err != nil {
		folded = s
	}
	folded = strings.ToLower(folded)

	var b strings.Builder
	b.Grow(len(folded))
	lastSpace := true
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// Tokenize splits normalized text into alphanumeric tokens.
func Tokenize(s string) []string {
	n := Normalize(s)
	if n == "" {
		return nil
	}
	return strings.Fields(n)
}

// DamerauLevenshtein computes the optimal string alignment edit distance between two strings.
func DamerauLevenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	la := len(ra)
	lb := len(rb)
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
				trans := d[(i-2)*cols+(j-2)] + 1
				if trans < best {
					best = trans
				}
			}
			d[i*cols+j] = best
		}
	}
	return d[la*cols+lb]
}

// FuzzyScore computes a normalized [0, 1] similarity between normalized query and target strings
// combining full-string similarity and per-token best-match alignment.
func FuzzyScore(queryNorm, targetNorm string) float64 {
	if queryNorm == "" || targetNorm == "" {
		return 0
	}
	if queryNorm == targetNorm {
		return 1.0
	}

	qTokens := strings.Fields(queryNorm)
	tTokens := strings.Fields(targetNorm)
	if len(qTokens) == 0 || len(tTokens) == 0 {
		return 0
	}

	var tokenSum float64
	for _, qt := range qTokens {
		bestTokenSim := 0.0
		for _, tt := range tTokens {
			if qt == tt {
				bestTokenSim = 1.0
				break
			}
			maxLen := max(len([]rune(qt)), len([]rune(tt)))
			if maxLen == 0 {
				continue
			}
			dist := DamerauLevenshtein(qt, tt)
			sim := 1.0 - float64(dist)/float64(maxLen)
			if len([]rune(qt)) >= 3 && strings.HasPrefix(tt, qt) {
				prefixSim := 0.85 + 0.10*(float64(len([]rune(qt)))/float64(len([]rune(tt))))
				if prefixSim > sim {
					sim = prefixSim
				}
			}
			if sim > bestTokenSim {
				bestTokenSim = sim
			}
		}
		tokenSum += bestTokenSim
	}
	avgTokenSim := tokenSum / float64(len(qTokens))

	wholeMax := max(len([]rune(queryNorm)), len([]rune(targetNorm)))
	wholeSim := 1.0 - float64(DamerauLevenshtein(queryNorm, targetNorm))/float64(wholeMax)
	if wholeSim < 0 {
		wholeSim = 0
	}

	combined := 0.72*avgTokenSim + 0.28*wholeSim
	if avgTokenSim > combined {
		combined = 0.85*avgTokenSim + 0.15*wholeSim
	}
	return combined
}

// EscapeFTSPhrase escapes quotes for a safe SQLite FTS5 phrase token.
func EscapeFTSPhrase(tok string) string {
	return strings.ReplaceAll(tok, `"`, `""`)
}

// BuildFTSQuery builds an FTS5 AND query from normalized tokens with prefix matching on 2+ rune tokens.
func BuildFTSQuery(tokens []string) string {
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		escaped := EscapeFTSPhrase(tok)
		if escaped == "" {
			continue
		}
		if len([]rune(tok)) >= 2 {
			parts = append(parts, fmt.Sprintf(`"%s"*`, escaped))
		} else {
			parts = append(parts, fmt.Sprintf(`"%s"`, escaped))
		}
	}
	return strings.Join(parts, " ")
}
