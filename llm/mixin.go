package llm

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// MixinBackend wraps primary and secondary LLMBackends with failover.
// On primary failure, it falls back to secondary and springs back to primary
// after the configured interval.
type MixinBackend struct {
	primary   LLMBackend
	secondary LLMBackend
	interval  time.Duration

	active     LLMBackend
	lastFail   time.Time
	mu         sync.Mutex
}

// NewMixinBackend creates a MixinBackend wrapping primary and secondary backends.
// After primary fails, it uses secondary for the given interval (seconds) before
// trying primary again.
func NewMixinBackend(primary, secondary LLMBackend, intervalSec int) *MixinBackend {
	return &MixinBackend{
		primary:   primary,
		secondary: secondary,
		interval:  time.Duration(intervalSec) * time.Second,
		active:    primary,
	}
}

// ChatStream tries the active backend and falls back on error.
func (b *MixinBackend) ChatStream(ctx context.Context, req *ChatRequest) (*StreamResult, error) {
	backend := b.getActive()

	result, err := backend.ChatStream(ctx, req)
	if err != nil && backend == b.primary {
		slog.Warn("mixin: primary ChatStream failed, falling back to secondary", "error", err)
		b.markFailed()
		result, err = b.secondary.ChatStream(ctx, req)
		if err != nil {
			return nil, err
		}
	}
	return result, err
}

// Chat tries the active backend and falls back on error.
func (b *MixinBackend) Chat(ctx context.Context, req *ChatRequest) (*Response, error) {
	backend := b.getActive()

	result, err := backend.Chat(ctx, req)
	if err != nil && backend == b.primary {
		slog.Warn("mixin: primary Chat failed, falling back to secondary", "error", err)
		b.markFailed()
		result, err = b.secondary.Chat(ctx, req)
		if err != nil {
			return nil, err
		}
	}
	return result, err
}

// GetHistory returns history from the current active backend.
func (b *MixinBackend) GetHistory() []Message {
	return b.getActive().GetHistory()
}

// SetHistory sets history on both backends.
func (b *MixinBackend) SetHistory(messages []Message) {
	b.primary.SetHistory(messages)
	b.secondary.SetHistory(messages)
}

// TrimHistory trims history on both backends.
func (b *MixinBackend) TrimHistory(maxTokens int) {
	b.primary.TrimHistory(maxTokens)
	b.secondary.TrimHistory(maxTokens)
}

// GetModel returns the model from the current active backend.
func (b *MixinBackend) GetModel() string {
	return b.getActive().GetModel()
}

// GetName returns the name identifying this mixin backend.
func (b *MixinBackend) GetName() string {
	return "mixin(" + b.primary.GetName() + "+" + b.secondary.GetName() + ")"
}

// SetExtraSystemPrompt sets extra system prompt on both backends.
func (b *MixinBackend) SetExtraSystemPrompt(prompt string) {
	b.primary.SetExtraSystemPrompt(prompt)
	b.secondary.SetExtraSystemPrompt(prompt)
}

// getActive returns the current active backend, springing back to primary
// if the failover interval has elapsed since the last failure.
func (b *MixinBackend) getActive() LLMBackend {
	b.mu.Lock()
	defer b.mu.Unlock()

	// If currently on secondary, check if we should spring back to primary
	if b.active == b.secondary && !b.lastFail.IsZero() {
		if time.Since(b.lastFail) >= b.interval {
			slog.Info("mixin: springing back to primary backend", "backend", b.primary.GetName())
			b.active = b.primary
		}
	}

	return b.active
}

// markFailed records a primary failure and switches to secondary.
func (b *MixinBackend) markFailed() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active = b.secondary
	b.lastFail = time.Now()
}
