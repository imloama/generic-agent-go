package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FileMemoryService implements MemoryService using file-based storage.
type FileMemoryService struct {
	baseDir string
	mu      sync.Mutex
}

// NewFileMemoryService creates a new file-based memory service.
func NewFileMemoryService(baseDir string) *FileMemoryService {
	return &FileMemoryService{baseDir: baseDir}
}

// BaseDir returns the base directory for memory storage.
func (s *FileMemoryService) BaseDir() string {
	return s.baseDir
}

// Ensure directories exist
func (s *FileMemoryService) Init() error {
	dirs := []string{
		s.baseDir,
		filepath.Join(s.baseDir, "L4_raw_sessions"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			return fmt.Errorf("create memory dir %s: %w", d, err)
		}
	}
	// Create default files if missing
	defaults := map[string]string{
		"global_mem.txt":         "# [Global Memory - L2]\n",
		"memory_management_sop.md": "# Memory Management SOP (L0)\n",
	}
	for name, content := range defaults {
		path := filepath.Join(s.baseDir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			os.WriteFile(path, []byte(content), 0644)
		}
	}
	return nil
}

func (s *FileMemoryService) ReadLayer(ctx context.Context, layer string) ([]byte, error) {
	path := s.layerPath(layer)
	return os.ReadFile(path)
}

func (s *FileMemoryService) WriteLayer(ctx context.Context, layer string, content []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.layerPath(layer)
	os.MkdirAll(filepath.Dir(path), 0755)
	return os.WriteFile(path, content, 0644)
}

func (s *FileMemoryService) PatchLayer(ctx context.Context, layer string, old, new string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.layerPath(layer)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := string(data)
	count := strings.Count(text, old)
	if count == 0 {
		return fmt.Errorf("未找到匹配的旧文本")
	}
	if count > 1 {
		return fmt.Errorf("找到 %d 处匹配，无法确定唯一位置", count)
	}
	updated := strings.Replace(text, old, new, 1)
	return os.WriteFile(path, []byte(updated), 0644)
}

func (s *FileMemoryService) ListSOPs(ctx context.Context) ([]SOPMeta, error) {
	entries, err := os.ReadDir(s.baseDir)
	if err != nil {
		return nil, err
	}
	var sops []SOPMeta
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".py") {
			info, _ := e.Info()
			sops = append(sops, SOPMeta{
				Name:        name,
				LastUpdated: info.ModTime().Format("2006-01-02"),
				AccessCount: 0,
			})
		}
	}
	return sops, nil
}

func (s *FileMemoryService) ReadSOP(ctx context.Context, name string) ([]byte, error) {
	path := filepath.Join(s.baseDir, name)
	return os.ReadFile(path)
}

func (s *FileMemoryService) WriteSOP(ctx context.Context, name string, content []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.baseDir, name)
	return os.WriteFile(path, content, 0644)
}

func (s *FileMemoryService) GetInsightIndex(ctx context.Context) (string, error) {
	path := filepath.Join(s.baseDir, "global_mem_insight.txt")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

func (s *FileMemoryService) UpdateInsightIndex(ctx context.Context, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.baseDir, "global_mem_insight.txt")
	return os.WriteFile(path, []byte(content), 0644)
}

func (s *FileMemoryService) LogAccess(ctx context.Context, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	statsFile := filepath.Join(s.baseDir, "file_access_stats.json")
	var stats map[string]any
	data, err := os.ReadFile(statsFile)
	if err != nil {
		stats = make(map[string]any)
	} else {
		json.Unmarshal(data, &stats)
	}

	name := filepath.Base(path)
	entry, _ := stats[name].(map[string]any)
	if entry == nil {
		entry = make(map[string]any)
	}
	entry["count"] = intVal(entry["count"]) + 1
	entry["last"] = time.Now().Format("2006-01-02")
	stats[name] = entry

	updated, _ := json.MarshalIndent(stats, "", "  ")
	return os.WriteFile(statsFile, updated, 0644)
}

func (s *FileMemoryService) layerPath(layer string) string {
	switch layer {
	case LayerL0MetaRules:
		return filepath.Join(s.baseDir, "memory_management_sop.md")
	case LayerL1InsightIdx:
		return filepath.Join(s.baseDir, "global_mem_insight.txt")
	case LayerL2GlobalFacts:
		return filepath.Join(s.baseDir, "global_mem.txt")
	case LayerL4Archives:
		return filepath.Join(s.baseDir, "L4_raw_sessions")
	default:
		return filepath.Join(s.baseDir, layer)
	}
}

// GetGlobalMemory returns the global memory prompt for injection.
// Port of Python's get_global_memory from ga.py:549-560.
func (s *FileMemoryService) GetGlobalMemory(ctx context.Context, tempDir string) string {
	var sb strings.Builder
	sb.WriteString("\n")

	insight, err := s.GetInsightIndex(ctx)
	if err != nil {
		return sb.String()
	}

	sb.WriteString(fmt.Sprintf("cwd = %s (./)\n", tempDir))
	sb.WriteString("\n[Memory] (../memory)\n")
	sb.WriteString(insight)
	sb.WriteString("\n")

	return sb.String()
}

func intVal(v any) int {
	if n, ok := v.(float64); ok {
		return int(n)
	}
	if n, ok := v.(int); ok {
		return n
	}
	return 0
}
