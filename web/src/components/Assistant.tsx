import { useEffect, useRef, useState } from 'react';
import { api } from '../api';
import type { AppConfig, AskResponse, ChatTurn } from '../types';
import { Markdown } from './Markdown';

interface Message extends ChatTurn {
  meta?: AskResponse;
  error?: boolean;
}

interface Props {
  config: AppConfig | null;
  selectedCell: number | null;
  pendingQuestion: { text: string; nonce: number } | null;
}

const SUGGESTIONS = [
  'Which cells need attention right now, and why?',
  'Are any sites showing a site-wide fault?',
  'Which cells have the worst call drop rate?',
  'What does RRC setup success rate measure?',
];

function describeInput(input: unknown): string {
  if (!input || typeof input !== 'object') return '';
  return Object.entries(input as Record<string, unknown>)
    .map(([k, v]) => `${k}: ${JSON.stringify(v)}`)
    .join(', ');
}

export function Assistant({ config, selectedCell, pendingQuestion }: Props) {
  const [messages, setMessages] = useState<Message[]>([]);
  const [input, setInput] = useState('');
  const [busy, setBusy] = useState(false);
  const endRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    endRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  }, [messages, busy]);

  const send = async (question: string) => {
    const q = question.trim();
    if (!q || busy) return;
    const history: ChatTurn[] = messages.filter((m) => !m.error).map(({ role, content }) => ({ role, content }));
    setMessages((m) => [...m, { role: 'user', content: q }]);
    setInput('');
    setBusy(true);
    try {
      const res = await api.ask(q, history, selectedCell ?? undefined);
      setMessages((m) => [...m, { role: 'assistant', content: res.answer, meta: res }]);
    } catch (e) {
      setMessages((m) => [...m, { role: 'assistant', content: e instanceof Error ? e.message : String(e), error: true }]);
    } finally {
      setBusy(false);
    }
  };

  // Questions sent from other panels ("Ask the assistant about this cell").
  const lastNonce = useRef<number | null>(null);
  useEffect(() => {
    if (pendingQuestion && pendingQuestion.nonce !== lastNonce.current) {
      lastNonce.current = pendingQuestion.nonce;
      void send(pendingQuestion.text);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pendingQuestion]);

  return (
    <div className="assistant">
      <div className="assistant-head">
        <h2>Assistant</h2>
        <span className="muted small">
          {config ? (config.llm_enabled ? config.llm_model : 'offline mode') : ''}
        </span>
      </div>

      <div className="chat" aria-live="polite">
        {messages.length === 0 && (
          <div className="suggestions">
            <p className="muted small">
              Ask about the live network. The assistant reads current KPIs and anomalies through tools and grounds
              its advice in the KPI definitions and runbooks.
            </p>
            {SUGGESTIONS.map((s) => (
              <button key={s} className="suggestion" onClick={() => send(s)}>
                {s}
              </button>
            ))}
          </div>
        )}
        {messages.map((m, i) => (
          <div key={i} className={`msg msg-${m.role} ${m.error ? 'msg-error' : ''}`}>
            {m.role === 'assistant' && !m.error ? <Markdown text={m.content} /> : <p>{m.content}</p>}
            {m.meta && (m.meta.tool_calls.length > 0 || m.meta.sources.length > 0) && (
              <details className="trace">
                <summary>
                  {m.meta.tool_calls.length} tool call{m.meta.tool_calls.length === 1 ? '' : 's'} ·{' '}
                  {m.meta.sources.length} documents{m.meta.offline ? ' · offline' : ''}
                </summary>
                {m.meta.tool_calls.map((t, j) => (
                  <div key={j} className={`tool ${t.is_error ? 'tool-error' : ''}`}>
                    <code>{t.name}({describeInput(t.input)})</code>
                  </div>
                ))}
                {m.meta.sources.map((s, j) => (
                  <div key={j} className="source">
                    {s.title} <span className="muted">({s.source}, {s.score.toFixed(2)})</span>
                  </div>
                ))}
              </details>
            )}
          </div>
        ))}
        {busy && <div className="msg msg-assistant thinking">Checking live data…</div>}
        <div ref={endRef} />
      </div>

      <form
        className="ask"
        onSubmit={(e) => {
          e.preventDefault();
          void send(input);
        }}
      >
        <textarea
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault();
              void send(input);
            }
          }}
          placeholder={selectedCell ? `Ask about CELL-${String(selectedCell).padStart(3, '0')} or the network…` : 'Ask about the network…'}
          rows={2}
          maxLength={2000}
          aria-label="Question for the assistant"
        />
        <button className="btn" type="submit" disabled={busy || !input.trim()}>
          Ask
        </button>
      </form>
    </div>
  );
}
