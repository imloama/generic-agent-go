package browser

import (
	"strings"
	"testing"
)

const testHTML = `<html><head><title>Test</title></head><body>
<nav>Navigation links</nav>
<article><h1>Title</h1><p>Content paragraph with <b>bold</b> text.</p></article>
<footer>Footer info</footer>
<script>var x = 1;</script>
<style>.cls { color: red; }</style>
</body></html>`

func TestSimplifyHTML_RemovesUnwantedTags(t *testing.T) {
	result, err := SimplifyHTML(testHTML, 0)
	if err != nil {
		t.Fatalf("SimplifyHTML() error = %v", err)
	}

	// script and style content should be removed
	if strings.Contains(result, "var x = 1") {
		t.Error("SimplifyHTML() should remove script content")
	}
	if strings.Contains(result, "color: red") {
		t.Error("SimplifyHTML() should remove style content")
	}
	// nav and footer should be removed
	if strings.Contains(result, "Navigation links") {
		t.Error("SimplifyHTML() should remove nav content")
	}
	if strings.Contains(result, "Footer info") {
		t.Error("SimplifyHTML() should remove footer content")
	}
}

func TestSimplifyHTML_ExtractsMainContent(t *testing.T) {
	result, err := SimplifyHTML(testHTML, 0)
	if err != nil {
		t.Fatalf("SimplifyHTML() error = %v", err)
	}

	// Article content should be preserved
	if !strings.Contains(result, "Title") {
		t.Error("SimplifyHTML() should preserve article heading")
	}
	if !strings.Contains(result, "Content paragraph") {
		t.Error("SimplifyHTML() should preserve article text")
	}
	if !strings.Contains(result, "bold") {
		t.Error("SimplifyHTML() should preserve inline formatting text")
	}
}

func TestSimplifyHTML_TruncatesWhenOverLimit(t *testing.T) {
	longHTML := `<html><body><p>` + strings.Repeat("abcdefghij", 200) + `</p></body></html>`

	result, err := SimplifyHTML(longHTML, 100)
	if err != nil {
		t.Fatalf("SimplifyHTML() error = %v", err)
	}

	if len(result) > 200 { // allow some overhead for truncation marker
		t.Errorf("SimplifyHTML() result length = %d, expected truncation near 100 chars", len(result))
	}
	if !strings.Contains(result, "TRUNCATED") {
		t.Error("SimplifyHTML() should include truncation marker")
	}
}

func TestSimplifyHTML_NoTruncationWhenUnderLimit(t *testing.T) {
	result, err := SimplifyHTML(testHTML, 10000)
	if err != nil {
		t.Fatalf("SimplifyHTML() error = %v", err)
	}
	if strings.Contains(result, "TRUNCATED") {
		t.Error("SimplifyHTML() should not truncate when under limit")
	}
}

func TestSimplifyHTML_FallsBackFromBody(t *testing.T) {
	// HTML without article/main tags
	html := `<html><body><p>Just a paragraph</p></body></html>`

	result, err := SimplifyHTML(html, 0)
	if err != nil {
		t.Fatalf("SimplifyHTML() error = %v", err)
	}
	if !strings.Contains(result, "Just a paragraph") {
		t.Errorf("SimplifyHTML() should fall back to body content, got: %s", result)
	}
}

func TestExtractText_PlainText(t *testing.T) {
	result, err := ExtractText(testHTML, 0)
	if err != nil {
		t.Fatalf("ExtractText() error = %v", err)
	}

	// Should contain text content
	if !strings.Contains(result, "Title") {
		t.Error("ExtractText() should contain heading text")
	}
	if !strings.Contains(result, "Content paragraph") {
		t.Error("ExtractText() should contain paragraph text")
	}
	// Should not contain HTML tags
	if strings.Contains(result, "<b>") {
		t.Error("ExtractText() should not contain HTML tags")
	}
	// Should not contain script/style content
	if strings.Contains(result, "var x") {
		t.Error("ExtractText() should not contain script content")
	}
}

func TestExtractText_Truncation(t *testing.T) {
	longHTML := `<html><body><p>` + strings.Repeat("word ", 1000) + `</p></body></html>`

	result, err := ExtractText(longHTML, 50)
	if err != nil {
		t.Fatalf("ExtractText() error = %v", err)
	}

	if !strings.Contains(result, "TRUNCATED") {
		t.Error("ExtractText() should include truncation marker")
	}
	// The truncated portion should be at most ~50 chars + marker
	prefix := strings.Split(result, "\n\n[TRUNCATED]")[0]
	if len(prefix) > 60 { // allow some slack
		t.Errorf("ExtractText() prefix length = %d, expected ~50", len(prefix))
	}
}

func TestCleanWhitespace(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "collapse multiple blank lines",
			input: "line1\n\n\n\nline2",
			want:  "line1\n\nline2",
		},
		{
			name:  "replace tabs",
			input: "hello\tworld",
			want:  "hello world",
		},
		{
			name:  "trim lines",
			input: "  hello  \n  world  ",
			want:  "hello\nworld",
		},
		{
			name:  "normalize CRLF",
			input: "line1\r\nline2",
			want:  "line1\nline2",
		},
		{
			name:  "mixed whitespace",
			input: "a\n\n\n\tb\n\n\n\nc",
			want:  "a\n\nb\n\nc",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cleanWhitespace(tt.input)
			if got != tt.want {
				t.Errorf("cleanWhitespace() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSimplifyHTML_RemovesHiddenElements(t *testing.T) {
	html := `<html><body>
<p>Visible</p>
<div hidden>Hidden by attribute</div>
<div style="display:none">Hidden by style</div>
<div style="display: none">Hidden by style with space</div>
</body></html>`

	result, err := SimplifyHTML(html, 0)
	if err != nil {
		t.Fatalf("SimplifyHTML() error = %v", err)
	}

	if !strings.Contains(result, "Visible") {
		t.Error("should contain visible content")
	}
	if strings.Contains(result, "Hidden by attribute") {
		t.Error("should remove hidden attribute elements")
	}
	if strings.Contains(result, "Hidden by style") {
		t.Error("should remove display:none elements")
	}
}
