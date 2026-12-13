package htmlutil

import (
	"encoding/json"
	stdhtml "html"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var spaceCollapseRe = regexp.MustCompile(`\s+`)

func ParseHTML(raw string) (*html.Node, error) {
	return html.Parse(strings.NewReader(raw))
}

func FindFirst(root *html.Node, match func(*html.Node) bool) *html.Node {
	if root == nil {
		return nil
	}
	var found *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != nil {
			return
		}
		if n.Type == html.ElementNode && match(n) {
			found = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
}

func FindAll(root *html.Node, match func(*html.Node) bool) []*html.Node {
	if root == nil {
		return nil
	}
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && match(n) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func Attr(node *html.Node, key string) (string, bool) {
	if node == nil {
		return "", false
	}
	lowerKey := strings.ToLower(key)
	for _, a := range node.Attr {
		if strings.ToLower(a.Key) == lowerKey {
			return a.Val, true
		}
	}
	return "", false
}

func HasClass(node *html.Node, className string) bool {
	cls, ok := Attr(node, "class")
	if !ok {
		return false
	}
	for _, field := range strings.Fields(cls) {
		if field == className {
			return true
		}
	}
	return false
}

func HasClassSubstring(node *html.Node, marker string) bool {
	cls, ok := Attr(node, "class")
	if !ok {
		return false
	}
	return strings.Contains(cls, marker)
}

func CollapseSpaces(s string) string {
	return strings.TrimSpace(spaceCollapseRe.ReplaceAllString(s, " "))
}

func Text(node *html.Node) string {
	if node == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "script" || tag == "style" || tag == "svg" {
				return
			}
			b.WriteByte(' ')
		} else if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode {
			b.WriteByte(' ')
		}
	}
	walk(node)
	return CollapseSpaces(b.String())
}

func ParagraphText(node *html.Node) string {
	if node == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "script" || tag == "style" || tag == "svg" {
				return
			}
			if tag == "br" {
				b.WriteByte('\n')
				return
			}
		} else if n.Type == html.TextNode {
			b.WriteString(strings.ReplaceAll(n.Data, "\r", ""))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode && strings.ToLower(n.Data) == "p" {
			b.WriteString("\n\n")
		}
	}
	walk(node)

	lines := strings.Split(b.String(), "\n")
	paragraphs := make([]string, 0, len(lines))
	for _, line := range lines {
		cleaned := CollapseSpaces(line)
		if cleaned != "" {
			paragraphs = append(paragraphs, cleaned)
		}
	}
	return strings.Join(paragraphs, "\n\n")
}

func ExtractJSONLDVideoGame(root *html.Node) map[string]any {
	scripts := FindAll(root, func(n *html.Node) bool {
		if n.Data != "script" {
			return false
		}
		t, ok := Attr(n, "type")
		return ok && strings.EqualFold(strings.TrimSpace(t), "application/ld+json")
	})

	for _, script := range scripts {
		if script.FirstChild == nil {
			continue
		}
		raw := strings.TrimSpace(stdhtml.UnescapeString(script.FirstChild.Data))
		if raw == "" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			continue
		}
		candidates := []any{payload}
		if graph, ok := payload["@graph"]; ok {
			switch typed := graph.(type) {
			case []any:
				candidates = append(candidates, typed...)
			case map[string]any:
				candidates = append(candidates, typed)
			}
		}
		for _, cand := range candidates {
			obj, ok := cand.(map[string]any)
			if !ok {
				continue
			}
			if isVideoGameType(obj["@type"]) {
				return obj
			}
		}
	}
	return nil
}

func isVideoGameType(value any) bool {
	switch t := value.(type) {
	case string:
		return t == "VideoGame"
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok && s == "VideoGame" {
				return true
			}
		}
	}
	return false
}

func SafeURLJoin(baseURL, candidate string) string {
	base, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(candidate)
	if err != nil {
		return ""
	}
	return base.ResolveReference(ref).String()
}

func ValidateGameURL(rawURL, domain string) bool {
	if rawURL == "" || len(rawURL) > 2048 || strings.Contains(rawURL, "\\") {
		return false
	}
	for i := 0; i < len(rawURL); i++ {
		if rawURL[i] < 33 {
			return false
		}
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if parsed.Scheme != "https" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if strings.Contains(rawURL, "#") {
		return false
	}
	if parsed.Port() != "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	lowerDomain := strings.TrimPrefix(strings.ToLower(domain), "www.")
	if host != lowerDomain && !strings.HasSuffix(host, "."+lowerDomain) {
		return false
	}
	if strings.Trim(parsed.Path, "/") == "" {
		return false
	}
	return true
}
