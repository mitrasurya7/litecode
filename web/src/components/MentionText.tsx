import { FileText, Folder } from 'lucide-react';

export interface PathMention {
  raw: string;
  path: string;
  isDir: boolean;
}

const PATH_MENTION_RE = /@([A-Za-z0-9_.\-/]+)/g;

function isPathLike(token: string): boolean {
  return token.includes('/') || /\.[A-Za-z0-9]{1,10}$/.test(token);
}

export function splitPathMentions(text: string): Array<string | PathMention> {
  const parts: Array<string | PathMention> = [];
  let lastIndex = 0;
  for (const m of text.matchAll(PATH_MENTION_RE)) {
    const idx = m.index ?? 0;
    const path = m[1];
    if (!isPathLike(path)) continue;
    if (idx > lastIndex) parts.push(text.slice(lastIndex, idx));
    parts.push({ raw: m[0], path, isDir: path.endsWith('/') });
    lastIndex = idx + m[0].length;
  }
  if (lastIndex < text.length) parts.push(text.slice(lastIndex));
  return parts;
}

export function hasPathMentions(text: string): boolean {
  for (const m of text.matchAll(PATH_MENTION_RE)) {
    if (isPathLike(m[1])) return true;
  }
  return false;
}

function MentionBadge({ path, isDir }: { path: string; isDir: boolean }) {
  const Icon = isDir ? Folder : FileText;
  return (
    <span
      className="inline-flex items-center gap-1 rounded-md border border-border/70 bg-muted/60 px-1.5 py-0.5 align-baseline text-[12px] font-medium text-foreground"
      title={isDir ? `Folder: ${path}` : `File: ${path}`}
    >
      <Icon className={`size-3 shrink-0 ${isDir ? 'text-amber-400' : 'text-sky-400'}`} />
      <span>@{path}</span>
    </span>
  );
}

export function MentionText({ text }: { text: string }) {
  const parts = splitPathMentions(text);

  return (
    <div className="whitespace-pre-wrap">
      {parts.map((part, i) =>
        typeof part === 'string' ? (
          <span key={i}>{part}</span>
        ) : (
          <MentionBadge key={`${part.raw}-${i}`} path={part.path} isDir={part.isDir} />
        ),
      )}
    </div>
  );
}

/**
 * Textarea mirror overlay that swaps the `@` glyph visually for a Folder/File
 * icon without changing character advance width, keeping caret and selection aligned.
 */
export function MentionInlineOverlay({ text }: { text: string }) {
  const parts = splitPathMentions(text);
  return (
    <>
      {parts.map((part, i) => {
        if (typeof part === 'string') return <span key={i}>{part}</span>;
        const Icon = part.isDir ? Folder : FileText;
        return (
          <span key={`${part.raw}-${i}`} className="rounded-sm bg-muted/70">
            <span className="relative inline-block">
              <span className="invisible">@</span>
              <Icon
                className={`pointer-events-none absolute left-1/2 top-1/2 size-3.5 -translate-x-1/2 -translate-y-1/2 ${
                  part.isDir ? 'text-amber-400' : 'text-sky-400'
                }`}
              />
            </span>
            <span>{part.path}</span>
          </span>
        );
      })}
      {text.endsWith('\n') ? ' ' : null}
    </>
  );
}
