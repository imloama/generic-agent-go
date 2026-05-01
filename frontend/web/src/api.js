const API_BASE = '';

/**
 * Send a chat message and stream SSE events via a callback.
 * @param {string} content - The user message
 * @param {function} onEvent - Called with each parsed SSE event object
 * @param {AbortSignal} [signal] - Optional abort signal
 * @returns {Promise<void>}
 */
export async function sendMessage(content, onEvent, signal) {
  const res = await fetch(`${API_BASE}/api/v1/chat`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ message: content, images: [] }),
    signal,
  });

  if (!res.ok) {
    const text = await res.text();
    let msg = text;
    try { msg = JSON.parse(text).error || text; } catch {}
    throw new Error(msg);
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });

    const lines = buffer.split('\n');
    buffer = lines.pop();

    for (const line of lines) {
      if (line.startsWith('data: ')) {
        const data = line.slice(6);
        if (data === '[DONE]') return;
        try {
          onEvent(JSON.parse(data));
        } catch {}
      }
    }
  }
}

export async function getHistory() {
  const res = await fetch(`${API_BASE}/api/v1/history`);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

export async function abortTask() {
  const res = await fetch(`${API_BASE}/api/v1/abort`, { method: 'POST' });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

export async function getConfig() {
  const res = await fetch(`${API_BASE}/api/v1/config`);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

export async function getLLMs() {
  const res = await fetch(`${API_BASE}/api/v1/llms`);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}
