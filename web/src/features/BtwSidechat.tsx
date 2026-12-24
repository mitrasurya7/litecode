import { useEffect, useRef, useState, type FormEvent } from 'react';
import {
  ArrowUp,
  ChevronDown,
  ChevronUp,
  Loader2,
  MessageSquareDashed,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { MarkdownMessage } from '../components/MarkdownMessage';
import { Button } from '../components/ui/button';
import { cn } from '../lib/utils';
import type { BtwMessage } from '../types/api';

export interface BtwTurn extends BtwMessage {
  id: string;
  streaming?: boolean;
  error?: boolean;
}

interface BtwSidechatProps {
  messages: BtwTurn[];
  loading: boolean;
  workspacePath?: string;
  onAsk: (question: string) => void;
  onStop: () => void;
  onClear: () => void;
  onClose: () => void;
  onOpenFile?: (path: string) => void;
}

export function BtwSidechat({
  messages,
  loading,
  workspacePath,
  onAsk,
  onStop,
  onClear,
  onClose,
  onOpenFile,
}: BtwSidechatProps) {
  const [draft, setDraft] = useState('');
  const [collapsed, setCollapsed] = useState(false);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!collapsed) {
      inputRef.current?.focus();
    }
  }, [collapsed]);

  useEffect(() => {
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [messages, loading]);

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const q = draft.trim().replace(/^\/btw\s+/i, '');
    if (!q || loading) return;
    setDraft('');
    onAsk(q);
  }

  return (
    <div className="mb-2.5 overflow-hidden rounded-xl border border-info/35 bg-card/95 shadow-lg">
      {/* Header */}
      <div className="flex items-center justify-between gap-2 border-b border-border/80 bg-info/8 px-3 py-1.5">
        <div className="flex min-w-0 items-center gap-2">
          <MessageSquareDashed className="size-3.5 shrink-0 text-info" />
          <span className="rounded bg-info/15 px-1.5 py-px font-mono text-[10.5px] font-semibold text-info">
            /btw
          </span>
          <span className="truncate text-[11px] text-muted-foreground">
            Sidechat · ephemeral (doesn&apos;t affect main thread)
          </span>
          {loading && <Loader2 className="size-3 shrink-0 animate-spin text-info" />}
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          {messages.length > 0 && (
            <Button
              variant="ghost"
              size="icon-xs"
              title="Clear sidechat"
              disabled={loading}
              onClick={onClear}
            >
              <Trash2 className="size-3" />
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon-xs"
            title={collapsed ? 'Expand sidechat' : 'Collapse sidechat'}
            onClick={() => setCollapsed((v) => !v)}
          >
            {collapsed ? <ChevronUp className="size-3.5" /> : <ChevronDown className="size-3.5" />}
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            title="Dismiss sidechat (Esc)"
            onClick={onClose}
          >
            <X className="size-3.5" />
          </Button>
        </div>
      </div>

      {!collapsed && (
        <>
          {/* Messages */}
          <div
            ref={scrollRef}
            className="max-h-64 space-y-2.5 overflow-y-auto px-3 py-2.5 text-xs"
          >
            {messages.length === 0 ? (
              <p className="py-2 text-[11.5px] text-muted-foreground">
                Ask a quick side question using this thread&apos;s context. Tools are disabled so it won&apos;t touch files or interrupt a running task.
              </p>
            ) : (
              messages.map((m) => (
                <div
                  key={m.id}
                  className={cn(
                    'flex flex-col gap-1',
                    m.role === 'user' ? 'items-end' : 'items-start',
                  )}
                >
                  {m.role === 'user' ? (
                    <div className="max-w-[88%] rounded-lg bg-secondary/90 px-2.5 py-1.5 text-[12px] text-foreground">
                      {m.text}
                    </div>
                  ) : m.error ? (
                    <div className="w-full rounded-lg border border-destructive/30 bg-destructive/10 px-2.5 py-1.5 text-[11.5px] text-destructive">
                      {m.text}
                    </div>
                  ) : (
                    <div className="w-full text-[12.5px] leading-relaxed text-foreground/95">
                      {m.text ? (
                        <MarkdownMessage
                          text={m.text}
                          basePaths={workspacePath ? [workspacePath] : undefined}
                          onOpenFile={onOpenFile}
                        />
                      ) : m.streaming ? (
                        <span className="inline-flex items-center gap-1.5 text-[11.5px] text-muted-foreground">
                          <Loader2 className="size-3 animate-spin" />
                          Thinking…
                        </span>
                      ) : null}
                    </div>
                  )}
                </div>
              ))
            )}
          </div>

          {/* Inline follow-up input */}
          <form
            onSubmit={handleSubmit}
            className="flex items-center gap-1.5 border-t border-border/80 bg-background/60 px-2.5 py-1.5"
          >
            <input
              ref={inputRef}
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  e.preventDefault();
                  onClose();
                }
              }}
              placeholder="Ask a follow-up in /btw sidechat…"
              disabled={loading}
              className="min-w-0 flex-1 bg-transparent px-1 text-xs text-foreground outline-none placeholder:text-muted-foreground disabled:opacity-60"
            />
            {loading ? (
              <Button
                type="button"
                variant="secondary"
                size="icon-xs"
                title="Stop sidechat"
                onClick={onStop}
                className="rounded-full"
              >
                <Square className="size-2.5 fill-current" />
              </Button>
            ) : (
              <Button
                type="submit"
                size="icon-xs"
                title="Send sidechat question"
                disabled={!draft.trim()}
                className="rounded-full"
              >
                <ArrowUp className="size-3" />
              </Button>
            )}
          </form>
        </>
      )}
    </div>
  );
}
