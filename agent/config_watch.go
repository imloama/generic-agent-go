package agent

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/imloama/generic-agent/llm"
)

// configWatcher manages fsnotify-based config hot-reload.
type configWatcher struct {
	orch       *Orchestrator
	watcher    *fsnotify.Watcher
	configPath string

	mu        sync.Mutex
	lastReload time.Time
}

// WatchConfig starts watching the config file for changes.
// When the file changes, it validates the new config and reloads LLM sessions.
// Invalid configs are rejected with a warning — the old config is kept.
func (o *Orchestrator) WatchConfig(ctx context.Context) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create config watcher: %w", err)
	}

	cw := &configWatcher{
		orch:       o,
		watcher:    watcher,
		configPath: o.configPath,
	}

	// Watch the config file's directory (more reliable than watching the file directly)
	configDir := filepath.Dir(o.configPath)
	if err := watcher.Add(configDir); err != nil {
		watcher.Close()
		return fmt.Errorf("watch config dir %s: %w", configDir, err)
	}

	go cw.watchLoop(ctx)
	slog.Info("config hot-reload watching", "path", o.configPath)
	return nil
}

// watchLoop processes fsnotify events with debouncing.
func (cw *configWatcher) watchLoop(ctx context.Context) {
	defer cw.watcher.Close()

	// Debounce: collect events within this window to avoid duplicate reloads
	var debounceTimer *time.Timer
	configBase := filepath.Base(cw.configPath)

	for {
		select {
		case <-ctx.Done():
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			return

		case event, ok := <-cw.watcher.Events:
			if !ok {
				return
			}
			// Only react to our config file
			if filepath.Base(event.Name) != configBase {
				continue
			}
			// Only react to Write, Create, or Rename events
			if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
				continue
			}

			// Debounce: reset timer on each event
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = time.AfterFunc(500*time.Millisecond, func() {
				cw.reload()
			})

		case err, ok := <-cw.watcher.Errors:
			if !ok {
				return
			}
			slog.Warn("config watcher error", "error", err)
		}
	}
}

// reload validates and applies the new config.
func (cw *configWatcher) reload() {
	cw.mu.Lock()
	defer cw.mu.Unlock()

	// Rate limit: don't reload more than once per second
	if time.Since(cw.lastReload) < time.Second {
		return
	}
	cw.lastReload = time.Now()

	slog.Info("config file changed, validating new config")

	// Step 1: Validate new config by parsing it
	newProviders, err := llm.LoadConfig(cw.configPath)
	if err != nil {
		slog.Warn("config reload rejected: invalid config", "error", err)
		return
	}

	// Step 2: Validate that all non-mixin providers can be created
	for _, cfg := range newProviders {
		if cfg.Type == "mixin" {
			continue
		}
		if cfg.APIKey == "" {
			slog.Warn("config reload rejected: missing api_key", "provider", cfg.Name)
			return
		}
		if cfg.Model == "" {
			slog.Warn("config reload rejected: missing model", "provider", cfg.Name)
			return
		}
	}

	// Step 3: Save current history for transfer
	o := cw.orch
	o.mu.Lock()
	var history []llm.Message
	if o.currentLLM != nil && o.currentLLM.Backend() != nil {
		history = o.currentLLM.Backend().GetHistory()
	}
	oldClientIndex := o.clientIndex
	oldProviders := o.providers
	o.mu.Unlock()

	// Step 4: Build new clients
	var clients []llm.ToolClient
	var mixinConfigs []llm.ProviderConfig
	var mixinIndices []int

	for _, cfg := range newProviders {
		if cfg.Type == "mixin" {
			mixinConfigs = append(mixinConfigs, cfg)
			mixinIndices = append(mixinIndices, len(clients))
			clients = append(clients, nil)
			continue
		}
		backend, err := llm.CreateBackend(cfg)
		if err != nil {
			slog.Warn("config reload: skip provider", "name", cfg.Name, "error", err)
			continue
		}
		client := llm.CreateToolClient(backend, cfg)
		clients = append(clients, client)
	}

	// Resolve mixins
	for i, mixinCfg := range mixinConfigs {
		idx := mixinIndices[i]
		primary := findClientByName(clients, newProviders, mixinCfg.Primary)
		secondary := findClientByName(clients, newProviders, mixinCfg.Secondary)
		if primary == nil || secondary == nil {
			slog.Warn("config reload: skip mixin", "name", mixinCfg.Name)
			continue
		}
		mixin := llm.CreateMixinBackend(mixinCfg, primary.Backend(), secondary.Backend())
		clients[idx] = llm.CreateToolClient(mixin, mixinCfg)
	}

	if len(clients) == 0 {
		slog.Warn("config reload rejected: no valid providers in new config")
		return
	}

	// Step 5: Apply new config atomically
	o.mu.Lock()
	o.providers = newProviders
	o.clients = clients

	// Keep the same client index if possible
	if oldClientIndex < len(clients) {
		o.clientIndex = oldClientIndex
	} else {
		o.clientIndex = 0
	}
	o.currentLLM = clients[o.clientIndex]

	// Transfer history to new backend
	if len(history) > 0 && o.currentLLM.Backend() != nil {
		o.currentLLM.Backend().SetHistory(history)
	}
	o.mu.Unlock()

	slog.Info("config reloaded successfully",
		"providers", len(newProviders),
		"clients", len(clients),
		"old_providers", len(oldProviders),
	)
}
