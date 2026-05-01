package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
)

// chatRequest is the JSON body for POST /api/v1/chat.
type chatRequest struct {
	Message string   `json:"message"`
	Images  []string `json:"images,omitempty"`
}

// handleChat handles POST /api/v1/chat.
// It submits a task to the orchestrator and streams DisplayEvent objects as SSE.
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"invalid request body: %s"}`, err.Error()), http.StatusBadRequest)
		return
	}

	if req.Message == "" {
		http.Error(w, `{"error":"message is required"}`, http.StatusBadRequest)
		return
	}

	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, canFlush := w.(http.Flusher)

	// Submit task to orchestrator
	events := s.orch.PutTask(req.Message, "user", req.Images)

	// Stream events
	for ev := range events {
		data, err := json.Marshal(ev)
		if err != nil {
			slog.Error("failed to marshal display event", "error", err)
			continue
		}
		fmt.Fprintf(w, "data: %s\n\n", data)
		if canFlush {
			flusher.Flush()
		}
	}

	// Send final [DONE] sentinel
	fmt.Fprint(w, "data: [DONE]\n\n")
	if canFlush {
		flusher.Flush()
	}
}

// handleHistory handles GET /api/v1/history.
// Returns the conversation history as a JSON array of strings.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	history := s.orch.GetHistory()
	if history == nil {
		history = []string{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(history)
}

// handleAbort handles POST /api/v1/abort.
// Aborts the currently running task.
func (s *Server) handleAbort(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	s.orch.Abort()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

// handleConfig handles GET/PUT /api/v1/config.
// GET returns the current config; PUT triggers a hot-reload.
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		config := s.orch.GetConfig()
		if config == nil {
			config = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(config)

	default:
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

// handleLLMs handles GET /api/v1/llms.
// Returns the list of available LLM providers.
func (s *Server) handleLLMs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	llms := s.orch.ListLLMs()
	if llms == nil {
		llms = [][3]any{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(llms)
}

// writeJSONError writes a JSON error response.
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// abortOnContextCancel watches the request context and aborts the orchestrator if cancelled.
// Returns a stop function.
func abortOnContextCancel(ctx context.Context, orch Orchestrator) func() {
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			orch.Abort()
		case <-stop:
		}
	}()
	return func() { close(stop) }
}
