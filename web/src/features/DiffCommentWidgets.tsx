import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { Check, Loader2, MessageSquare, Pencil, Plus, Sparkles, Trash2, X } from 'lucide-react';
import { Button } from '../components/ui/button';
import { cn } from '../lib/utils';

export type DiffLineKind = 'hunk' | 'add' | 'del' | 'ctx';

export interface DiffComment {
  id: string;
  filePath: string;
  scope: 'file' | 'line';
  side?: 'old' | 'new';
  lineNumber?: number;
  lineKind?: DiffLineKind;
  lineText?: string;
  contextSnippet?: string;
  body: string;
  createdAt: number;
}

export interface CommentTarget {
  filePath: string;
  scope: 'file' | 'line';
  side?: 'old' | 'new';
  lineNumber?: number;
  lineKind?: DiffLineKind;
  lineText?: string;
  contextSnippet?: string;
}

export function commentAnchorKey(
  target: Pick<CommentTarget, 'filePath' | 'scope' | 'side' | 'lineNumber'>,
): string {
  if (target.scope === 'file' || target.lineNumber === undefined) {
    return `${target.filePath}:file`;
  }
  return `${target.filePath}:${target.side ?? 'new'}:${target.lineNumber}`;
}

export function formatCommentLocation(
  target: Pick<CommentTarget, 'scope' | 'side' | 'lineNumber'>,
): string {
  if (target.scope === 'file' || target.lineNumber === undefined) {
    return 'File comment';
  }
  return target.side === 'old' ? `−L${target.lineNumber}` : `L${target.lineNumber}`;
}

export function buildReviewPrompt(comments: DiffComment[]): string {
  const header =
    comments.length === 1
      ? 'Please apply the following code review comment directly to the files in this worktree, then briefly summarize what you changed:'
      : `Please apply the following ${comments.length} code review comments directly to the files in this worktree, then briefly summarize what you changed:`;

  const blocks = comments.map((c, idx) => {
    const location =
      c.scope === 'line' && c.lineNumber !== undefined
        ? `${c.filePath}:${c.lineNumber} (${c.side === 'old' ? 'removed line' : 'new line'})`
        : `${c.filePath} (file-level)`;
    const lines: string[] = [`${idx + 1}. File: \`${location}\``];
    if (c.scope === 'line' && c.lineText !== undefined && c.lineText.trim() !== '') {
      lines.push(`Target line: \`${c.lineText.trim()}\``);
    }
    if (c.contextSnippet) {
      lines.push('Context:', '```diff', c.contextSnippet, '```');
    }
    lines.push(`Comment: ${c.body.trim()}`);
    return lines.join('\n');
  });

  return `${header}\n\n${blocks.join('\n\n')}`;
}

interface InlineCommentComposerProps {
  target: CommentTarget;
  hasQueuedComments: boolean;
  canApply: boolean;
  applyDisabledReason?: string;
  onCancel: () => void;
  onQueue: (body: string) => void;
  onApplyNow: (body: string) => void;
}

export function InlineCommentComposer({
  target,
  hasQueuedComments,
  canApply,
  applyDisabledReason,
  onCancel,
  onQueue,
  onApplyNow,
}: InlineCommentComposerProps) {
  const [text, setText] = useState('');
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    textareaRef.current?.focus();
  }, []);

  const trimmed = text.trim();

  function handleKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onCancel();
      return;
    }
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      if (!trimmed) return;
      if (canApply) onApplyNow(trimmed);
      else onQueue(trimmed);
    }
  }

  return (
    <div className="border-y border-border bg-card/95 px-3 py-2.5 font-sans text-xs">
      <div className="mb-1.5 flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <MessageSquare className="size-3 shrink-0 text-info" />
          <span className="font-medium text-foreground">{formatCommentLocation(target)}</span>
          <span className="truncate font-mono text-[10.5px] opacity-80">{target.filePath}</span>
        </span>
        <Button variant="ghost" size="icon-xs" title="Close (Esc)" onClick={onCancel}>
          <X className="size-3" />
        </Button>
      </div>
      <textarea
        ref={textareaRef}
        rows={2}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={handleKeyDown}
        placeholder="Describe what AI should change here… (Ctrl/Cmd+Enter to apply)"
        className="w-full resize-y rounded-md border border-input bg-background px-2.5 py-1.5 text-xs leading-relaxed text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none"
      />
      <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
        <span className="text-[10.5px] text-muted-foreground">
          AI applies changes directly in this worktree without leaving Diff view
        </span>
        <div className="flex items-center gap-1.5">
          <Button variant="ghost" size="xs" onClick={onCancel}>
            Cancel
          </Button>
          <Button
            variant="outline"
            size="xs"
            disabled={!trimmed}
            onClick={() => {
              if (trimmed) onQueue(trimmed);
            }}
            title="Queue comment to apply multiple comments together"
          >
            <Plus className="size-3" />
            {hasQueuedComments ? 'Add to review' : 'Queue'}
          </Button>
          <Button
            size="xs"
            disabled={!trimmed || !canApply}
            title={applyDisabledReason || 'Send comment directly to AI (Ctrl/Cmd+Enter)'}
            onClick={() => {
              if (trimmed && canApply) onApplyNow(trimmed);
            }}
          >
            <Sparkles className="size-3" />
            {hasQueuedComments ? 'Apply now' : 'Apply with AI'}
          </Button>
        </div>
      </div>
    </div>
  );
}

interface InlineCommentCardProps {
  comment: DiffComment;
  isApplying: boolean;
  canApply: boolean;
  applyDisabledReason?: string;
  showFilePath?: boolean;
  onUpdate: (id: string, body: string) => void;
  onDelete: (id: string) => void;
  onApplySingle: (comment: DiffComment) => void;
}

export function InlineCommentCard({
  comment,
  isApplying,
  canApply,
  applyDisabledReason,
  showFilePath = false,
  onUpdate,
  onDelete,
  onApplySingle,
}: InlineCommentCardProps) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(comment.body);

  useEffect(() => {
    setDraft(comment.body);
  }, [comment.body]);

  function saveEdit() {
    const trimmed = draft.trim();
    if (!trimmed) return;
    onUpdate(comment.id, trimmed);
    setEditing(false);
  }

  return (
    <div
      className={cn(
        'border-y border-border px-3 py-2 font-sans text-xs transition-colors',
        isApplying ? 'bg-info/8' : 'bg-secondary/45',
      )}
    >
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-[11px]">
          <span
            className={cn(
              'inline-flex items-center gap-1 rounded px-1.5 py-px font-mono text-[10.5px] font-medium',
              isApplying ? 'bg-info/15 text-info' : 'bg-accent text-foreground',
            )}
          >
            {isApplying ? (
              <Loader2 className="size-2.5 animate-spin" />
            ) : (
              <MessageSquare className="size-2.5" />
            )}
            {formatCommentLocation(comment)}
          </span>
          {showFilePath && (
            <span className="truncate font-mono text-[10.5px] text-muted-foreground">
              {comment.filePath}
            </span>
          )}
          {isApplying && (
            <span className="text-[10.5px] font-medium text-info">Applying with AI…</span>
          )}
        </div>

        {!isApplying && !editing && (
          <div className="flex shrink-0 items-center gap-1">
            <Button
              variant="outline"
              size="xs"
              disabled={!canApply}
              title={applyDisabledReason || 'Apply this comment with AI now'}
              onClick={() => onApplySingle(comment)}
            >
              <Sparkles className="size-3" />
              Apply
            </Button>
            <Button
              variant="ghost"
              size="icon-xs"
              title="Edit comment"
              onClick={() => setEditing(true)}
            >
              <Pencil className="size-3" />
            </Button>
            <Button
              variant="ghost"
              size="icon-xs"
              title="Delete comment"
              onClick={() => onDelete(comment.id)}
              className="hover:text-destructive"
            >
              <Trash2 className="size-3" />
            </Button>
          </div>
        )}
      </div>

      {editing ? (
        <div className="mt-2 space-y-1.5">
          <textarea
            rows={2}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                setDraft(comment.body);
                setEditing(false);
              } else if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                saveEdit();
              }
            }}
            className="w-full resize-y rounded-md border border-input bg-background px-2.5 py-1.5 text-xs leading-relaxed text-foreground focus:border-ring focus:outline-none"
          />
          <div className="flex justify-end gap-1.5">
            <Button
              variant="ghost"
              size="xs"
              onClick={() => {
                setDraft(comment.body);
                setEditing(false);
              }}
            >
              Cancel
            </Button>
            <Button size="xs" disabled={!draft.trim()} onClick={saveEdit}>
              <Check className="size-3" />
              Save
            </Button>
          </div>
        </div>
      ) : (
        <p className="mt-1.5 whitespace-pre-wrap text-xs leading-relaxed text-foreground">
          {comment.body}
        </p>
      )}
    </div>
  );
}
