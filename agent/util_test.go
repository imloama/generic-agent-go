package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSmartFormat(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		maxLen    int
		omit      string
		wantExact bool // true = expect data unchanged
	}{
		{
			name:      "short string unchanged",
			data:      "hello",
			maxLen:    100,
			omit:      "...",
			wantExact: true,
		},
		{
			name:      "long string truncated",
			data:      strings.Repeat("a", 200),
			maxLen:    20,
			omit:      "...",
			wantExact: false,
		},
		{
			name:      "empty string",
			data:      "",
			maxLen:    10,
			omit:      "...",
			wantExact: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SmartFormat(tt.data, tt.maxLen, tt.omit)
			if tt.wantExact {
				if result != tt.data {
					t.Errorf("SmartFormat() = %q, want %q (unchanged)", result, tt.data)
				}
			} else {
				if result == tt.data {
					t.Error("SmartFormat() should have truncated")
				}
				if !strings.Contains(result, tt.omit) {
					t.Errorf("SmartFormat() should contain omit string %q, got %q", tt.omit, result)
				}
				// Check head and tail preserved
				half := tt.maxLen / 2
				head := tt.data[:half]
				tail := tt.data[len(tt.data)-half:]
				if !strings.HasPrefix(result, head) {
					t.Errorf("result should start with %q", head)
				}
				if !strings.HasSuffix(result, tail) {
					t.Errorf("result should end with %q", tail)
				}
			}
		})
	}
}

func TestExpandFileRefs(t *testing.T) {
	dir := t.TempDir()

	// Create a test file
	content := "line1\nline2\nline3\nline4\nline5\n"
filePath := filepath.Join(dir, "test.txt")
	if err := os.WriteFile(filePath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to create test file: %v", err)
	}

	tests := []struct {
		name    string
		text    string
		want    string
		wantErr bool
	}{
		{
			name: "valid file ref",
			text:  fmt.Sprintf("see {{file:%s:2:4}} for details", filePath),
			want: "see line2\nline3\nline4 for details",
		},
		{
			name: "single line ref",
			text:  fmt.Sprintf("{{file:%s:1:1}}", filePath),
			want: "line1",
		},
		{
			name: "no refs",
			text: "plain text",
			want: "plain text",
		},
		{
			name:    "nonexistent file",
			text:    "{{file:/nonexistent/path.txt:1:2}}",
			wantErr: true,
		},
		{
			name:    "out of range lines",
			text:    fmt.Sprintf("{{file:%s:1:100}}", filePath),
			wantErr: true,
		},
		{
			name:    "invalid start > end",
			text:    fmt.Sprintf("{{file:%s:5:1}}", filePath),
			wantErr: true,
		},
		{
			name: "relative path",
			text: "{{file:test.txt:1:2}}",
			want: "line1\nline2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExpandFileRefs(tt.text, dir)
			if tt.wantErr {
				if err == nil {
					t.Error("ExpandFileRefs() should return error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ExpandFileRefs() error = %v", err)
			}
			if result != tt.want {
				t.Errorf("ExpandFileRefs() = %q, want %q", result, tt.want)
			}
		})
	}
}

func TestFormatError(t *testing.T) {
	// Non-nil error should produce non-empty string with file:line
	result := FormatError(fmt.Errorf("something broke"))
	if result == "" {
		t.Error("FormatError() returned empty string for non-nil error")
	}
	if !strings.Contains(result, "something broke") {
		t.Errorf("FormatError() should contain error message: %q", result)
	}
	// Should contain file:line info
	if !strings.Contains(result, "@") {
		t.Errorf("FormatError() should contain file@line info: %q", result)
	}

	// Nil error should return empty string
	result = FormatError(nil)
	if result != "" {
		t.Errorf("FormatError(nil) = %q, want empty", result)
	}
}

func TestCompactToolArgs(t *testing.T) {
	tests := []struct {
		name string
		tool string
		args map[string]any
		want string
	}{
		{
			name: "update_working_checkpoint truncates long key_info",
			tool: "update_working_checkpoint",
			args: map[string]any{
				"key_info": strings.Repeat("x", 100),
				"_index":   0,
			},
			want: strings.Repeat("x", 60) + "...",
		},
		{
			name: "update_working_checkpoint short key_info",
			tool: "update_working_checkpoint",
			args: map[string]any{
				"key_info": "short info",
			},
			want: "short info",
		},
		{
			name: "ask_user with candidates",
			tool: "ask_user",
			args: map[string]any{
				"question":   "Continue?",
				"candidates": []any{"yes", "no"},
			},
			want: "Continue?\ncandidates:\n- yes\n- no",
		},
		{
			name: "ask_user without candidates",
			tool: "ask_user",
			args: map[string]any{
				"question": "What?",
			},
			want: "What?",
		},
		{
			name: "generic tool filters _index",
			tool: "other_tool",
			args: map[string]any{
				"_index": 0,
				"key":    "value",
			},
			want: "map[key:value]",
		},
		{
			name: "generic tool truncates long args",
			tool: "other_tool",
			args: map[string]any{
				"data": strings.Repeat("z", 200),
			},
			want: "", // just check it's truncated
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := CompactToolArgs(tt.tool, tt.args)
			if tt.name == "generic tool truncates long args" {
				if len(result) > 130 {
					t.Errorf("CompactToolArgs() result too long: %d chars", len(result))
				}
				if !strings.Contains(result, "...") {
					t.Error("CompactToolArgs() should truncate long generic args")
				}
				return
			}
			if result != tt.want {
				t.Errorf("CompactToolArgs() = %q, want %q", result, tt.want)
			}
		})
	}
}

func TestCompactToolArgs_FiltersIndexKey(t *testing.T) {
	args := map[string]any{
		"_index":  5,
		"visible": "yes",
	}
	result := CompactToolArgs("some_tool", args)
	if strings.Contains(result, "_index") {
		t.Errorf("CompactToolArgs() should filter _index key, got: %s", result)
	}
	if !strings.Contains(result, "visible") {
		t.Errorf("CompactToolArgs() should keep visible keys, got: %s", result)
	}
}
