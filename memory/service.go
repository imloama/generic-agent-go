package memory

import "context"

// SOPMeta is metadata for a task SOP (Standard Operating Procedure).
type SOPMeta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	LastUpdated string `json:"last_updated"`
	AccessCount int    `json:"access_count"`
}

// MemoryService abstracts access to the layered memory system (L0-L4).
type MemoryService interface {
	// Layer operations
	ReadLayer(ctx context.Context, layer string) ([]byte, error)
	WriteLayer(ctx context.Context, layer string, content []byte) error
	PatchLayer(ctx context.Context, layer string, old, new string) error

	// SOP operations
	ListSOPs(ctx context.Context) ([]SOPMeta, error)
	ReadSOP(ctx context.Context, name string) ([]byte, error)
	WriteSOP(ctx context.Context, name string, content []byte) error

	// Insight index (L1)
	GetInsightIndex(ctx context.Context) (string, error)
	UpdateInsightIndex(ctx context.Context, content string) error

	// Access tracking
	LogAccess(ctx context.Context, path string) error
}

// Layer constants for the memory system.
const (
	LayerL0MetaRules   = "L0" // memory_management_sop.md
	LayerL1InsightIdx  = "L1" // global_mem_insight.txt
	LayerL2GlobalFacts = "L2" // global_mem.txt
	LayerL3SOPs        = "L3" // *.md, *.py SOP files
	LayerL4Archives    = "L4" // L4_raw_sessions/
)
