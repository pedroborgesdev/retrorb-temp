package declarative

import (
	"encoding/base64"
	"fmt"
	stdhtml "html"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var htmlTagStripRe = regexp.MustCompile(`<[^>]*>`)

type docBudget struct {
	limit int
	used  int
}

func newDocBudget(limit int) *docBudget {
	if limit <= 0 {
		limit = MaxDocumentBudgetBytes
	}
	return &docBudget{limit: limit}
}

func (b *docBudget) consume(n int) error {
	if b == nil || n <= 0 {
		return nil
	}
	if b.used+n > b.limit {
		return &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("document extraction budget of %d bytes exceeded", b.limit),
		}
	}
	b.used += n
	return nil
}

// ApplyStringTransforms runs a bounded sequence of pure string transforms on val.
// It rejects inputs/outputs exceeding MaxIntermediateValueBytes before allocating
// and rejects transform chains longer than MaxTransformsPerField.
func ApplyStringTransforms(val string, transforms []TransformSpec, pageURL *url.URL) (string, error) {
	if len(transforms) > MaxTransformsPerField {
		return "", &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("transform count %d exceeds limit %d", len(transforms), MaxTransformsPerField),
		}
	}
	if len(val) > MaxIntermediateValueBytes {
		return "", &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("input value length %d exceeds limit %d", len(val), MaxIntermediateValueBytes),
		}
	}

	cur := val
	for _, tr := range transforms {
		var err error
		switch tr.Name {
		case "trim":
			cur = strings.TrimSpace(cur)
		case "collapse_whitespace":
			cur = strings.Join(strings.Fields(cur), " ")
		case "lowercase":
			cur = strings.ToLower(cur)
		case "uppercase":
			cur = strings.ToUpper(cur)
		case "title_case":
			cur = applyTitleCase(cur)
		case "strip_tags":
			cur = strings.Join(strings.Fields(stdhtml.UnescapeString(htmlTagStripRe.ReplaceAllString(cur, " "))), " ")
		case "url_unescape":
			cur, err = applyURLUnescape(cur)
		case "base64_decode":
			cur, err = applyBase64Decode(cur)
		case "strip_commas":
			cur = strings.ReplaceAll(cur, ",", "")
		case "format_bytes":
			cur = applyFormatBytes(cur)
		case "absolute_url":
			cur, err = applyAbsoluteURL(cur, pageURL)
		case "regex":
			cur, err = applyRegex(cur, tr.Regex)
		case "replace":
			cur, err = applyReplace(cur, tr.Replace)
		case "prefix":
			cur, err = applyPrefix(cur, tr.Affix)
		case "suffix":
			cur, err = applySuffix(cur, tr.Affix)
		case "map_values":
			cur = applyMapValues(cur, tr.MapValues)
		case "parse_int", "parse_float":
			return "", &Error{
				Category: CategoryTransform,
				Message:  fmt.Sprintf("numeric transform %q cannot be applied in string pipeline", tr.Name),
			}
		default:
			return "", &Error{
				Category: CategoryTransform,
				Message:  fmt.Sprintf("unknown transform %q", tr.Name),
			}
		}
		if err != nil {
			return "", err
		}
		if len(cur) > MaxIntermediateValueBytes {
			return "", &Error{
				Category: CategoryTransform,
				Message:  fmt.Sprintf("transformed value length %d exceeds limit %d", len(cur), MaxIntermediateValueBytes),
			}
		}
	}
	return cur, nil
}

// ApplyIntTransforms runs string transforms followed by optional parse_int.
func ApplyIntTransforms(val string, transforms []TransformSpec, pageURL *url.URL) (int, error) {
	if len(transforms) > MaxTransformsPerField {
		return 0, &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("transform count %d exceeds limit %d", len(transforms), MaxTransformsPerField),
		}
	}
	strTransforms := transforms
	if len(transforms) > 0 && transforms[len(transforms)-1].Name == "parse_int" {
		strTransforms = transforms[:len(transforms)-1]
	}
	s, err := ApplyStringTransforms(val, strTransforms, pageURL)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, &Error{
			Category: CategoryTransform,
			Message:  "failed to parse integer",
			Err:      err,
		}
	}
	return n, nil
}

// ApplyFloatTransforms runs string transforms followed by optional parse_float.
func ApplyFloatTransforms(val string, transforms []TransformSpec, pageURL *url.URL) (float64, error) {
	if len(transforms) > MaxTransformsPerField {
		return 0, &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("transform count %d exceeds limit %d", len(transforms), MaxTransformsPerField),
		}
	}
	strTransforms := transforms
	if len(transforms) > 0 && transforms[len(transforms)-1].Name == "parse_float" {
		strTransforms = transforms[:len(transforms)-1]
	}
	s, err := ApplyStringTransforms(val, strTransforms, pageURL)
	if err != nil {
		return 0, err
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, &Error{
			Category: CategoryTransform,
			Message:  "failed to parse finite float",
			Err:      err,
		}
	}
	return f, nil
}

func applyAbsoluteURL(raw string, pageURL *url.URL) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if hasControlChars(trimmed) || strings.Contains(trimmed, "\\") {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "URL contains forbidden characters",
		}
	}
	if pageURL == nil {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "missing effective page URL for relative resolution",
		}
	}
	ref, err := url.Parse(trimmed)
	if err != nil {
		return "", &Error{
			Category: CategoryUnsafeURL,
			Message:  "invalid URL syntax",
			Err:      err,
		}
	}
	resolved := pageURL.ResolveReference(ref).String()
	if len(resolved) > MaxIntermediateValueBytes {
		return "", &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("resolved URL exceeds limit %d", MaxIntermediateValueBytes),
		}
	}
	return resolved, nil
}

func applyRegex(val string, cfg *RegexTransformSpec) (string, error) {
	if cfg == nil || cfg.Pattern == "" || len(cfg.Pattern) > MaxRegexPatternBytes {
		return "", &Error{
			Category: CategoryTransform,
			Message:  "invalid regex transform configuration",
		}
	}
	re, err := regexp.Compile(cfg.Pattern)
	if err != nil {
		return "", &Error{
			Category: CategoryTransform,
			Message:  "invalid RE2 regex pattern",
			Err:      err,
		}
	}
	matches := re.FindStringSubmatch(val)
	if matches == nil || cfg.Group < 0 || cfg.Group >= len(matches) {
		return "", &Error{
			Category: CategoryTransform,
			Message:  "regex did not match",
		}
	}
	return matches[cfg.Group], nil
}

func applyReplace(val string, cfg *ReplaceTransformSpec) (string, error) {
	if cfg == nil || cfg.Old == "" {
		return "", &Error{
			Category: CategoryTransform,
			Message:  "invalid replace transform configuration",
		}
	}
	count := -1
	if cfg.Count != nil {
		count = *cfg.Count
	}
	if count == 0 {
		return val, nil
	}
	occurrences := strings.Count(val, cfg.Old)
	if count > 0 && occurrences > count {
		occurrences = count
	}
	if occurrences == 0 {
		return val, nil
	}
	delta := len(cfg.New) - len(cfg.Old)
	if delta > 0 {
		// Check for overflow and intermediate limit BEFORE allocating replacement string.
		if occurrences > (MaxIntermediateValueBytes-len(val))/delta {
			return "", &Error{
				Category: CategoryTransform,
				Message:  fmt.Sprintf("replace output would exceed limit %d bytes", MaxIntermediateValueBytes),
			}
		}
	}
	return strings.Replace(val, cfg.Old, cfg.New, count), nil
}

func applyPrefix(val string, cfg *AffixTransformSpec) (string, error) {
	if cfg == nil {
		return "", &Error{
			Category: CategoryTransform,
			Message:  "invalid prefix transform configuration",
		}
	}
	if len(cfg.Value)+len(val) > MaxIntermediateValueBytes {
		return "", &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("prefix output would exceed limit %d bytes", MaxIntermediateValueBytes),
		}
	}
	return cfg.Value + val, nil
}

func applySuffix(val string, cfg *AffixTransformSpec) (string, error) {
	if cfg == nil {
		return "", &Error{
			Category: CategoryTransform,
			Message:  "invalid suffix transform configuration",
		}
	}
	if len(val)+len(cfg.Value) > MaxIntermediateValueBytes {
		return "", &Error{
			Category: CategoryTransform,
			Message:  fmt.Sprintf("suffix output would exceed limit %d bytes", MaxIntermediateValueBytes),
		}
	}
	return val + cfg.Value, nil
}

func applyTitleCase(val string) string {
	words := strings.Fields(val)
	for i, w := range words {
		runes := []rune(w)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			words[i] = string(runes)
		}
	}
	return strings.Join(words, " ")
}

func applyURLUnescape(val string) (string, error) {
	decoded, err := url.PathUnescape(val)
	if err != nil {
		return val, nil
	}
	if hasControlChars(decoded) {
		return "", &Error{
			Category: CategoryTransform,
			Message:  "url_unescape produced forbidden control characters",
		}
	}
	return decoded, nil
}

func applyBase64Decode(val string) (string, error) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return "", nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		decoded, err := enc.DecodeString(trimmed)
		if err != nil {
			continue
		}
		text := string(decoded)
		if strings.ContainsRune(text, '\x00') {
			continue
		}
		return strings.Join(strings.Fields(text), " "), nil
	}
	return "", &Error{
		Category: CategoryTransform,
		Message:  "failed to decode base64 value",
	}
}

func applyFormatBytes(val string) string {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return ""
	}
	size, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || size < 0 || math.IsNaN(size) || math.IsInf(size, 0) {
		return trimmed
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	idx := 0
	for size >= 1000 && idx < len(units)-1 {
		size /= 1000
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%d B", int(size))
	}
	num := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", size), "0"), ".")
	return fmt.Sprintf("%s %s", num, units[idx])
}

func applyMapValues(val string, mapping map[string]string) string {
	if len(mapping) == 0 {
		return val
	}
	needle := strings.ToLower(strings.TrimSpace(val))
	for k, v := range mapping {
		if strings.ToLower(strings.TrimSpace(k)) == needle {
			return v
		}
	}
	return val
}
