package browser

import (
	"fmt"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Tags to completely remove (with all content).
var removeTags = []string{
	"script", "style", "noscript", "svg", "path",
	"link", "meta", "head", "button", "input",
	"select", "textarea", "form", "canvas", "video", "audio",
}

// Tags that are typically navigation/sidebar/footer.
var removeWrapperTags = []string{"nav", "footer", "aside", "header"}

// SimplifyHTML takes raw HTML and produces a simplified version
// optimized for token efficiency.
// Simplified port of Python's simphtml.optimize_html_for_tokens.
func SimplifyHTML(html string, maxChars int) (string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return "", fmt.Errorf("parse HTML: %w", err)
	}

	// Remove unwanted tags completely
	for _, tag := range removeTags {
		doc.Find(tag).Remove()
	}

	// Remove wrapper tags (nav, footer, sidebar)
	for _, tag := range removeWrapperTags {
		doc.Find(tag).Remove()
	}

	// Remove hidden elements
	doc.Find("[hidden]").Remove()
	doc.Find("[style*='display:none']").Remove()
	doc.Find("[style*='display: none']").Remove()

	// Clean attributes from remaining elements
	doc.Find("*").Each(func(i int, s *goquery.Selection) {
		if len(s.Nodes) == 0 {
			return
		}
		// Keep only href, src, alt
		attrs := s.Nodes[0].Attr
		for _, attr := range attrs {
			if attr.Key == "href" || attr.Key == "src" || attr.Key == "alt" {
				continue
			}
			s.RemoveAttr(attr.Key)
		}
	})

	// Get the main content area
	mainContent := doc.Find("article")
	if mainContent.Length() == 0 {
		mainContent = doc.Find("main")
	}
	if mainContent.Length() == 0 {
		mainContent = doc.Find("[role='main']")
	}
	if mainContent.Length() == 0 {
		mainContent = doc.Find("body")
	}
	if mainContent.Length() == 0 {
		mainContent = doc.Selection
	}

	result, err := mainContent.Html()
	if err != nil {
		result, err = doc.Html()
		if err != nil {
			return "", fmt.Errorf("serialize HTML: %w", err)
		}
	}

	result = cleanWhitespace(result)

	if maxChars > 0 && len(result) > maxChars {
		result = truncateHTML(result, maxChars)
	}

	return result, nil
}

// ExtractText extracts plain text from HTML.
func ExtractText(html string, maxChars int) (string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return "", fmt.Errorf("parse HTML: %w", err)
	}

	for _, tag := range removeTags {
		doc.Find(tag).Remove()
	}

	text := doc.Find("body").Text()
	if text == "" {
		text = doc.Text()
	}

	text = cleanWhitespace(text)

	if maxChars > 0 && len(text) > maxChars {
		text = text[:maxChars] + "\n\n[TRUNCATED]"
	}

	return text, nil
}

func cleanWhitespace(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r\n", "\n")

	lines := strings.Split(s, "\n")
	var result []string
	prevBlank := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if !prevBlank {
				result = append(result, "")
			}
			prevBlank = true
		} else {
			result = append(result, trimmed)
			prevBlank = false
		}
	}
	return strings.Join(result, "\n")
}

func truncateHTML(html string, maxChars int) string {
	if len(html) <= maxChars {
		return html
	}

	half := maxChars / 2
	head := html[:half]
	tail := html[len(html)-half:]
	saved := (len(html) - maxChars) / 1000

	return head + fmt.Sprintf("\n\n... [TRUNCATED %dk chars] ...\n\n", saved) + tail
}
