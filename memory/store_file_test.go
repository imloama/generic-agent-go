package memory

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestFileMemoryService_Init(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)

	if err := svc.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// Check directories created
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Error("base directory not created")
	}
	if _, err := os.Stat(filepath.Join(dir, "L4_raw_sessions")); os.IsNotExist(err) {
		t.Error("L4_raw_sessions directory not created")
	}

	// Check default files created
	defaults := []string{"global_mem.txt", "memory_management_sop.md"}
	for _, name := range defaults {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("default file %s not created", name)
		}
	}
}

func TestFileMemoryService_InitIdempotent(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)

	// Init twice should not error
	if err := svc.Init(); err != nil {
		t.Fatalf("first Init() error = %v", err)
	}
	if err := svc.Init(); err != nil {
		t.Fatalf("second Init() error = %v", err)
	}
}

func TestFileMemoryService_ReadWriteLayer(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	if err := svc.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	tests := []struct {
		layer   string
		content string
	}{
		{LayerL0MetaRules, "# Memory SOP v2\n"},
		{LayerL1InsightIdx, "insight data here"},
		{LayerL2GlobalFacts, "global fact: earth is round"},
	}

	for _, tt := range tests {
		t.Run(tt.layer, func(t *testing.T) {
			if err := svc.WriteLayer(ctx, tt.layer, []byte(tt.content)); err != nil {
				t.Fatalf("WriteLayer(%s) error = %v", tt.layer, err)
			}
			data, err := svc.ReadLayer(ctx, tt.layer)
			if err != nil {
				t.Fatalf("ReadLayer(%s) error = %v", tt.layer, err)
			}
			if string(data) != tt.content {
				t.Errorf("ReadLayer(%s) = %q, want %q", tt.layer, string(data), tt.content)
			}
		})
	}
}

func TestFileMemoryService_ReadLayer_L4IsDir(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	if err := svc.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// L4 is a directory, ReadLayer should fail (can't read dir as file)
	_, err := svc.ReadLayer(ctx, LayerL4Archives)
	if err == nil {
		t.Error("ReadLayer(L4) should fail because L4 maps to a directory")
	}
}

func TestFileMemoryService_PatchLayer(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	if err := svc.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// Write initial content
	content := "# Memory SOP\nLine 1\nLine 2\n"
	if err := svc.WriteLayer(ctx, LayerL0MetaRules, []byte(content)); err != nil {
		t.Fatalf("WriteLayer() error = %v", err)
	}

	// Patch unique match
	if err := svc.PatchLayer(ctx, LayerL0MetaRules, "Line 1", "Line 1 (patched)"); err != nil {
		t.Fatalf("PatchLayer() error = %v", err)
	}

	data, err := svc.ReadLayer(ctx, LayerL0MetaRules)
	if err != nil {
		t.Fatalf("ReadLayer() error = %v", err)
	}
	want := "# Memory SOP\nLine 1 (patched)\nLine 2\n"
	if string(data) != want {
		t.Errorf("after patch = %q, want %q", string(data), want)
	}
}

func TestFileMemoryService_PatchLayer_NotFound(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	if err := svc.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	err := svc.PatchLayer(ctx, LayerL0MetaRules, "nonexistent text", "replacement")
	if err == nil {
		t.Error("PatchLayer() should fail when old text not found")
	}
}

func TestFileMemoryService_PatchLayer_MultipleMatches(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	if err := svc.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// Write content with duplicate text
	content := "foo bar foo bar"
	if err := svc.WriteLayer(ctx, LayerL0MetaRules, []byte(content)); err != nil {
		t.Fatalf("WriteLayer() error = %v", err)
	}

	err := svc.PatchLayer(ctx, LayerL0MetaRules, "foo", "baz")
	if err == nil {
		t.Error("PatchLayer() should fail when multiple matches found")
	}
}

func TestFileMemoryService_ListSOPs(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	if err := svc.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// Create additional SOP files
	os.WriteFile(filepath.Join(dir, "task_sop.md"), []byte("# Task SOP"), 0644)
	os.WriteFile(filepath.Join(dir, "script.py"), []byte("# script"), 0644)

	sops, err := svc.ListSOPs(ctx)
	if err != nil {
		t.Fatalf("ListSOPs() error = %v", err)
	}

	// Should find at least: memory_management_sop.md, task_sop.md, script.py
	names := make([]string, len(sops))
	for i, s := range sops {
		names[i] = s.Name
	}
	sort.Strings(names)

	wantCount := 3 // memory_management_sop.md, task_sop.md, script.py
	if len(sops) < wantCount {
		t.Errorf("ListSOPs() returned %d SOPs, want at least %d: %v", len(sops), wantCount, names)
	}

	// Check that SOPMeta fields are populated
	for _, s := range sops {
		if s.Name == "" {
			t.Error("SOPMeta.Name is empty")
		}
		if s.LastUpdated == "" {
			t.Error("SOPMeta.LastUpdated is empty")
		}
	}
}

func TestFileMemoryService_GetInsightIndex(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	// Before file exists, should return empty string without error
	content, err := svc.GetInsightIndex(ctx)
	if err != nil {
		t.Fatalf("GetInsightIndex() on missing file error = %v", err)
	}
	if content != "" {
		t.Errorf("GetInsightIndex() on missing file = %q, want empty", content)
	}

	// After updating, should return the content
	want := "insight line 1\ninsight line 2"
	if err := svc.UpdateInsightIndex(ctx, want); err != nil {
		t.Fatalf("UpdateInsightIndex() error = %v", err)
	}

	got, err := svc.GetInsightIndex(ctx)
	if err != nil {
		t.Fatalf("GetInsightIndex() error = %v", err)
	}
	if got != want {
		t.Errorf("GetInsightIndex() = %q, want %q", got, want)
	}
}

func TestFileMemoryService_UpdateInsightIndex(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	// Write initial
	if err := svc.UpdateInsightIndex(ctx, "first version"); err != nil {
		t.Fatalf("UpdateInsightIndex() error = %v", err)
	}

	// Overwrite
	if err := svc.UpdateInsightIndex(ctx, "second version"); err != nil {
		t.Fatalf("UpdateInsightIndex() error = %v", err)
	}

	got, err := svc.GetInsightIndex(ctx)
	if err != nil {
		t.Fatalf("GetInsightIndex() error = %v", err)
	}
	if got != "second version" {
		t.Errorf("GetInsightIndex() = %q, want %q", got, "second version")
	}
}

func TestFileMemoryService_GetGlobalMemory(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	if err := svc.UpdateInsightIndex(ctx, "my insights"); err != nil {
		t.Fatalf("UpdateInsightIndex() error = %v", err)
	}

	result := svc.GetGlobalMemory(ctx, "/tmp/work")
	if result == "" {
		t.Error("GetGlobalMemory() returned empty string")
	}
	if !contains(result, "my insights") {
		t.Errorf("GetGlobalMemory() missing insights: %q", result)
	}
	if !contains(result, "/tmp/work") {
		t.Errorf("GetGlobalMemory() missing tempDir: %q", result)
	}
	if !contains(result, "[Memory]") {
		t.Errorf("GetGlobalMemory() missing [Memory] marker: %q", result)
	}
}

func TestFileMemoryService_ReadWriteSOP(t *testing.T) {
	dir := t.TempDir()
	svc := NewFileMemoryService(dir)
	ctx := context.Background()

	content := []byte("# My SOP\nStep 1\nStep 2\n")
	if err := svc.WriteSOP(ctx, "my_sop.md", content); err != nil {
		t.Fatalf("WriteSOP() error = %v", err)
	}

	data, err := svc.ReadSOP(ctx, "my_sop.md")
	if err != nil {
		t.Fatalf("ReadSOP() error = %v", err)
	}
	if string(data) != string(content) {
		t.Errorf("ReadSOP() = %q, want %q", string(data), string(content))
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
