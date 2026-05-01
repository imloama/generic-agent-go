package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
)

// wsIncoming is a client-to-server WebSocket message.
type wsIncoming struct {
	Type    string   `json:"type"`              // "message" or "abort"
	Content string   `json:"content,omitempty"` // for "message"
	Images  []string `json:"images,omitempty"`  // for "message"
}

// wsOutgoing is a server-to-client WebSocket message.
type wsOutgoing struct {
	Type    string `json:"type"`               // "agent_chunk", "agent_done", "error", "status"
	Content string `json:"content,omitempty"`  // text content
	Source  string `json:"source,omitempty"`   // "user", "task", "reflect", "system"
	Message string `json:"message,omitempty"`  // for error type
	Running bool   `json:"running,omitempty"`  // for status type
	Name    string `json:"name,omitempty"`     // for tool_call / tool_result types
	Args    any    `json:"args,omitempty"`     // for tool_call type
	Result  string `json:"result,omitempty"`   // for tool_result type
}

// handleWebSocket handles WebSocket connections at /api/v1/ws.
//
// Client-to-Server messages:
//
//	{"type": "message", "content": "...", "images": [...]}
//	{"type": "abort"}
//
// Server-to-Client messages:
//
//	{"type": "agent_chunk", "content": "...", "source": "user"}
//	{"type": "agent_done", "content": "...", "source": "user"}
//	{"type": "error", "message": "..."}
//	{"type": "status", "running": true/false}
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := s.wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("WebSocket upgrade failed", "error", err)
		return
	}
	defer conn.Close()

	slog.Info("WebSocket client connected", "remote", conn.RemoteAddr())

	// Send initial status
	sendStatus(conn, s.orch.IsRunning())

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				slog.Error("WebSocket read error", "error", err)
			}
			break
		}

		var msg wsIncoming
		if err := json.Unmarshal(raw, &msg); err != nil {
			sendWSMessage(conn, wsOutgoing{Type: "error", Message: "invalid message format"})
			continue
		}

		switch msg.Type {
		case "message":
			s.handleWSMessage(conn, msg)
		case "abort":
			s.orch.Abort()
			sendStatus(conn, s.orch.IsRunning())
		default:
			sendWSMessage(conn, wsOutgoing{Type: "error", Message: "unknown message type: " + msg.Type})
		}
	}

	slog.Info("WebSocket client disconnected", "remote", conn.RemoteAddr())
}

// handleWSMessage processes a "message" type WebSocket event.
func (s *Server) handleWSMessage(conn *websocket.Conn, msg wsIncoming) {
	if s.orch.IsRunning() {
		sendWSMessage(conn, wsOutgoing{Type: "error", Message: "agent is already running"})
		return
	}

	if msg.Content == "" {
		sendWSMessage(conn, wsOutgoing{Type: "error", Message: "content is required"})
		return
	}

	images := msg.Images
	if images == nil {
		images = []string{}
	}

	events := s.orch.PutTask(msg.Content, "user", images)
	sendStatus(conn, true)

	// Forward events to WebSocket in a goroutine so we can keep reading.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ev := range events {
			out := wsOutgoing{Source: ev.Source}
			if ev.Error != "" {
				out.Type = "error"
				out.Message = ev.Error
			} else if ev.Done != "" {
				out.Type = "agent_done"
				out.Content = ev.Done
			} else if ev.Next != "" {
				out.Type = "agent_chunk"
				out.Content = ev.Next
			} else {
				continue
			}
			sendWSMessage(conn, out)
		}
		sendStatus(conn, s.orch.IsRunning())
	}()

	// Wait for the event forwarding to complete before returning to read loop.
	wg.Wait()
}

// sendWSMessage sends a single WebSocket message with error logging.
func sendWSMessage(conn *websocket.Conn, msg wsOutgoing) {
	data, err := json.Marshal(msg)
	if err != nil {
		slog.Error("failed to marshal WebSocket message", "error", err)
		return
	}
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		slog.Error("WebSocket write error", "error", err)
	}
}

// sendStatus sends a status message to the WebSocket client.
func sendStatus(conn *websocket.Conn, running bool) {
	sendWSMessage(conn, wsOutgoing{Type: "status", Running: running})
}
