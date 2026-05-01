import { useState, useRef, useEffect, useCallback } from 'react';
import { sendMessage, abortTask } from './api.js';
import './App.css';

function App() {
  const [messages, setMessages] = useState([]);
  const [input, setInput] = useState('');
  const [streaming, setStreaming] = useState(false);
  const [connected, setConnected] = useState(true);
  const [error, setError] = useState(null);
  const abortRef = useRef(null);
  const messagesEndRef = useRef(null);
  const inputRef = useRef(null);

  const scrollToBottom = useCallback(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, []);

  useEffect(() => {
    scrollToBottom();
  }, [messages, scrollToBottom]);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const handleSend = useCallback(async () => {
    const text = input.trim();
    if (!text || streaming) return;

    setInput('');
    setError(null);

    const userMsg = { id: Date.now(), role: 'user', content: text };
    const agentMsg = { id: Date.now() + 1, role: 'agent', content: '' };
    setMessages(prev => [...prev, userMsg, agentMsg]);
    setStreaming(true);

    const controller = new AbortController();
    abortRef.current = controller;

    try {
      await sendMessage(
        text,
        (event) => {
          if (event.error) {
            setMessages(prev => {
              const updated = [...prev];
              const last = updated[updated.length - 1];
              if (last.role === 'agent') {
                updated[updated.length - 1] = { ...last, content: last.content + (last.content ? '\n\n' : '') + `[Error] ${event.error}` };
              }
              return updated;
            });
          } else if (event.next) {
            setMessages(prev => {
              const updated = [...prev];
              const last = updated[updated.length - 1];
              if (last.role === 'agent') {
                updated[updated.length - 1] = { ...last, content: last.content + event.next };
              }
              return updated;
            });
          } else if (event.done) {
            setMessages(prev => {
              const updated = [...prev];
              const last = updated[updated.length - 1];
              if (last.role === 'agent') {
                updated[updated.length - 1] = { ...last, content: event.done };
              }
              return updated;
            });
          }
        },
        controller.signal,
      );
    } catch (err) {
      if (err.name !== 'AbortError') {
        setError(err.message);
        setMessages(prev => {
          const updated = [...prev];
          const last = updated[updated.length - 1];
          if (last.role === 'agent' && !last.content) {
            updated[updated.length - 1] = { ...last, content: `[Failed] ${err.message}` };
          }
          return updated;
        });
      }
      setConnected(false);
    } finally {
      setStreaming(false);
      abortRef.current = null;
      inputRef.current?.focus();
    }
  }, [input, streaming]);

  const handleAbort = useCallback(async () => {
    if (abortRef.current) {
      abortRef.current.abort();
      abortRef.current = null;
    }
    try {
      await abortTask();
    } catch {}
    setStreaming(false);
  }, []);

  const handleKeyDown = useCallback((e) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      handleSend();
    }
  }, [handleSend]);

  return (
    <div className="app">
      <header className="header">
        <h1>GenericAgent</h1>
        <div className="header-right">
          <span className={`status-dot ${connected ? 'online' : 'offline'}`} />
          <span className="status-text">{connected ? 'Connected' : 'Disconnected'}</span>
          {streaming && (
            <button className="abort-btn" onClick={handleAbort}>
              Abort
            </button>
          )}
        </div>
      </header>

      <div className="messages">
        {messages.length === 0 && (
          <div className="empty-state">
            <p>Send a message to get started.</p>
          </div>
        )}
        {messages.map((msg) => (
          <div key={msg.id} className={`message message-${msg.role}`}>
            <div className="message-label">{msg.role === 'user' ? 'You' : 'Agent'}</div>
            <div className="message-content">
              {msg.content || (msg.role === 'agent' && streaming ? '...' : '')}
            </div>
          </div>
        ))}
        <div ref={messagesEndRef} />
      </div>

      {error && (
        <div className="error-bar">
          {error}
          <button onClick={() => setError(null)}>Dismiss</button>
        </div>
      )}

      <div className="input-bar">
        <textarea
          ref={inputRef}
          className="input-field"
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={handleKeyDown}
          placeholder="Type a message... (Enter to send, Shift+Enter for newline)"
          rows={1}
          disabled={streaming}
        />
        <button
          className="send-btn"
          onClick={handleSend}
          disabled={streaming || !input.trim()}
        >
          Send
        </button>
      </div>
    </div>
  );
}

export default App;
