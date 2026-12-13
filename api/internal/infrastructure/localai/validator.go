package localai

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"retrorb/api/internal/domain"
)

var htmlTag = regexp.MustCompile(`(?i)<\s*/?\s*[a-z!][^>]*>`)
var yearPattern = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)
var playersPattern = regexp.MustCompile(`(?i)\b(\d+)\s*[- ]?players?\b`)
var cooperativePattern = regexp.MustCompile(`(?i)\b(cooperative|co-op|cooperatively|cooperativo|kooperativ|koop)\b`)
var releaseYearPattern = regexp.MustCompile(`(?i)\b(?:released|published|release date)[^\n.]{0,80}?\b((?:19|20)\d{2})\b`)

func validateDescription(text string, input domain.DescriptionInput) error {
	text = strings.TrimSpace(text)
	if !utf8.ValidString(text) || len(text) < 40 || len(text) > 6000 || len(strings.Fields(text)) > 360 {
		return fmt.Errorf("invalid description length")
	}
	expectedPrefix := "## " + languageProfileFor(input.Language).overviewHeading + "\n"
	if !strings.HasPrefix(text, expectedPrefix) {
		return fmt.Errorf("missing Markdown overview")
	}
	if htmlTag.MatchString(text) || strings.Contains(text, "```") || strings.Contains(text, "<|") || strings.Contains(text, "[INST]") {
		return fmt.Errorf("unexpected markup or model control tokens")
	}
	lower := strings.ToLower(text)
	if input.Metadata.Cooperative != nil && !*input.Metadata.Cooperative && cooperativePattern.MatchString(text) {
		return fmt.Errorf("inconsistent cooperative play")
	}
	if strings.Contains(lower, "exclusive") && !strings.Contains(strings.ToLower(input.Description), "exclusive") {
		return fmt.Errorf("unsupported exclusivity claim")
	}
	for _, s := range []string{"javascript:", "data:", "as an ai", "i cannot", "i don't have", "not enough information", "system prompt", "como uma ia", "não posso", "como una ia", "als ki"} {
		if strings.Contains(lower, s) {
			return fmt.Errorf("invalid editorial output")
		}
	}
	seen := map[string]int{}
	for _, line := range strings.Split(lower, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "- "))
		if len(line) > 20 {
			seen[line]++
			if seen[line] > 1 {
				return fmt.Errorf("repeated content")
			}
		}
	}
	words := strings.Fields(lower)
	grams := map[string]int{}
	for n := 0; n+5 <= len(words); n++ {
		g := strings.Join(words[n:n+5], " ")
		grams[g]++
		if grams[g] >= 3 {
			return fmt.Errorf("repetitive generation")
		}
	}
	// Structural validation is deliberately conservative. Reject new objective
	// dates/player counts; it cannot prove the truth of all prose claims.
	source := input.Name + " " + input.Platform + " " + input.Description + " " + input.Metadata.ReleaseDate
	if expected := yearPattern.FindString(input.Metadata.ReleaseDate); expected != "" {
		for _, match := range releaseYearPattern.FindAllStringSubmatch(text, -1) {
			if match[1] != expected {
				return fmt.Errorf("inconsistent platform release year")
			}
		}
	}
	for _, year := range yearPattern.FindAllString(text, -1) {
		if !strings.Contains(source, year) {
			return fmt.Errorf("unsupported release year")
		}
	}
	for _, match := range playersPattern.FindAllStringSubmatch(text, -1) {
		if input.Metadata.Players != nil && match[1] != fmt.Sprint(*input.Metadata.Players) && !strings.Contains(strings.ToLower(input.Description), strings.ToLower(match[0])) {
			return fmt.Errorf("inconsistent player count")
		}
	}
	return nil
}
