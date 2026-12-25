import { lazy, Suspense, useState, type ReactNode } from 'react';
import { Check, Copy } from 'lucide-react';
import { highlightLine } from '../lib/highlight';

const MermaidBlock = lazy(() => import('./MermaidBlock'));

export interface MarkdownMessageProps {
  text: string;
  onOpenFile?: (path: string) => void;
  /** Root path prefixes (e.g. worktree_path, repo_path) stripped from file:// or absolute paths. */
  basePaths?: string[];
}

function cleanLinkLabel(label: string): string {
  const trimmed = label.trim();
  if (trimmed.length >= 2 && trimmed.startsWith('`') && trimmed.endsWith('`')) {
    return trimmed.slice(1, -1);
  }
  return trimmed;
}

export function resolveLocalFilePath(href: string, basePaths?: string[]): string | null {
  const raw = href.trim();
  if (!raw || /^(?:https?:|mailto:|data:|javascript:|#)/i.test(raw)) {
    return null;
  }

  let path = raw;
  if (/^file:\/\//i.test(path)) {
    path = path.replace(/^file:\/\//i, '');
  }

  // Strip #L12-L34 fragments and trailing :line or :line:col suffixes.
  path = path.replace(/#.*$/, '');
  path = path.replace(/:\d+(?::\d+)?$/, '');

  try {
    path = decodeURIComponent(path);
  } catch {
    // Keep raw path if percent-encoding is malformed.
  }

  path = path.replace(/\\/g, '/');

  if (basePaths && basePaths.length > 0) {
    const roots = basePaths
      .filter(Boolean)
      .map((p) => p.replace(/\\/g, '/').replace(/\/+$/, ''))
      .sort((a, b) => b.length - a.length);
    for (const root of roots) {
      if (path.startsWith(root + '/')) {
        path = path.slice(root.length + 1);
        break;
      }
    }
  }

  path = path.replace(/^\.\//, '');
  return path || null;
}

// Minimal, XSS-safe React Markdown renderer (no dangerouslySetInnerHTML, zero extra deps).
function renderInline(
  text: string,
  keyPrefix: string,
  onOpenFile?: (path: string) => void,
  basePaths?: string[],
): ReactNode[] {
  const nodes: ReactNode[] = [];
  const tokenRe =
    /(\[[^\]]+\]\s*\((?:file:\/\/|https?:\/\/)[^)]+\)|\[[^\]]+\]\([^)]+\)|`[^`]+`|\*\*[^*]+\*\*|\*[^*\n]+\*)/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let idx = 0;

  while ((match = tokenRe.exec(text)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(text.slice(lastIndex, match.index));
    }
    const tok = match[0];
    const k = `${keyPrefix}-${idx++}`;

    if (tok.startsWith('[')) {
      const m = tok.match(/^\[([^\]]+)\]\s*\(([^)]+)\)$/);
      if (m) {
        const [, rawLabel, href] = m;
        const label = cleanLinkLabel(rawLabel);
        if (href.startsWith('https://') || href.startsWith('http://')) {
          nodes.push(
            <a
              key={k}
              href={href}
              target="_blank"
              rel="noreferrer"
              className="text-info underline decoration-info/50 underline-offset-2 hover:decoration-info"
            >
              {label}
            </a>,
          );
        } else {
          const localPath = resolveLocalFilePath(href, basePaths);
          if (localPath && onOpenFile) {
            nodes.push(
              <button
                key={k}
                type="button"
                title={localPath}
                onClick={() => onOpenFile(localPath)}
                className="inline cursor-pointer rounded px-1 py-0.5 font-mono text-[12px] text-info underline decoration-info/50 underline-offset-2 transition-colors hover:bg-info/10 hover:decoration-info"
              >
                {label}
              </button>,
            );
          } else {
            nodes.push(
              <code
                key={k}
                title={localPath ?? href}
                className="rounded px-1 py-0.5 font-mono text-[12px] text-info"
              >
                {label}
              </code>,
            );
          }
        }
      } else {
        nodes.push(tok);
      }
    } else if (tok.startsWith('`')) {
      nodes.push(
        <code
          key={k}
          className="rounded bg-muted px-1.5 py-0.5 font-mono text-[12px]"
        >
          {tok.slice(1, -1)}
        </code>,
      );
    } else if (tok.startsWith('**')) {
      nodes.push(
        <strong key={k} className="font-semibold text-foreground">
          {renderInline(tok.slice(2, -2), k, onOpenFile, basePaths)}
        </strong>,
      );
    } else if (tok.startsWith('*')) {
      nodes.push(
        <em key={k} className="italic">
          {renderInline(tok.slice(1, -1), k, onOpenFile, basePaths)}
        </em>,
      );
    }
    lastIndex = tokenRe.lastIndex;
  }

  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }
  return nodes;
}

type Block =
  | { kind: 'code'; lang: string; content: string; closed: boolean }
  | { kind: 'heading'; level: number; text: string }
  | { kind: 'ul'; items: { text: string; indent: number }[] }
  | { kind: 'ol'; items: string[] }
  | { kind: 'p'; text: string };

function parseBlocks(raw: string): Block[] {
  const lines = raw.replace(/\r\n/g, '\n').split('\n');
  const blocks: Block[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block (supports indented fences inside lists)
    const fence = line.match(/^(\s*)```([\w+-]*)\s*$/);
    if (fence) {
      const indent = fence[1];
      const lang = fence[2];
      let closeIdx = -1;
      for (let j = i + 1; j < lines.length; j++) {
        if (/^\s*```\s*$/.test(lines[j])) {
          closeIdx = j;
          break;
        }
      }
      if (closeIdx === -1 && lang === '' && (i + 1 >= lines.length || lines[i + 1].trim() === '')) {
        // Ignore stray lone opening fence with no closing fence.
        i++;
        continue;
      }
      const end = closeIdx === -1 ? lines.length : closeIdx;
      const content = lines
        .slice(i + 1, end)
        .map((l) => (indent && l.startsWith(indent) ? l.slice(indent.length) : l))
        .join('\n');
      i = closeIdx === -1 ? lines.length : closeIdx + 1;
      if (content.trim() !== '') {
        blocks.push({ kind: 'code', lang, content, closed: closeIdx !== -1 });
      }
      continue;
    }

    // Blank line
    if (line.trim() === '') {
      i++;
      continue;
    }

    // Heading
    const h = line.match(/^(#{1,4})\s+(.*)$/);
    if (h) {
      blocks.push({ kind: 'heading', level: h[1].length, text: h[2] });
      i++;
      continue;
    }

    // Unordered list (supports 2-space nesting and wrapped link destinations)
    if (/^\s*[-*]\s+/.test(line)) {
      const items: { text: string; indent: number }[] = [];
      while (i < lines.length) {
        const m = lines[i].match(/^(\s*)[-*]\s+(.*)$/);
        if (!m) break;
        let text = m[2];
        i++;
        if (i < lines.length && /^\s*\((?:file:\/\/|https?:\/\/)[^)]+\)\*{0,2}\s*$/.test(lines[i])) {
          text += lines[i].trim();
          i++;
        }
        items.push({ indent: Math.min(2, Math.floor(m[1].length / 2)), text });
      }
      blocks.push({ kind: 'ul', items });
      continue;
    }

    // Ordered list (supports wrapped link destinations)
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length) {
        const m = lines[i].match(/^\s*\d+\.\s+(.*)$/);
        if (!m) break;
        let text = m[1];
        i++;
        if (i < lines.length && /^\s*\((?:file:\/\/|https?:\/\/)[^)]+\)\*{0,2}\s*$/.test(lines[i])) {
          text += lines[i].trim();
          i++;
        }
        items.push(text);
      }
      blocks.push({ kind: 'ol', items });
      continue;
    }

    // Paragraph (join consecutive plain lines)
    const pLines: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !/^\s*```/.test(lines[i]) &&
      !/^#{1,4}\s+/.test(lines[i]) &&
      !/^\s*[-*]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i])
    ) {
      pLines.push(lines[i]);
      i++;
    }
    if (pLines.length > 0) {
      blocks.push({ kind: 'p', text: pLines.join('\n') });
    }
  }

  return blocks;
}

function CodeBlock({ lang, content }: { lang: string; content: string }) {
  const [copied, setCopied] = useState(false);

  const handleCopy = () => {
    const done = () => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(content).then(done).catch(() => {});
      return;
    }
    const ta = document.createElement('textarea');
    ta.value = content;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
    done();
  };

  return (
    <div className="overflow-hidden rounded-lg border border-border bg-card">
      <div className="flex items-center justify-between border-b border-border px-3 py-1 font-mono text-[10px] text-muted-foreground">
        <span>{lang || 'text'}</span>
        <button
          type="button"
          onClick={handleCopy}
          aria-label="Copy code"
          title={copied ? 'Copied' : 'Copy'}
          className="inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
        >
          {copied ? <Check className="size-3 text-emerald-500" /> : <Copy className="size-3" />}
          <span>{copied ? 'Copied' : 'Copy'}</span>
        </button>
      </div>
      <pre className="overflow-x-auto p-3 font-mono text-[12px] leading-5 text-foreground/90">
        <code>
          {content.split('\n').map((line, i, arr) => (
            <span key={i}>
              {highlightLine(line, (lang || '').toLowerCase())}
              {i < arr.length - 1 ? '\n' : ''}
            </span>
          ))}
        </code>
      </pre>
    </div>
  );
}

export function MarkdownMessage({ text, onOpenFile, basePaths }: MarkdownMessageProps) {
  const blocks = parseBlocks(text);

  return (
    <div className="space-y-3 text-sm leading-relaxed text-foreground/90">
      {blocks.map((b, idx) => {
        const k = `b-${idx}`;
        if (b.kind === 'code') {
          if (b.closed && b.lang.toLowerCase() === 'mermaid') {
            return (
              <Suspense key={k} fallback={<CodeBlock lang={b.lang} content={b.content} />}>
                <MermaidBlock content={b.content} />
              </Suspense>
            );
          }
          return <CodeBlock key={k} lang={b.lang} content={b.content} />;
        }
        if (b.kind === 'heading') {
          const cls =
            b.level === 1
              ? 'text-lg font-semibold text-foreground pt-1'
              : b.level === 2
                ? 'text-base font-semibold text-foreground pt-1'
                : 'text-[14px] font-semibold text-foreground pt-1';
          return (
            <h3 key={k} className={cls}>
              {renderInline(b.text, k, onOpenFile, basePaths)}
            </h3>
          );
        }
        if (b.kind === 'ul') {
          return (
            <ul key={k} className="space-y-1.5">
              {b.items.map((it, j) => (
                <li
                  key={`${k}-${j}`}
                  className="flex items-start gap-2"
                  style={{ paddingLeft: `${it.indent * 16}px` }}
                >
                  <span className="mt-2 h-1.5 w-1.5 shrink-0 rounded-full bg-muted-foreground/60" />
                  <span className="min-w-0 flex-1">
                    {renderInline(it.text, `${k}-${j}`, onOpenFile, basePaths)}
                  </span>
                </li>
              ))}
            </ul>
          );
        }
        if (b.kind === 'ol') {
          return (
            <ol key={k} className="list-decimal space-y-1.5 pl-5 marker:text-muted-foreground">
              {b.items.map((it, j) => (
                <li key={`${k}-${j}`}>
                  {renderInline(it, `${k}-${j}`, onOpenFile, basePaths)}
                </li>
              ))}
            </ol>
          );
        }
        return (
          <p key={k} className="whitespace-pre-wrap">
            {renderInline(b.text, k, onOpenFile, basePaths)}
          </p>
        );
      })}
    </div>
  );
}
