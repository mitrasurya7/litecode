import { lazy, Suspense, useState, type ReactNode } from 'react';
import { Check, Copy } from 'lucide-react';
import { FileIcon } from './FileIcon';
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
    /(\[[^\]]+\]\s*\((?:file:\/\/|https?:\/\/)[^)]+\)|\[[^\]]+\]\([^)]+\)|`[^`]+`|\*\*[^*]+\*\*|\*[^*\n]+\*|https?:\/\/[^\s<>"'`]+)/g;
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
          const iconName = localPath ?? label;
          if (localPath && onOpenFile) {
            nodes.push(
              <button
                key={k}
                type="button"
                title={localPath}
                onClick={() => onOpenFile(localPath)}
                className="inline-flex cursor-pointer items-center gap-1 rounded-[4px] px-1 py-px align-baseline font-mono text-[12px] text-info transition-colors hover:bg-info/10 hover:underline hover:underline-offset-2"
              >
                <FileIcon name={iconName} className="size-3.5 shrink-0 translate-y-[1px]" />
                <span>{label}</span>
              </button>,
            );
          } else {
            nodes.push(
              <span
                key={k}
                title={localPath ?? href}
                className="inline-flex items-center gap-1 rounded-[4px] px-1 py-px align-baseline font-mono text-[12px] text-info"
              >
                <FileIcon name={iconName} className="size-3.5 shrink-0 translate-y-[1px]" />
                <span>{label}</span>
              </span>,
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
          className="rounded-[4px] bg-muted/80 px-1.5 py-px font-mono text-[12px] text-foreground/95"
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
    } else if (tok.startsWith('https://') || tok.startsWith('http://')) {
      let url = tok;
      let trailing = '';
      while (url.length > 0) {
        const last = url[url.length - 1];
        if (/[.,;:!?]/.test(last)) {
          trailing = last + trailing;
          url = url.slice(0, -1);
          continue;
        }
        if (last === ')') {
          const opens = (url.match(/\(/g) ?? []).length;
          const closes = (url.match(/\)/g) ?? []).length;
          if (closes > opens) {
            trailing = ')' + trailing;
            url = url.slice(0, -1);
            continue;
          }
        }
        break;
      }
      nodes.push(
        <a
          key={k}
          href={url}
          target="_blank"
          rel="noreferrer"
          className="break-all text-info underline decoration-info/50 underline-offset-2 hover:decoration-info"
        >
          {url}
        </a>,
      );
      if (trailing) nodes.push(trailing);
    }
    lastIndex = tokenRe.lastIndex;
  }

  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }
  return nodes;
}

type TableAlign = 'left' | 'center' | 'right';

type Block =
  | { kind: 'code'; lang: string; content: string; closed: boolean }
  | { kind: 'heading'; level: number; text: string }
  | { kind: 'hr' }
  | { kind: 'blockquote'; text: string }
  | { kind: 'table'; headers: string[]; aligns: TableAlign[]; rows: string[][] }
  | { kind: 'ul'; items: { text: string; indent: number }[] }
  | { kind: 'ol'; start: number; items: string[] }
  | { kind: 'p'; text: string };

const HR_RE = /^\s*(?:(?:\*\s*){3,}|(?:-\s*){3,}|(?:_\s*){3,})$/;

function splitTableRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith('|')) s = s.slice(1);
  if (s.endsWith('|')) {
    let backslashes = 0;
    for (let k = s.length - 2; k >= 0 && s[k] === '\\'; k--) backslashes++;
    if (backslashes % 2 === 0) s = s.slice(0, -1);
  }

  const cells: string[] = [];
  let cell = '';
  let inCode = false;
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (ch === '\\' && s[i + 1] === '|') {
      cell += '|';
      i++;
      continue;
    }
    if (ch === '`') {
      inCode = !inCode;
      cell += ch;
      continue;
    }
    if (ch === '|' && !inCode) {
      cells.push(cell.trim());
      cell = '';
      continue;
    }
    cell += ch;
  }
  cells.push(cell.trim());
  return cells;
}

function parseTableAlign(line: string): TableAlign[] | null {
  if (!line.includes('|')) return null;
  const cells = splitTableRow(line);
  if (cells.length === 0) return null;
  const aligns: TableAlign[] = [];
  for (const c of cells) {
    if (!/^:?-{1,}:?$/.test(c)) return null;
    if (c.startsWith(':') && c.endsWith(':')) aligns.push('center');
    else if (c.endsWith(':')) aligns.push('right');
    else aligns.push('left');
  }
  return aligns;
}

function parseTableHeader(lines: string[], idx: number): { headers: string[]; aligns: TableAlign[] } | null {
  if (idx + 1 >= lines.length || !lines[idx].includes('|')) return null;
  const aligns = parseTableAlign(lines[idx + 1]);
  if (!aligns) return null;
  const headers = splitTableRow(lines[idx]);
  if (headers.length !== aligns.length) return null;
  return { headers, aligns };
}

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

    // Horizontal rule (---, ***, ___)
    if (HR_RE.test(line)) {
      blocks.push({ kind: 'hr' });
      i++;
      continue;
    }

    // Blockquote (> ...)
    if (/^\s*>\s?/.test(line)) {
      const qLines: string[] = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        qLines.push(lines[i].replace(/^\s*>\s?/, ''));
        i++;
      }
      blocks.push({ kind: 'blockquote', text: qLines.join('\n') });
      continue;
    }

    // Unordered list (supports 2-space nesting and wrapped link destinations)
    if (/^\s*[-*]\s+/.test(line)) {
      const items: { text: string; indent: number }[] = [];
      while (i < lines.length) {
        if (HR_RE.test(lines[i])) break;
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

    // Ordered list (supports wrapped link destinations and preserves start index)
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      let start = 1;
      while (i < lines.length) {
        const m = lines[i].match(/^\s*(\d+)\.\s+(.*)$/);
        if (!m) break;
        if (items.length === 0) start = parseInt(m[1], 10);
        let text = m[2];
        i++;
        if (i < lines.length && /^\s*\((?:file:\/\/|https?:\/\/)[^)]+\)\*{0,2}\s*$/.test(lines[i])) {
          text += lines[i].trim();
          i++;
        }
        items.push(text);
      }
      blocks.push({ kind: 'ol', start, items });
      continue;
    }

    // GFM table (header row + delimiter row + optional body rows)
    const tableHead = parseTableHeader(lines, i);
    if (tableHead) {
      const { headers, aligns } = tableHead;
      const rows: string[][] = [];
      i += 2;
      while (
        i < lines.length &&
        lines[i].trim() !== '' &&
        lines[i].includes('|') &&
        !/^\s*```/.test(lines[i])
      ) {
        const rawRow = splitTableRow(lines[i]);
        const row = headers.map((_, col) => rawRow[col] ?? '');
        rows.push(row);
        i++;
      }
      blocks.push({ kind: 'table', headers, aligns, rows });
      continue;
    }

    // Paragraph (join consecutive plain lines)
    const pLines: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !/^\s*```/.test(lines[i]) &&
      !/^#{1,4}\s+/.test(lines[i]) &&
      !HR_RE.test(lines[i]) &&
      !/^\s*>\s?/.test(lines[i]) &&
      !/^\s*[-*]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i]) &&
      !parseTableHeader(lines, i)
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
        if (b.kind === 'hr') {
          return <hr key={k} className="my-2 border-t border-border/70" />;
        }
        if (b.kind === 'blockquote') {
          return (
            <blockquote
              key={k}
              className="whitespace-pre-wrap border-l-2 border-border pl-3.5 text-muted-foreground"
            >
              {renderInline(b.text, k, onOpenFile, basePaths)}
            </blockquote>
          );
        }
        if (b.kind === 'table') {
          const alignClass = (a: TableAlign) =>
            a === 'center' ? 'text-center' : a === 'right' ? 'text-right tabular-nums' : 'text-left';
          return (
            <div key={k} className="overflow-x-auto rounded-lg border border-border bg-card">
              <table className="w-full border-collapse text-[13px] leading-relaxed">
                <thead className="border-b border-border bg-muted/40 text-[12px] font-semibold text-foreground">
                  <tr>
                    {b.headers.map((h, col) => (
                      <th
                        key={`${k}-h-${col}`}
                        className={`whitespace-nowrap px-3 py-2 ${alignClass(b.aligns[col])}`}
                      >
                        {renderInline(h, `${k}-h-${col}`, onOpenFile, basePaths)}
                      </th>
                    ))}
                  </tr>
                </thead>
                {b.rows.length > 0 && (
                  <tbody className="divide-y divide-border/70">
                    {b.rows.map((row, r) => (
                      <tr key={`${k}-r-${r}`} className="transition-colors hover:bg-muted/25">
                        {row.map((cell, col) => (
                          <td
                            key={`${k}-r-${r}-c-${col}`}
                            className={`px-3 py-2 align-top ${alignClass(b.aligns[col])}`}
                          >
                            {renderInline(cell, `${k}-r-${r}-c-${col}`, onOpenFile, basePaths)}
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                )}
              </table>
            </div>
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
                  <span
                    className={
                      it.indent === 0
                        ? 'mt-[9px] h-1.5 w-1.5 shrink-0 rounded-full bg-muted-foreground/70'
                        : 'mt-[9px] h-1.5 w-1.5 shrink-0 rounded-full border border-muted-foreground/70 bg-transparent'
                    }
                  />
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
            <ol
              key={k}
              start={b.start}
              className="list-decimal space-y-1.5 pl-6 marker:text-muted-foreground"
            >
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
