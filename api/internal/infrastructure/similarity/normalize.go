package similarity

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var (
	tagBlockRe     = regexp.MustCompile(`(\([^)]*\)|\[[^\]]*\])`)
	multiSpaceRe   = regexp.MustCompile(`\s+`)
	arabicNumRe    = regexp.MustCompile(`^\d+$`)
	romanNumRe     = regexp.MustCompile(`^(I|II|III|IV|V|VI|VII|VIII|IX|X|XI|XII|XIII|XIV|XV|XVI|XVII|XVIII|XIX|XX)$`)
	revTagRe       = regexp.MustCompile(`(?i)^rev\s*[a-z0-9.]+|^v\d+(?:\.\d+)*$`)
	hackTagRe      = regexp.MustCompile(`(?i)\b(hack|romhack|rom hack|traducao|tradução|translation|translated|mod|modded|patched|bootleg)\b`)
	regionPattern  = regexp.MustCompile(`(?i)^(usa|europe|japan|world|brazil|brasil|uk|france|germany|spain|italy|korea|australia|asia|china|taiwan|en|pt|es|fr|de|ja|eu|us|jp|pal|ntsc|u|e|j|w)(?:\s*,\s*(usa|europe|japan|world|brazil|en|pt|es|fr|de|ja|u|e|j|w))*$`)
)

// NormalizedTitle preserves both original display strings and normalized comparison features.
type NormalizedTitle struct {
	Original        string
	DisplayClean    string
	Core            string
	Tokens          []string
	Tags            []string
	Region          *string
	Revision        *string
	SequenceNumbers []int
	HackFlag        bool
}

// NormalizeTitle extracts tags/regions/revisions/sequence numbers and folds Unicode/accents/case.
func NormalizeTitle(original string) NormalizedTitle {
	trimmed := strings.TrimSpace(original)
	if trimmed == "" {
		return NormalizedTitle{Original: original}
	}

	rawTags := tagBlockRe.FindAllString(trimmed, -1)
	tags := make([]string, 0, len(rawTags))
	var region *string
	var revision *string
	hackFlag := false

	for _, rt := range rawTags {
		inner := strings.TrimSpace(rt[1 : len(rt)-1])
		if inner == "" {
			continue
		}
		tags = append(tags, inner)
		if hackTagRe.MatchString(inner) {
			hackFlag = true
		}
		if region == nil && regionPattern.MatchString(inner) {
			val := inner
			region = &val
		}
		if revision == nil && revTagRe.MatchString(inner) {
			val := inner
			revision = &val
		}
	}

	withoutTags := strings.TrimSpace(tagBlockRe.ReplaceAllString(trimmed, " "))
	withoutTags = multiSpaceRe.ReplaceAllString(withoutTags, " ")
	withoutTags = strings.TrimSpace(strings.TrimRight(withoutTags, "-:,"))
	if withoutTags == "" {
		withoutTags = trimmed
	}

	rawTokensForRoman := splitRawWords(withoutTags)
	seqNums := make([]int, 0, 2)
	canonicalParts := make([]string, 0, len(rawTokensForRoman))

	for _, w := range rawTokensForRoman {
		if romanNumRe.MatchString(w) {
			if n, ok := romanToInt(w); ok {
				seqNums = append(seqNums, n)
				canonicalParts = append(canonicalParts, strconv.Itoa(n))
				continue
			}
		}
		foldedWord := FoldASCII(w)
		if foldedWord == "" {
			continue
		}
		for _, sub := range strings.Fields(foldedWord) {
			if arabicNumRe.MatchString(sub) {
				if n, err := strconv.Atoi(sub); err == nil && n > 0 && n < 100 {
					seqNums = append(seqNums, n)
				}
			}
			canonicalParts = append(canonicalParts, sub)
		}
	}

	core := strings.Join(canonicalParts, " ")
	return NormalizedTitle{
		Original:        trimmed,
		DisplayClean:    withoutTags,
		Core:            core,
		Tokens:          canonicalParts,
		Tags:            tags,
		Region:          region,
		Revision:        revision,
		SequenceNumbers: seqNums,
		HackFlag:        hackFlag,
	}
}

// FoldASCII performs Unicode NFD decomposition, strips diacritics, lowercases,
// replaces punctuation with spaces, and collapses whitespace.
func FoldASCII(s string) string {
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

// NormalizePlatform normalizes a platform label for blocking.
func NormalizePlatform(platform string) string {
	return FoldASCII(platform)
}

func splitRawWords(s string) []string {
	var words []string
	var cur strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}

func romanToInt(s string) (int, bool) {
	vals := map[byte]int{'I': 1, 'V': 5, 'X': 10}
	total := 0
	for i := 0; i < len(s); i++ {
		v, ok := vals[s[i]]
		if !ok {
			return 0, false
		}
		if i+1 < len(s) {
			if next, okNext := vals[s[i+1]]; okNext && next > v {
				total -= v
				continue
			}
		}
		total += v
	}
	return total, total > 0
}
