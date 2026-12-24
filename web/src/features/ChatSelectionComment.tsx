import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react';
import {
  ArrowUp,
  Clock,
  MessageSquareDashed,
  MessageSquarePlus,
  Quote,
  X,
  Zap,
} from 'lucide-react';
import { Button } from '../components/ui/button';
import { cn } from '../lib/utils';

export type SelectionSource = 'assistant' | 'user';
type TargetMode = 'main' | 'btw';

interface SelectionSnapshot {
  text: string;
  source: SelectionSource;
  anchorX: number;
  anchorTop: number;
  anchorBottom: number;
}

/** Formats highlighted chat text + comment as a Markdown blockquote followed by the comment. */
export function formatSelectionCommentPrompt(quote: string, comment: string): string {
  const cleanQuote = quote.trim();
  const cleanComment = comment.trim();
  if (!cleanQuote) return cleanComment;
  const quoted = cleanQuote
    .split(/\r?\n/)
    .map((line) => (line.trim() === '' ? '>' : `> ${line}`))
    .join('\n');
  if (!cleanComment) return quoted;
  return `${quoted}\n\n${cleanComment}`;
}

/** Parses a user message that begins with a Markdown blockquote followed by a comment body. */
export function parseQuotedUserMessage(text: string): { quote: string; body: string } | null {
  const normalized = text.replace(/\r\n/g, '\n');
  if (!normalized.startsWith('>')) return null;

  const lines = normalized.split('\n');
  const quoteLines: string[] = [];
  let i = 0;
  while (i < lines.length && /^>(?: ?(.*))$/.test(lines[i])) {
    const m = /^>(?: ?(.*))$/.exec(lines[i]);
    quoteLines.push(m ? m[1] : '');
    i++;
  }
  if (quoteLines.length === 0) return null;

  // Require at least one blank line separating the quote from the comment body.
  if (i >= lines.length || lines[i].trim() !== '') return null;
  while (i < lines.length && lines[i].trim() === '') {
    i++;
  }
  const body = lines.slice(i).join('\n').trim();
  const quote = quoteLines.join('\n').trim();
  if (!quote || !body) return null;
  return { quote, body };
}

function findSelectableAncestor(node: Node | null, root: HTMLElement): HTMLElement | null {
  let cur: Node | null = node;
  while (cur && cur !== root) {
    if (cur instanceof HTMLElement) {
      if (
        cur.tagName === 'TEXTAREA' ||
        cur.tagName === 'INPUT' ||
        cur.dataset.selectionCommentUi === 'true'
      ) {
        return null;
      }
      if (cur.dataset.chatSelectable) {
        return cur;
      }
    }
    cur = cur.parentNode;
  }
  return null;
}

function isInsideEditable(node: Node | null): boolean {
  let cur: Node | null = node;
  while (cur) {
    if (cur instanceof HTMLElement) {
      if (
        cur.tagName === 'TEXTAREA' ||
        cur.tagName === 'INPUT' ||
        cur.isContentEditable ||
        cur.dataset.selectionCommentUi === 'true'
      ) {
        return true;
      }
    }
    cur = cur.parentNode;
  }
  return false;
}

interface ChatSelectionCommentProps {
  /** Scroll container holding selectable chat messages (`[data-chat-selectable]`). */
  containerRef: RefObject<HTMLDivElement | null>;
  sessionId: string;
  isBusy: boolean;
  disabled?: boolean;
  onSend: (formattedPrompt: string) => void;
  onSendImmediate: (formattedPrompt: string) => void;
  onAskBtw: (formattedPrompt: string) => void;
  onQuoteToComposer: (quotedText: string) => void;
}

export function ChatSelectionComment({
  containerRef,
  sessionId,
  isBusy,
  disabled = false,
  onSend,
  onSendImmediate,
  onAskBtw,
  onQuoteToComposer,
}: ChatSelectionCommentProps) {
  const [selection, setSelection] = useState<SelectionSnapshot | null>(null);
  const [mode, setMode] = useState<'pill' | 'compose'>('pill');
  const [targetMode, setTargetMode] = useState<TargetMode>('main');
  const [comment, setComment] = useState('');
  const [popoverSize, setPopoverSize] = useState({ width: 384, height: 240 });

  const popoverRef = useRef<HTMLDivElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const modeRef = useRef(mode);
  modeRef.current = mode;

  // Reset cleanly when switching sessions.
  useEffect(() => {
    setSelection(null);
    setMode('pill');
    setComment('');
  }, [sessionId]);

  // Listen for text selection inside the chat scroll container.
  useEffect(() => {
    const root = containerRef.current;
    if (!root) return;

    let rafId: number | null = null;

    const captureSelection = () => {
      if (disabled || modeRef.current === 'compose') return;
      const sel = window.getSelection();
      if (!sel || sel.isCollapsed || sel.rangeCount === 0) {
        setSelection(null);
        return;
      }
      const text = sel.toString().trim();
      if (!text) {
        setSelection(null);
        return;
      }
      if (isInsideEditable(sel.anchorNode) || isInsideEditable(sel.focusNode)) {
        return;
      }

      if (!root.contains(sel.anchorNode) || !root.contains(sel.focusNode)) {
        setSelection(null);
        return;
      }

      const anchorEl = findSelectableAncestor(sel.anchorNode, root);
      const focusEl = findSelectableAncestor(sel.focusNode, root);
      if (!anchorEl && !focusEl) {
        setSelection(null);
        return;
      }

      const range = sel.getRangeAt(0);
      let rect = range.getBoundingClientRect();
      if (rect.width === 0 && rect.height === 0) {
        const rects = range.getClientRects();
        if (rects.length > 0) rect = rects[0];
      }
      if (rect.width === 0 && rect.height === 0) {
        setSelection(null);
        return;
      }

      const containerRect = root.getBoundingClientRect();
      if (rect.bottom < containerRect.top || rect.top > containerRect.bottom) {
        setSelection(null);
        return;
      }

      const source: SelectionSource =
        (anchorEl?.dataset.chatSelectable ?? focusEl?.dataset.chatSelectable) === 'user' &&
        (focusEl?.dataset.chatSelectable ?? anchorEl?.dataset.chatSelectable) === 'user'
          ? 'user'
          : 'assistant';

      setSelection({
        text,
        source,
        anchorX: rect.left + rect.width / 2,
        anchorTop: Math.max(rect.top, containerRect.top),
        anchorBottom: Math.min(rect.bottom, containerRect.bottom),
      });
      setMode('pill');
    };

    const scheduleCapture = () => {
      if (rafId !== null) window.cancelAnimationFrame(rafId);
      rafId = window.requestAnimationFrame(() => {
        rafId = null;
        captureSelection();
      });
    };

    const handleSelectionChange = () => {
      if (modeRef.current !== 'pill') return;
      const sel = window.getSelection();
      if (!sel || sel.isCollapsed || !sel.toString().trim()) {
        setSelection(null);
      }
    };

    const handleScroll = () => {
      if (modeRef.current === 'pill') {
        setSelection(null);
      }
    };

    document.addEventListener('mouseup', scheduleCapture);
    root.addEventListener('keyup', scheduleCapture);
    root.addEventListener('scroll', handleScroll, { passive: true });
    document.addEventListener('selectionchange', handleSelectionChange);

    return () => {
      if (rafId !== null) window.cancelAnimationFrame(rafId);
      document.removeEventListener('mouseup', scheduleCapture);
      root.removeEventListener('keyup', scheduleCapture);
      root.removeEventListener('scroll', handleScroll);
      document.removeEventListener('selectionchange', handleSelectionChange);
    };
  }, [containerRef, disabled]);

  // Dismiss on outside click or Escape.
  useEffect(() => {
    if (!selection) return;

    const handleMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (popoverRef.current && target && popoverRef.current.contains(target)) {
        return;
      }
      if (modeRef.current === 'compose') {
        setSelection(null);
        setMode('pill');
        setComment('');
      }
    };

    const handleKeyDown = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') {
        setSelection(null);
        setMode('pill');
        setComment('');
      }
    };

    document.addEventListener('mousedown', handleMouseDown);
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handleMouseDown);
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [selection]);

  // Focus textarea when opening compose mode.
  useEffect(() => {
    if (selection && mode === 'compose') {
      const id = window.requestAnimationFrame(() => {
        textareaRef.current?.focus();
      });
      return () => window.cancelAnimationFrame(id);
    }
  }, [selection, mode]);

  // Measure popover so viewport clamping stays exact.
  useLayoutEffect(() => {
    if (!selection || mode !== 'compose' || !popoverRef.current) return;
    const r = popoverRef.current.getBoundingClientRect();
    if (r.width > 0 && r.height > 0) {
      setPopoverSize((prev) =>
        Math.abs(prev.width - r.width) > 2 || Math.abs(prev.height - r.height) > 2
          ? { width: r.width, height: r.height }
          : prev,
      );
    }
  }, [selection, mode, comment, targetMode]);

  function closeAndClearSelection() {
    setSelection(null);
    setMode('pill');
    setComment('');
    try {
      window.getSelection()?.removeAllRanges();
    } catch {
      // ignore
    }
  }

  function openComposer(nextTarget: TargetMode) {
    setTargetMode(nextTarget);
    setComment('');
    setMode('compose');
  }

  function handleQuoteInsert() {
    if (!selection) return;
    const quoted = formatSelectionCommentPrompt(selection.text, '');
    closeAndClearSelection();
    onQuoteToComposer(`${quoted}\n\n`);
  }

  function submit(immediate = false) {
    if (!selection) return;
    const trimmed = comment.trim();
    if (!trimmed) return;
    const formatted = formatSelectionCommentPrompt(selection.text, trimmed);
    const chosenTarget = targetMode;
    closeAndClearSelection();

    if (chosenTarget === 'btw') {
      onAskBtw(formatted);
    } else if (immediate && isBusy) {
      onSendImmediate(formatted);
    } else {
      onSend(formatted);
    }
  }

  function handleTextareaKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === 'Escape') {
      e.preventDefault();
      closeAndClearSelection();
      return;
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      if (!comment.trim()) return;
      submit(e.ctrlKey || e.metaKey);
    }
  }

  if (!selection || disabled) return null;

  const vw = typeof window !== 'undefined' ? window.innerWidth : 1024;
  const vh = typeof window !== 'undefined' ? window.innerHeight : 768;

  if (mode === 'pill') {
    const showBelow = selection.anchorTop < 60;
    const left = Math.max(128, Math.min(vw - 128, selection.anchorX));
    const top = showBelow ? Math.min(vh - 48, selection.anchorBottom + 8) : selection.anchorTop - 8;

    return (
      <div
        ref={popoverRef}
        data-selection-comment-ui="true"
        role="toolbar"
        aria-label="Comment on selected text"
        style={{
          left,
          top,
          transform: showBelow ? 'translate(-50%, 0)' : 'translate(-50%, -100%)',
        }}
        className="fixed z-50 flex items-center gap-0.5 rounded-lg border border-border bg-popover/95 p-1 text-popover-foreground shadow-xl backdrop-blur-sm"
      >
        <Button
          type="button"
          size="xs"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => openComposer('main')}
          title="Comment on selection and send directly to AI"
          className="h-7 gap-1.5 px-2.5 text-[11.5px]"
        >
          <MessageSquarePlus className="size-3.5" />
          Comment
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="xs"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => openComposer('btw')}
          title="Ask about this selection in ephemeral /btw sidechat"
          className="h-7 gap-1 px-2 font-mono text-[11px] text-muted-foreground hover:text-foreground"
        >
          <MessageSquareDashed className="size-3.5 text-info" />
          /btw
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          onMouseDown={(e) => e.preventDefault()}
          onClick={handleQuoteInsert}
          title="Insert quote into composer"
          className="size-7 text-muted-foreground hover:text-foreground"
        >
          <Quote className="size-3.5" />
        </Button>
      </div>
    );
  }

  // Compute clamped position for the floating comment composer.
  const margin = 12;
  const width = Math.min(390, vw - margin * 2);
  const estHeight = Math.max(220, popoverSize.height);
  const left = Math.max(margin, Math.min(vw - width - margin, selection.anchorX - width / 2));
  const spaceBelow = vh - selection.anchorBottom - margin;
  const spaceAbove = selection.anchorTop - margin;
  const top =
    spaceBelow >= estHeight + 10 || spaceBelow >= spaceAbove
      ? Math.min(vh - estHeight - margin, selection.anchorBottom + 10)
      : Math.max(margin, selection.anchorTop - estHeight - 10);

  const trimmed = comment.trim();

  return (
    <div
      ref={popoverRef}
      data-selection-comment-ui="true"
      role="dialog"
      aria-label="Comment on selected text"
      style={{ left, top, width }}
      className="fixed z-50 overflow-hidden rounded-xl border border-border bg-popover text-popover-foreground shadow-2xl"
    >
      {/* Header */}
      <div className="flex items-center justify-between gap-2 border-b border-border/80 bg-secondary/50 px-3 py-2">
        <div className="flex min-w-0 items-center gap-1.5 text-xs font-medium text-foreground">
          {targetMode === 'btw' ? (
            <MessageSquareDashed className="size-3.5 shrink-0 text-info" />
          ) : (
            <MessageSquarePlus className="size-3.5 shrink-0 text-info" />
          )}
          <span className="truncate">
            {targetMode === 'btw' ? 'Ask /btw on selection' : 'Comment to AI'}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <div className="flex items-center rounded-md border border-border bg-background/70 p-0.5 text-[10.5px]">
            <button
              type="button"
              onClick={() => setTargetMode('main')}
              className={cn(
                'cursor-pointer rounded px-1.5 py-0.5 font-medium transition-colors',
                targetMode === 'main'
                  ? 'bg-accent text-foreground'
                  : 'text-muted-foreground hover:text-foreground',
              )}
            >
              AI Chat
            </button>
            <button
              type="button"
              onClick={() => setTargetMode('btw')}
              className={cn(
                'cursor-pointer rounded px-1.5 py-0.5 font-mono font-medium transition-colors',
                targetMode === 'btw'
                  ? 'bg-info/15 text-info'
                  : 'text-muted-foreground hover:text-foreground',
              )}
            >
              /btw
            </button>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            title="Close (Esc)"
            onClick={closeAndClearSelection}
          >
            <X className="size-3.5" />
          </Button>
        </div>
      </div>

      {/* Quoted excerpt */}
      <div className="px-3 pt-2.5">
        <div className="rounded-r-md border-l-2 border-info/70 bg-muted/50 px-2.5 py-1.5">
          <div className="mb-0.5 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
            {selection.source === 'user' ? 'Your message' : 'AI response'}
          </div>
          <p className="max-h-24 overflow-y-auto whitespace-pre-wrap text-[11.5px] leading-snug text-foreground/80">
            {selection.text}
          </p>
        </div>
      </div>

      {/* Comment textarea */}
      <div className="p-3">
        <textarea
          ref={textareaRef}
          rows={3}
          value={comment}
          onChange={(e) => setComment(e.target.value)}
          onKeyDown={handleTextareaKeyDown}
          placeholder={
            targetMode === 'btw'
              ? 'Ask a quick /btw side question about this… (Enter to send)'
              : isBusy
                ? 'Comment for AI… (Enter to queue, Ctrl/⌘+Enter now)'
                : 'Write your comment or instruction for AI… (Enter to send)'
          }
          className="w-full resize-none rounded-lg border border-input bg-background px-2.5 py-2 text-xs leading-relaxed text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none"
        />

        <div className="mt-2 flex items-center justify-between gap-2">
          <span className="truncate text-[10.5px] text-muted-foreground">
            {targetMode === 'btw'
              ? 'Ephemeral · won’t interrupt main thread'
              : isBusy
                ? 'AI busy · Enter queues · Ctrl/⌘+Enter now'
                : 'Enter to send · Shift+Enter newline'}
          </span>
          <div className="flex shrink-0 items-center gap-1.5">
            <Button type="button" variant="ghost" size="xs" onClick={closeAndClearSelection}>
              Cancel
            </Button>
            {targetMode === 'btw' ? (
              <Button type="button" size="xs" disabled={!trimmed} onClick={() => submit(false)}>
                <ArrowUp className="size-3" />
                Ask /btw
              </Button>
            ) : isBusy ? (
              <>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  disabled={!trimmed}
                  onClick={() => submit(false)}
                  title="Add comment to waiting queue (Enter)"
                >
                  <Clock className="size-3" />
                  Queue
                </Button>
                <Button
                  type="button"
                  size="xs"
                  disabled={!trimmed}
                  onClick={() => submit(true)}
                  title="Interrupt current task and send immediately (Ctrl/⌘+Enter)"
                >
                  <Zap className="size-3 text-warning" />
                  Now
                </Button>
              </>
            ) : (
              <Button
                type="button"
                size="xs"
                disabled={!trimmed}
                onClick={() => submit(false)}
                title="Send comment directly to AI (Enter)"
              >
                <ArrowUp className="size-3" />
                Send to AI
              </Button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
