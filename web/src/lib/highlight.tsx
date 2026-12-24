import type { ReactNode } from 'react';

const KEYWORDS = new Set([
  'as', 'async', 'await', 'break', 'case', 'catch', 'chan', 'class', 'const', 'continue',
  'def', 'default', 'defer', 'delete', 'do', 'elif', 'else', 'enum', 'export', 'extends',
  'fallthrough', 'false', 'finally', 'fn', 'for', 'from', 'func', 'function', 'go', 'goto',
  'if', 'impl', 'import', 'in', 'instanceof', 'interface', 'let', 'map', 'match', 'module',
  'mut', 'new', 'nil', 'none', 'None', 'not', 'null', 'of', 'package', 'private', 'protected',
  'pub', 'public', 'raise', 'range', 'readonly', 'return', 'select', 'self', 'static', 'struct',
  'super', 'switch', 'this', 'throw', 'true', 'True', 'False', 'try', 'type', 'typeof', 'use',
  'var', 'void', 'where', 'while', 'with', 'yield',
]);

type TokenKind = 'comment' | 'string' | 'keyword' | 'type' | 'number' | 'fn' | 'plain';

const TOKEN_CLASS: Record<TokenKind, string> = {
  comment: 'text-neutral-500 italic',
  string: 'text-emerald-300',
  keyword: 'text-violet-300',
  type: 'text-cyan-300',
  number: 'text-amber-300',
  fn: 'text-sky-300',
  plain: '',
};

const EXT_COMMENT_HASH = new Set(['py', 'sh', 'bash', 'zsh', 'yaml', 'yml', 'toml', 'makefile', 'env', 'rb']);
const EXT_COMMENT_SLASH = new Set(['ts', 'tsx', 'js', 'jsx', 'mjs', 'cjs', 'go', 'rs', 'c', 'h', 'cpp', 'java', 'kt', 'css', 'scss', 'jsonc']);

export function getLang(path: string): string {
  const base = path.split('/').pop()?.toLowerCase() ?? '';
  if (base === 'makefile' || base === 'dockerfile') return base;
  const dot = base.lastIndexOf('.');
  return dot >= 0 ? base.slice(dot + 1) : '';
}

const IMAGE_EXTS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'ico', 'svg']);

export function isImageFile(path: string): boolean {
  return IMAGE_EXTS.has(getLang(path));
}

export function fileIconColor(name: string): string {
  const ext = getLang(name);
  if (IMAGE_EXTS.has(ext)) return 'text-pink-300';
  switch (ext) {
    case 'ts':
    case 'tsx':
      return 'text-sky-400';
    case 'js':
    case 'jsx':
    case 'mjs':
    case 'cjs':
      return 'text-amber-300';
    case 'go':
      return 'text-cyan-400';
    case 'json':
    case 'jsonc':
      return 'text-yellow-300';
    case 'css':
    case 'scss':
      return 'text-indigo-300';
    case 'html':
      return 'text-orange-400';
    case 'md':
    case 'mdx':
      return 'text-violet-300';
    case 'sh':
    case 'bash':
    case 'zsh':
      return 'text-emerald-400';
    case 'sql':
      return 'text-teal-300';
    case 'yaml':
    case 'yml':
    case 'toml':
      return 'text-rose-300';
    case 'py':
      return 'text-blue-400';
    case 'rs':
      return 'text-orange-300';
    default:
      return 'text-muted-foreground';
  }
}

/** Renders a single Markdown line in source view (headings, inline code, links, lists). */
export function highlightMarkdownSourceLine(line: string): ReactNode {
  if (!line) return ' ';
  const heading = /^(#{1,6}\s+.*)$/.exec(line);
  if (heading) {
    return <span className="font-medium text-rose-400">{heading[1]}</span>;
  }
  if (/^\s*```/.test(line)) {
    return <span className="text-neutral-500">{line}</span>;
  }
  if (/^\s*\|/.test(line)) {
    const parts = line.split(/(`[^`]+`|\|)/g);
    return parts.map((p, i) => {
      if (p === '|') return <span key={i} className="text-neutral-500">|</span>;
      if (p.startsWith('`') && p.endsWith('`')) return <span key={i} className="text-emerald-400">{p}</span>;
      return p;
    });
  }

  const out: ReactNode[] = [];
  const re = /(`[^`]+`|\*\*[^*]+\*\*|\[[^\]]+\]\([^)]+\))/g;
  let last = 0;
  let m: RegExpExecArray | null;
  let k = 0;
  while ((m = re.exec(line)) !== null) {
    if (m.index > last) out.push(line.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith('`')) {
      out.push(<span key={k++} className="text-emerald-400">{tok}</span>);
    } else if (tok.startsWith('**')) {
      out.push(<span key={k++} className="font-semibold text-foreground">{tok}</span>);
    } else {
      out.push(<span key={k++} className="text-sky-300">{tok}</span>);
    }
    last = m.index + tok.length;
  }
  if (last < line.length) out.push(line.slice(last));
  return out.length === 1 && typeof out[0] === 'string' ? out[0] : out;
}

/** Lightweight single-line syntax highlighter (no heavy grammar bundle). */
export function highlightLine(line: string, lang: string): ReactNode {
  if (!line || lang === 'txt') return line;
  if (lang === 'text') return <span className="text-emerald-400">{line}</span>;
  if (lang === 'md' || lang === 'mdx') return highlightMarkdownSourceLine(line);

  const isHashComment = EXT_COMMENT_HASH.has(lang);
  const isSlashComment = EXT_COMMENT_SLASH.has(lang) || (!isHashComment && lang !== 'json' && lang !== 'html');
  const out: ReactNode[] = [];
  let i = 0;
  let plainStart = 0;
  let key = 0;

  const flushPlain = (end: number) => {
    if (end > plainStart) out.push(line.slice(plainStart, end));
  };
  const push = (kind: TokenKind, start: number, end: number) => {
    flushPlain(start);
    out.push(
      <span key={key++} className={TOKEN_CLASS[kind]}>
        {line.slice(start, end)}
      </span>,
    );
    plainStart = end;
  };

  while (i < line.length) {
    const ch = line[i];

    // Comments
    if ((isSlashComment && ch === '/' && line[i + 1] === '/') || (isHashComment && ch === '#')) {
      push('comment', i, line.length);
      return out;
    }
    if (isSlashComment && ch === '/' && line[i + 1] === '*') {
      const close = line.indexOf('*/', i + 2);
      const end = close >= 0 ? close + 2 : line.length;
      push('comment', i, end);
      i = end;
      continue;
    }

    // Strings
    if (ch === '"' || ch === "'" || ch === '`') {
      let j = i + 1;
      while (j < line.length) {
        if (line[j] === '\\') j += 2;
        else if (line[j] === ch) {
          j++;
          break;
        } else j++;
      }
      // JSON object keys vs string values
      let after = j;
      while (after < line.length && line[after] === ' ') after++;
      const isKey = lang === 'json' && ch === '"' && line[after] === ':';
      push(isKey ? 'fn' : 'string', i, j);
      i = j;
      continue;
    }

    // Numbers
    if (ch >= '0' && ch <= '9' && (i === 0 || !/[A-Za-z0-9_$]/.test(line[i - 1]))) {
      let j = i + 1;
      while (j < line.length && /[0-9a-fA-FxXoObB._]/.test(line[j])) j++;
      push('number', i, j);
      i = j;
      continue;
    }

    // Identifiers
    if ((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch === '_' || ch === '$') {
      let j = i + 1;
      while (j < line.length && /[A-Za-z0-9_$]/.test(line[j])) j++;
      const word = line.slice(i, j);
      if (KEYWORDS.has(word)) {
        push('keyword', i, j);
      } else if (line[j] === '(') {
        push('fn', i, j);
      } else if (word[0] >= 'A' && word[0] <= 'Z' && /[a-z]/.test(word)) {
        push('type', i, j);
      }
      i = j;
      continue;
    }

    i++;
  }

  flushPlain(line.length);
  return out.length === 1 && typeof out[0] === 'string' ? out[0] : out;
}
