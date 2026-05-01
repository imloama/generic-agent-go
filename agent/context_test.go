package agent

import (
	"strings"
	"testing"

	"github.com/imloama/generic-agent/llm"
)

func TestCompressHistoryTags_CompressesOldMessages(t *testing.T) {
	messages := []llm.Message{
		{Role: "user", Content: "<thinking>long thinking content here that should be compressed</thinking>"},
		{Role: "assistant", Content: "response"},
		{Role: "user", Content: "<tool_use>{\"name\":\"read_file\"}</tool_use>some text<tool_result>file content here</tool_result>"},
		{Role: "assistant", Content: "final answer"},
	}

	result := CompressHistoryTags(messages)

	// First 3 messages should be compressed, last should be untouched
	if strings.Contains(result[0].Content, "long thinking content") {
		t.Error("first message thinking content should be compressed")
	}
	if !strings.Contains(result[0].Content, "<thinking>...") {
		t.Errorf("first message should have compressed thinking tag, got: %s", result[0].Content)
	}
	if !strings.Contains(result[2].Content, "<tool_use>...") {
		t.Errorf("third message should have compressed tool_use tag, got: %s", result[2].Content)
	}
	if !strings.Contains(result[2].Content, "<tool_result>...") {
		t.Errorf("third message should have compressed tool_result tag, got: %s", result[2].Content)
	}
}

func TestCompressHistoryTags_KeepsLastMessageUncompressed(t *testing.T) {
	messages := []llm.Message{
		{Role: "user", Content: "<thinking>old thinking</thinking>text"},
		{Role: "assistant", Content: "<thinking>latest thinking should remain</thinking>final"},
	}

	result := CompressHistoryTags(messages)

	// Last message should be preserved as-is
	if result[1].Content != "<thinking>latest thinking should remain</thinking>final" {
		t.Errorf("last message should be uncompressed, got: %s", result[1].Content)
	}
}

func TestCompressHistoryTags_SingleMessage(t *testing.T) {
	messages := []llm.Message{
		{Role: "user", Content: "<thinking>only message</thinking>hello"},
	}

	result := CompressHistoryTags(messages)
	if len(result) != 1 {
		t.Fatalf("len(result) = %d, want 1", len(result))
	}
	// Single message: len <= 1, returned as-is (no compression)
	if result[0].Content != "<thinking>only message</thinking>hello" {
		t.Errorf("single message should be unchanged, got: %s", result[0].Content)
	}
}

func TestCompressHistoryTags_EmptyMessages(t *testing.T) {
	result := CompressHistoryTags(nil)
	if result != nil {
		t.Errorf("CompressHistoryTags(nil) = %v, want nil", result)
	}

	result = CompressHistoryTags([]llm.Message{})
	if len(result) != 0 {
		t.Errorf("CompressHistoryTags([]) = %d items, want 0", len(result))
	}
}

func TestCompressHistoryTags_DoesNotMutateOriginal(t *testing.T) {
	original := []llm.Message{
		{Role: "user", Content: "<thinking>secret thinking content</thinking>hello"},
		{Role: "assistant", Content: "reply"},
	}

	result := CompressHistoryTags(original)

	// Original should be unchanged
	if original[0].Content != "<thinking>secret thinking content</thinking>hello" {
		t.Errorf("original was mutated: %s", original[0].Content)
	}
	// Result should be compressed
	if !strings.Contains(result[0].Content, "<thinking>...") {
		t.Errorf("result should be compressed: %s", result[0].Content)
	}
}

func TestTrimMessagesHistory_EvictsOldest(t *testing.T) {
	// maxTokens=10, each char ~0.25 tokens, so ~40 chars per message
	// 4 messages of ~40 chars each = ~40 tokens > 10
	messages := []llm.Message{
		{Role: "system", Content: "you are helpful"}, // ~16 chars = 4 tokens
		{Role: "user", Content: strings.Repeat("a", 40)},  // 40 chars = 10 tokens
		{Role: "assistant", Content: strings.Repeat("b", 40)}, // 40 chars = 10 tokens
		{Role: "user", Content: "current question"}, // ~16 chars = 4 tokens
	}

	result := TrimMessagesHistory(messages, 10)

	// Should preserve first and last, evict middle
	if len(result) < 2 {
		t.Fatalf("len(result) = %d, want at least 2", len(result))
	}
	if result[0].Content != "you are helpful" {
		t.Errorf("first message should be system prompt, got: %s", result[0].Content)
	}
	if result[len(result)-1].Content != "current question" {
		t.Errorf("last message should be preserved, got: %s", result[len(result)-1].Content)
	}
}

func TestTrimMessagesHistory_PreservesSystemAndLast(t *testing.T) {
	messages := []llm.Message{
		{Role: "system", Content: "system prompt"},
		{Role: "user", Content: "first user"},
		{Role: "assistant", Content: "first reply"},
		{Role: "user", Content: "second user"},
		{Role: "assistant", Content: "second reply"},
		{Role: "user", Content: "current"},
	}

	result := TrimMessagesHistory(messages, 5) // very low limit forces eviction

	if result[0].Role != "system" {
		t.Errorf("first message role = %q, want %q", result[0].Role, "system")
	}
	if result[len(result)-1].Content != "current" {
		t.Errorf("last message = %q, want %q", result[len(result)-1].Content, "current")
	}
}

func TestTrimMessagesHistory_TwoMessages(t *testing.T) {
	messages := []llm.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "question"},
	}

	result := TrimMessagesHistory(messages, 1)
	if len(result) != 2 {
		t.Errorf("TrimMessagesHistory with 2 messages = %d, want 2 (always preserved)", len(result))
	}
}

func TestTrimMessagesHistory_UnderLimit(t *testing.T) {
	messages := []llm.Message{
		{Role: "system", Content: "short"},
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "there"},
		{Role: "user", Content: "ok"},
	}

	result := TrimMessagesHistory(messages, 10000) // very high limit
	if len(result) != len(messages) {
		t.Errorf("under limit: got %d messages, want %d", len(result), len(messages))
	}
}

func TestTrimMessagesHistory_WithToolCalls(t *testing.T) {
	messages := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", Content: "msg", ToolCalls: []llm.ToolCall{
			{ID: "1", Name: "run", RawArgs: strings.Repeat("x", 100)},
		}},
		{Role: "tool", Content: "result", ToolResult: &llm.ToolResult{Content: strings.Repeat("y", 100)}},
		{Role: "user", Content: "current"},
	}

	result := TrimMessagesHistory(messages, 10)

	// Should have evicted some middle messages due to large tool args/results
	if result[0].Content != "sys" {
		t.Errorf("first message should be system: %s", result[0].Content)
	}
	if result[len(result)-1].Content != "current" {
		t.Errorf("last message should be current: %s", result[len(result)-1].Content)
	}
}
