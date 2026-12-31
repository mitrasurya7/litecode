import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Code2,
  Copy,
  Download,
  Eye,
  Loader2,
  Maximize2,
  Minimize2,
  PanelRight,
  Pencil,
  Plus,
  RefreshCw,
  Save,
  Search,
  WrapText,
  X,
} from 'lucide-react';
import { api } from '../api';
import { FileIcon } from '../components/FileIcon';
import { MarkdownMessage } from '../components/MarkdownMessage';
import { OpenInIDEMenu } from '../components/OpenInIDEMenu';
import { Button } from '../components/ui/button';
import { getLang, highlightLine, isImageFile } from '../lib/highlight';
import { cn } from '../lib/utils';
import type { FileSearchMode, Session, SessionFileResponse } from '../types/api';
import { WorktreeFileTree } from './WorktreeFileTree';

interface FileViewerProps {
  session: Session;
  workspaceName?: string;
  path: string;
  editable?: boolean;
  expanded?: boolean;
  onToggleExpand?: () => void;
  onSelectPath: (path: string) => void;
  onClose: () => void;
  onError?: (msg: string) => void;
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

interface CompletionItem {
  label: string;
  kind: 'fn' | 'type' | 'var';
  source: string;
}

const LOCAL_SYMBOL_RE =
  /^\s*(?:export\s+(?:default\s+)?)?(?:pub(?:\([^)]+\))?\s+)?(?:async\s+)?(func|function|def|fn|class|struct|interface|type|enum|trait|const|let)\s+(?:\([^)]+\)\s+)?([A-Za-z_][A-Za-z0-9_]*)/;

function extractLocalSymbols(content: string): CompletionItem[] {
  const seen = new Set<string>();
  const items: CompletionItem[] = [];
  for (const line of content.split(/\r?\n/)) {
    const m = LOCAL_SYMBOL_RE.exec(line);
    if (!m) continue;
    const kw = m[1].toLowerCase();
    const label = m[2];
    if (seen.has(label)) continue;
    seen.add(label);
    let kind: CompletionItem['kind'] = 'var';
    if (kw === 'func' || kw === 'function' || kw === 'def' || kw === 'fn') {
      kind = 'fn';
    } else if (
      kw === 'class' ||
      kw === 'struct' ||
      kw === 'interface' ||
      kw === 'type' ||
      kw === 'enum' ||
      kw === 'trait'
    ) {
      kind = 'type';
    } else if (line.includes('=>') || line.includes('function(') || line.includes('function ')) {
      kind = 'fn';
    }
    items.push({ label, kind, source: 'file' });
  }
  return items;
}

function getWordPrefixAtCursor(text: string, cursorPos: number): { prefix: string; start: number } {
  const before = text.slice(0, cursorPos);
  const m = /([A-Za-z_][A-Za-z0-9_]*)$/.exec(before);
  if (!m) return { prefix: '', start: cursorPos };
  return { prefix: m[1], start: cursorPos - m[1].length };
}

// Track fenced code blocks inside Markdown files so bash/ts/go/text blocks highlight properly.
function highlightContentLines(
  content: string,
  lang: string,
  isMarkdown: boolean,
  trimTrailingNewline: boolean,
): ReactNode[] {
  const source = trimTrailingNewline ? content.replace(/\r?\n$/, '') : content;
  const rawLines = source.split(/\r?\n/);
  let fenceLang: string | null = null;
  return rawLines.map((line) => {
    if (isMarkdown) {
      const fence = /^\s*```([\w-]*)/.exec(line);
      if (fence) {
        fenceLang = fenceLang === null ? (fence[1] || 'text').toLowerCase() : null;
        return <span className="text-neutral-500">{line}</span>;
      }
      if (fenceLang !== null) {
        return line ? highlightLine(line, fenceLang) : ' ';
      }
    }
    return line ? highlightLine(line, lang) : ' ';
  });
}

export function FileViewer({
  session,
  workspaceName,
  path,
  editable = false,
  expanded = false,
  onToggleExpand,
  onSelectPath,
  onClose,
  onError,
}: FileViewerProps) {
  const [openTabs, setOpenTabs] = useState<string[]>([path]);
  const [treeOpen, setTreeOpen] = useState(true);
  const [searchQuery, setSearchQuery] = useState('');
  const [searchMode, setSearchMode] = useState<FileSearchMode>('files');
  const [refreshKey, setRefreshKey] = useState(0);
  const [wordWrap, setWordWrap] = useState(false);
  const [mdPreview, setMdPreview] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [findIdx, setFindIdx] = useState(0);
  const [highlightedLine, setHighlightedLine] = useState<number | null>(null);
  const [compPrefix, setCompPrefix] = useState('');
  const [compStart, setCompStart] = useState(0);
  const [compCursor, setCompCursor] = useState(0);
  const [compOpen, setCompOpen] = useState(false);
  const [compIndex, setCompIndex] = useState(0);
  const [remoteSymbols, setRemoteSymbols] = useState<CompletionItem[]>([]);
  const viewerRef = useRef<HTMLDivElement | null>(null);
  const codeScrollRef = useRef<HTMLDivElement | null>(null);
  const findInputRef = useRef<HTMLInputElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const editorRef = useRef<HTMLTextAreaElement | null>(null);
  const activeTabRef = useRef<HTMLDivElement | null>(null);
  const pendingLineRef = useRef<number | null>(null);
  const highlightTimerRef = useRef<number | null>(null);

  const isImage = isImageFile(path);
  const lang = getLang(path);
  const isMarkdown = lang === 'md' || lang === 'mdx';

  const [data, setData] = useState<SessionFileResponse | null>(null);
  const [loading, setLoading] = useState(!isImage);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [saving, setSaving] = useState(false);
  const [savedFlash, setSavedFlash] = useState(false);
  const [imgVersion, setImgVersion] = useState(0);
  const [imgDims, setImgDims] = useState<{ w: number; h: number } | null>(null);
  const [imgZoom, setImgZoom] = useState<'fit' | 'actual'>('fit');
  const [tabMenu, setTabMenu] = useState<{ tabPath: string; x: number; y: number } | null>(null);
  const [tabMenuPos, setTabMenuPos] = useState<{ left: number; top: number } | null>(null);
  const tabMenuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!tabMenu) return;
    const close = () => setTabMenu(null);
    const onPointerDown = (e: MouseEvent) => {
      if (tabMenuRef.current && e.target instanceof Node && tabMenuRef.current.contains(e.target)) return;
      setTabMenu(null);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setTabMenu(null);
    };
    document.addEventListener('mousedown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('blur', close);
    window.addEventListener('resize', close);
    window.addEventListener('scroll', close, true);
    return () => {
      document.removeEventListener('mousedown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('blur', close);
      window.removeEventListener('resize', close);
      window.removeEventListener('scroll', close, true);
    };
  }, [tabMenu]);

  useLayoutEffect(() => {
    if (!tabMenu || !tabMenuRef.current) return;
    const rect = tabMenuRef.current.getBoundingClientRect();
    const margin = 8;
    const left = Math.max(margin, Math.min(tabMenu.x, window.innerWidth - rect.width - margin));
    const top = Math.max(margin, Math.min(tabMenu.y, window.innerHeight - rect.height - margin));
    setTabMenuPos({ left, top });
  }, [tabMenu]);

  useEffect(() => {
    setOpenTabs((prev) => (prev.includes(path) ? prev : [...prev, path]));
  }, [path]);

  useEffect(() => {
    activeTabRef.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [path, openTabs.length]);

  const load = useCallback(async () => {
    if (isImage) {
      setError(null);
      setImgDims(null);
      setImgVersion((v) => v + 1);
      return;
    }
    setLoading(true);
    setError(null);
    try {
      setData(await api.readSessionFile(session.id, path));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load file');
      setData(null);
    } finally {
      setLoading(false);
    }
  }, [session.id, path, isImage]);

  useEffect(() => {
    setData(null);
    setEditing(false);
    setDraft('');
    setSavedFlash(false);
    setImgDims(null);
    setImgZoom('fit');
    setError(null);
    if (!isMarkdown) setMdPreview(false);
    if (!isImage) void load();
  }, [load, isImage, isMarkdown]);

  useEffect(() => {
    if (!editable) setEditing(false);
  }, [editable]);

  const canEdit = editable && !isImage && !!data && !data.binary && !data.truncated;
  const isEditing = canEdit && editing;
  const isDirty = isEditing && data !== null && draft !== data.content;

  useEffect(() => {
    if (isEditing) {
      editorRef.current?.focus({ preventScroll: true });
    }
  }, [isEditing]);

  function confirmDiscard(): boolean {
    if (!isDirty) return true;
    return window.confirm('Discard unsaved changes?');
  }

  const jumpToLine = useCallback((line: number) => {
    const container = codeScrollRef.current;
    if (!container) return false;
    const el = container.querySelector<HTMLElement>(`[data-line="${line}"]`);
    if (!el) return false;
    el.scrollIntoView({ block: 'center', behavior: 'smooth' });
    setHighlightedLine(line);
    if (highlightTimerRef.current !== null) {
      window.clearTimeout(highlightTimerRef.current);
    }
    highlightTimerRef.current = window.setTimeout(() => {
      setHighlightedLine(null);
      highlightTimerRef.current = null;
    }, 1800);
    return true;
  }, []);

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (!pendingLineRef.current || !data || data.binary || isImage || mdPreview) return;
    const target = pendingLineRef.current;
    const raf = window.requestAnimationFrame(() => {
      if (jumpToLine(target)) {
        pendingLineRef.current = null;
      }
    });
    return () => window.cancelAnimationFrame(raf);
  }, [data, path, isImage, mdPreview, jumpToLine]);

  function handleSelectFile(nextPath: string) {
    if (nextPath === path) return;
    if (!confirmDiscard()) return;
    onSelectPath(nextPath);
  }

  function handleSelectMatch(nextPath: string, line: number) {
    if (nextPath === path) {
      setMdPreview(false);
      if (!jumpToLine(line)) {
        pendingLineRef.current = line;
      }
      return;
    }
    if (!confirmDiscard()) return;
    pendingLineRef.current = line;
    onSelectPath(nextPath);
  }

  // Ctrl/Cmd+F for in-file find; Ctrl/Cmd+Shift+F for workspace text search.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== 'f') return;
      const active = document.activeElement;
      const insideViewer =
        !active || active === document.body || (viewerRef.current?.contains(active) ?? false);
      if (!insideViewer) return;
      e.preventDefault();
      if (e.shiftKey) {
        setTreeOpen(true);
        setSearchMode('text');
        window.setTimeout(() => searchInputRef.current?.focus(), 20);
      } else {
        setFindOpen(true);
        setMdPreview(false);
        window.setTimeout(() => findInputRef.current?.focus(), 10);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  const findMatchLines = useMemo(() => {
    const q = findQuery.trim().toLowerCase();
    if (!findOpen || !q) return [];
    const source = isEditing ? draft : (data?.content ?? '');
    if (!source) return [];
    const lines = source.split(/\r?\n/);
    const hits: number[] = [];
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].toLowerCase().includes(q)) hits.push(i + 1);
    }
    return hits;
  }, [findOpen, findQuery, isEditing, draft, data]);

  useEffect(() => {
    if (findMatchLines.length === 0) {
      setFindIdx(0);
      return;
    }
    const clamped = findIdx % findMatchLines.length;
    if (clamped !== findIdx) {
      setFindIdx(clamped);
      return;
    }
    jumpToLine(findMatchLines[clamped]);
  }, [findMatchLines, findIdx, jumpToLine]);

  const localSymbols = useMemo(() => {
    if (!isEditing) return [];
    return extractLocalSymbols(draft);
  }, [isEditing, draft]);

  useEffect(() => {
    if (!isEditing || !compOpen || compPrefix.length < 2) {
      setRemoteSymbols([]);
      return;
    }
    let cancelled = false;
    const t = window.setTimeout(() => {
      void api
        .grepSessionFiles(session.id, compPrefix, 'symbols')
        .then((res) => {
          if (cancelled) return;
          const mapped: CompletionItem[] = [];
          const seen = new Set<string>();
          for (const m of res.matches ?? []) {
            if (!m.symbol || seen.has(m.symbol)) continue;
            seen.add(m.symbol);
            mapped.push({
              label: m.symbol,
              kind: m.kind ?? 'var',
              source: m.path.split('/').pop() || m.path,
            });
          }
          setRemoteSymbols(mapped);
        })
        .catch(() => {
          if (!cancelled) setRemoteSymbols([]);
        });
    }, 140);
    return () => {
      cancelled = true;
      window.clearTimeout(t);
    };
  }, [isEditing, compOpen, compPrefix, session.id]);

  const completionItems = useMemo(() => {
    if (!isEditing || !compOpen || !compPrefix) return [];
    const pl = compPrefix.toLowerCase();
    const seen = new Set<string>();
    const out: CompletionItem[] = [];
    for (const item of [...localSymbols, ...remoteSymbols]) {
      if (item.label === compPrefix) continue;
      if (!item.label.toLowerCase().includes(pl)) continue;
      if (seen.has(item.label)) continue;
      seen.add(item.label);
      out.push(item);
      if (out.length >= 8) break;
    }
    out.sort((a, b) => {
      const aStarts = a.label.toLowerCase().startsWith(pl) ? 0 : 1;
      const bStarts = b.label.toLowerCase().startsWith(pl) ? 0 : 1;
      if (aStarts !== bStarts) return aStarts - bStarts;
      return a.label.localeCompare(b.label);
    });
    return out;
  }, [isEditing, compOpen, compPrefix, localSymbols, remoteSymbols]);

  function updateCompletionFromInput(value: string, cursorPos: number, force = false) {
    const { prefix, start } = getWordPrefixAtCursor(value, cursorPos);
    if (force ? prefix.length >= 1 : prefix.length >= 2) {
      setCompPrefix(prefix);
      setCompStart(start);
      setCompCursor(cursorPos);
      setCompIndex(0);
      setCompOpen(true);
    } else {
      setCompOpen(false);
    }
  }

  function applyCompletion(item: CompletionItem) {
    const nextChar = draft[compCursor] ?? '';
    const appendParens = item.kind === 'fn' && nextChar !== '(';
    const inserted = appendParens ? `${item.label}()` : item.label;
    const nextDraft = draft.slice(0, compStart) + inserted + draft.slice(compCursor);
    const nextPos = compStart + item.label.length + (appendParens ? 1 : 0);
    setDraft(nextDraft);
    setCompOpen(false);
    window.requestAnimationFrame(() => {
      const el = editorRef.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(nextPos, nextPos);
    });
  }

  function handleCloseViewer() {
    if (!confirmDiscard()) return;
    onClose();
  }

  function startEdit() {
    if (!canEdit || !data) return;
    setDraft(data.content);
    setMdPreview(false);
    setEditing(true);
    setError(null);
  }

  function cancelEdit() {
    if (!confirmDiscard()) return;
    setEditing(false);
    setDraft('');
  }

  async function handleSave() {
    if (!isEditing || saving) return;
    setSaving(true);
    setError(null);
    try {
      const updated = await api.writeSessionFile(session.id, path, draft);
      setData(updated);
      setDraft(updated.content);
      setSavedFlash(true);
      setTimeout(() => setSavedFlash(false), 1200);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save file');
    } finally {
      setSaving(false);
    }
  }

  const renderedLines = useMemo(() => {
    if (!data || data.binary) return [];
    return highlightContentLines(data.content, lang, isMarkdown, true);
  }, [data, isMarkdown, lang]);

  const draftLines = useMemo(() => {
    if (!isEditing) return [];
    return highlightContentLines(draft, lang, isMarkdown, false);
  }, [isEditing, draft, isMarkdown, lang]);

  function closeTab(tabPath: string) {
    if (tabPath === path && !confirmDiscard()) return;
    setOpenTabs((prev) => {
      const next = prev.filter((p) => p !== tabPath);
      if (next.length === 0) {
        onClose();
        return prev;
      }
      if (tabPath === path) {
        onSelectPath(next[next.length - 1]);
      }
      return next;
    });
  }

  function handleDownload() {
    const filename = path.split('/').pop() || 'file';
    if (isImage) {
      const a = document.createElement('a');
      a.href = api.sessionFileRawUrl(session.id, path);
      a.download = filename;
      a.click();
      return;
    }
    if (!data || data.binary) return;
    const blob = new Blob([data.content], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
  }

  const segments = path.split('/').filter(Boolean);
  const rawUrl = `${api.sessionFileRawUrl(session.id, path)}&v=${imgVersion}`;
  const fullAbsPath = `${session.worktree_path.replace(/\/$/, '')}/${path}`;

  return (
    <div ref={viewerRef} className="flex min-h-0 flex-1 flex-col bg-background">
      {/* Top Tab Bar */}
      <div className="flex h-10 shrink-0 items-center justify-between gap-2 border-b border-border px-2">
        <div
          onWheel={(e) => {
            if (e.deltaY !== 0 && e.deltaX === 0 && e.currentTarget.scrollWidth > e.currentTarget.clientWidth) {
              e.currentTarget.scrollLeft += e.deltaY;
            }
          }}
          className="flex h-full min-w-0 flex-1 items-center gap-1 overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        >
          {openTabs.map((tabPath) => {
            const active = tabPath === path;
            const name = tabPath.split('/').pop() || tabPath;
            return (
              <div
                key={tabPath}
                ref={active ? activeTabRef : undefined}
                onContextMenu={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  setTabMenuPos({ left: e.clientX, top: e.clientY });
                  setTabMenu({ tabPath, x: e.clientX, y: e.clientY });
                }}
                className={cn(
                  'group flex h-7 shrink-0 items-center gap-1.5 rounded-md pl-2 pr-1 text-xs transition-colors',
                  active
                    ? 'bg-accent text-foreground font-medium'
                    : 'text-muted-foreground hover:bg-accent/50 hover:text-foreground',
                )}
              >
                <button
                  type="button"
                  onClick={() => handleSelectFile(tabPath)}
                  className="flex cursor-pointer items-center gap-1.5"
                >
                  <FileIcon name={name} className="size-3.5" />
                  <span className="max-w-[160px] truncate">{name}</span>
                </button>
                <button
                  type="button"
                  title="Close tab"
                  onClick={() => closeTab(tabPath)}
                  className={cn(
                    'flex size-4 cursor-pointer items-center justify-center rounded hover:bg-background/60',
                    active ? 'opacity-70 hover:opacity-100' : 'opacity-0 group-hover:opacity-70 hover:!opacity-100',
                  )}
                >
                  <X className="size-3" />
                </button>
              </div>
            );
          })}

          <Button
            variant="ghost"
            size="icon-xs"
            title="Open another file"
            onClick={() => {
              setTreeOpen(true);
              requestAnimationFrame(() => searchInputRef.current?.focus());
            }}
          >
            <Plus className="size-3.5" />
          </Button>
        </div>

        {tabMenu && tabMenuPos && (
          <div
            ref={tabMenuRef}
            role="menu"
            aria-label="Tab actions"
            style={{ left: tabMenuPos.left, top: tabMenuPos.top }}
            onMouseDown={(e) => e.preventDefault()}
            onContextMenu={(e) => {
              e.preventDefault();
              e.stopPropagation();
            }}
            className="fixed z-[100] min-w-[160px] select-none rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-xl"
          >
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                const target = tabMenu.tabPath;
                setTabMenu(null);
                closeTab(target);
              }}
              className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-xs text-foreground transition-colors hover:bg-accent"
            >
              <X className="size-3.5 shrink-0 text-muted-foreground" />
              <span>Close</span>
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setTabMenu(null);
                handleCloseViewer();
              }}
              className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-xs text-foreground transition-colors hover:bg-accent"
            >
              <X className="size-3.5 shrink-0 text-muted-foreground" />
              <span>Close All</span>
            </button>
          </div>
        )}

        <div className="flex shrink-0 items-center gap-0.5">
          {onToggleExpand && (
            <Button
              variant="ghost"
              size="icon-sm"
              title={expanded ? 'Restore split view' : 'Maximize file viewer'}
              onClick={onToggleExpand}
            >
              {expanded ? <Minimize2 className="size-3.5" /> : <Maximize2 className="size-3.5" />}
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon-sm"
            title={treeOpen ? 'Hide file tree' : 'Show file tree'}
            aria-pressed={treeOpen}
            onClick={() => setTreeOpen((v) => !v)}
            className={cn(treeOpen && 'bg-accent text-foreground')}
          >
            <PanelRight className="size-4" />
          </Button>
          <Button variant="ghost" size="icon-sm" title="Close file viewer" onClick={handleCloseViewer}>
            <X className="size-4" />
          </Button>
        </div>
      </div>

      {/* Main Split Body */}
      <div className="flex min-h-0 flex-1">
        {/* Left: Breadcrumb + Toolbar + Code/Preview */}
        <div className="@container flex min-w-0 flex-1 flex-col">
          <div className="flex h-10 shrink-0 items-center justify-between gap-2 border-b border-border px-3 text-xs">
            <div
              title={`${workspaceName || 'Worktree'}/${path}`}
              className="flex min-w-0 flex-1 items-center gap-1 overflow-hidden text-muted-foreground"
            >
              <span className="hidden min-w-0 truncate @[500px]:inline">{workspaceName || 'Worktree'}</span>
              {segments.map((seg, idx) => {
                const isLast = idx === segments.length - 1;
                return (
                  <span
                    key={idx}
                    className={cn(
                      'min-w-0 items-center gap-1',
                      isLast ? 'flex' : 'hidden @[500px]:flex',
                    )}
                  >
                    <ChevronRight
                      className={cn(
                        'size-3 shrink-0 opacity-50',
                        isLast && 'hidden @[500px]:block',
                      )}
                    />
                    <span className={cn('truncate', isLast && 'font-medium text-foreground')}>
                      {seg}
                    </span>
                  </span>
                );
              })}
              {isImage && imgDims && (
                <span className="ml-2 hidden shrink-0 font-mono text-[11px] text-muted-foreground/80 @[400px]:inline">
                  {imgDims.w}×{imgDims.h}
                </span>
              )}
              {!isImage && data && (
                <span className="ml-2 hidden shrink-0 font-mono text-[11px] text-muted-foreground/80 @[400px]:inline">
                  {formatBytes(data.size)}
                </span>
              )}
              {isDirty && (
                <span
                  title="Unsaved changes"
                  className="ml-2 shrink-0 rounded bg-warning/15 p-1 text-[10px] font-medium text-warning @[360px]:px-1.5 @[360px]:py-0.5"
                >
                  <span className="hidden @[360px]:inline">Unsaved</span>
                  <span className="block size-1.5 rounded-full bg-warning @[360px]:hidden" aria-label="Unsaved changes" />
                </span>
              )}
              {savedFlash && !isDirty && (
                <span className="ml-2 shrink-0 text-[10px] font-medium text-success">
                  Saved
                </span>
              )}
            </div>

            <div className="flex shrink-0 items-center gap-1">
              {canEdit && !isEditing && (
                <Button
                  variant="ghost"
                  size="xs"
                  title="Edit file"
                  aria-label="Edit file"
                  onClick={startEdit}
                  className="h-7 w-7 px-0 @[620px]:w-auto @[620px]:px-2"
                >
                  <Pencil className="size-3.5" />
                  <span className="hidden @[620px]:inline">Edit</span>
                </Button>
              )}
              {isEditing && (
                <>
                  <Button
                    variant="default"
                    size="xs"
                    title="Save file (Ctrl+S)"
                    aria-label="Save file"
                    onClick={() => void handleSave()}
                    disabled={saving || !isDirty}
                    className="h-7 w-7 px-0 @[620px]:w-auto @[620px]:px-2"
                  >
                    {saving ? <Loader2 className="size-3.5 animate-spin" /> : <Save className="size-3.5" />}
                    <span className="hidden @[620px]:inline">Save</span>
                  </Button>
                  <Button
                    variant="ghost"
                    size="xs"
                    title="Cancel editing"
                    aria-label="Cancel editing"
                    onClick={cancelEdit}
                    disabled={saving}
                    className="h-7 w-7 px-0 @[620px]:w-auto @[620px]:px-2"
                  >
                    <X className="size-3.5" />
                    <span className="hidden @[620px]:inline">Cancel</span>
                  </Button>
                </>
              )}
              <OpenInIDEMenu
                path={fullAbsPath}
                onError={onError}
                labelClassName="hidden @[620px]:inline"
              />
              {isImage && (
                <Button
                  variant="ghost"
                  size="xs"
                  title="Toggle zoom"
                  onClick={() => setImgZoom((z) => (z === 'fit' ? 'actual' : 'fit'))}
                >
                  {imgZoom === 'fit' ? 'Fit' : '100%'}
                </Button>
              )}
              {!isImage && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  title="Toggle word wrap"
                  aria-pressed={wordWrap}
                  onClick={() => setWordWrap((v) => !v)}
                  className={cn(wordWrap && 'bg-accent text-foreground')}
                >
                  <WrapText className="size-3.5" />
                </Button>
              )}
              {isMarkdown && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  title={mdPreview ? 'View source' : 'Preview Markdown'}
                  aria-pressed={mdPreview}
                  disabled={isEditing}
                  onClick={() => setMdPreview((v) => !v)}
                  className={cn(mdPreview && 'bg-accent text-foreground')}
                >
                  {mdPreview ? <Code2 className="size-3.5" /> : <Eye className="size-3.5" />}
                </Button>
              )}
              {!isImage && data && !data.binary && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  title="Copy content"
                  onClick={() => {
                    void navigator.clipboard?.writeText(data.content).then(() => {
                      setCopied(true);
                      setTimeout(() => setCopied(false), 1200);
                    });
                  }}
                >
                  {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
                </Button>
              )}
              <Button variant="ghost" size="icon-sm" title="Download" onClick={handleDownload}>
                <Download className="size-3.5" />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                title="Refresh"
                onClick={() => {
                  if (!confirmDiscard()) return;
                  setEditing(false);
                  void load();
                }}
                disabled={!isImage && loading}
              >
                <RefreshCw className={cn('size-3.5', !isImage && loading && 'animate-spin')} />
              </Button>
            </div>
          </div>

          {error && (
            <div className="border-b border-destructive/20 bg-destructive/10 px-4 py-2 text-xs text-destructive">
              {error}
            </div>
          )}

          <div ref={codeScrollRef} className="relative min-h-0 flex-1 overflow-auto">
            {findOpen && !isImage && (
              <div className="sticky top-2 z-20 ml-auto mr-3 flex w-fit items-center gap-1 rounded-md border border-border bg-popover/95 px-2 py-1 shadow-md backdrop-blur">
                <Search className="size-3 text-muted-foreground" />
                <input
                  ref={findInputRef}
                  value={findQuery}
                  onChange={(e) => {
                    setFindQuery(e.target.value);
                    setFindIdx(0);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      setFindOpen(false);
                    } else if (e.key === 'Enter' && findMatchLines.length > 0) {
                      e.preventDefault();
                      setFindIdx((i) =>
                        e.shiftKey
                          ? (i - 1 + findMatchLines.length) % findMatchLines.length
                          : (i + 1) % findMatchLines.length,
                      );
                    }
                  }}
                  placeholder="Find in file"
                  className="w-40 bg-transparent text-xs text-foreground outline-none placeholder:text-muted-foreground"
                />
                <span className="min-w-[38px] text-center font-mono text-[10px] tabular-nums text-muted-foreground">
                  {findMatchLines.length === 0 ? '0/0' : `${findIdx + 1}/${findMatchLines.length}`}
                </span>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  title="Previous match (Shift+Enter)"
                  disabled={findMatchLines.length === 0}
                  onClick={() =>
                    setFindIdx((i) => (i - 1 + findMatchLines.length) % findMatchLines.length)
                  }
                >
                  <ChevronUp className="size-3" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  title="Next match (Enter)"
                  disabled={findMatchLines.length === 0}
                  onClick={() => setFindIdx((i) => (i + 1) % findMatchLines.length)}
                >
                  <ChevronDown className="size-3" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  title="Close find (Esc)"
                  onClick={() => setFindOpen(false)}
                >
                  <X className="size-3" />
                </Button>
              </div>
            )}
            {isImage ? (
              <div
                className="flex min-h-full items-center justify-center p-6"
                style={{
                  backgroundImage:
                    'linear-gradient(45deg, rgba(255,255,255,0.03) 25%, transparent 25%), linear-gradient(-45deg, rgba(255,255,255,0.03) 25%, transparent 25%), linear-gradient(45deg, transparent 75%, rgba(255,255,255,0.03) 75%), linear-gradient(-45deg, transparent 75%, rgba(255,255,255,0.03) 75%)',
                  backgroundSize: '16px 16px',
                  backgroundPosition: '0 0, 0 8px, 8px -8px, -8px 0',
                }}
              >
                {!error && (
                  <img
                    key={imgVersion}
                    src={rawUrl}
                    alt={path}
                    onLoad={(e) => {
                      const img = e.currentTarget;
                      setImgDims({ w: img.naturalWidth, h: img.naturalHeight });
                    }}
                    onError={() => setError('Failed to load image preview.')}
                    className={cn(
                      'rounded border border-border shadow-sm',
                      imgZoom === 'fit' ? 'max-h-[calc(100vh-140px)] max-w-full object-contain' : 'max-w-none',
                    )}
                  />
                )}
              </div>
            ) : loading && !data ? (
              <div className="flex items-center gap-2 p-4 text-xs text-muted-foreground">
                <Loader2 className="size-3.5 animate-spin" />
                Loading file…
              </div>
            ) : data?.binary ? (
              <p className="p-4 text-xs text-muted-foreground">
                Binary file ({formatBytes(data.size)}) — preview is not available.
              </p>
            ) : !isEditing && mdPreview && data ? (
              <div className="mx-auto max-w-3xl px-8 py-6">
                <MarkdownMessage
                  text={data.content}
                  basePaths={[session.worktree_path]}
                  onOpenFile={onSelectPath}
                />
              </div>
            ) : !isEditing && data && data.content === '' ? (
              <p className="p-4 text-xs text-muted-foreground">Empty file.</p>
            ) : (
              <div
                className={cn(
                  'relative min-h-full font-mono text-[12.5px] leading-[20px] [tab-size:4]',
                  wordWrap ? 'w-full' : 'w-max min-w-full',
                )}
              >
                <div
                  aria-hidden={isEditing || undefined}
                  className={cn('py-2', isEditing && 'pointer-events-none select-none')}
                >
                  {(isEditing ? draftLines : renderedLines).map((node, i) => {
                    const lineNum = i + 1;
                    const isHighlighted = highlightedLine === lineNum;
                    const isFindHit = findOpen && findQuery.trim() !== '' && findMatchLines.includes(lineNum);
                    return (
                      <div
                        key={i}
                        data-line={lineNum}
                        className={cn(
                          'flex transition-colors duration-300',
                          !isEditing && 'hover:bg-accent/25',
                          isFindHit && 'bg-amber-500/10',
                          isHighlighted && 'bg-sky-500/20',
                        )}
                      >
                        <span className="w-12 shrink-0 select-none pl-1 pr-3 text-right text-[11px] leading-[20px] tabular-nums text-muted-foreground/45">
                          {lineNum}
                        </span>
                        <span
                          className={cn(
                            'pl-1 pr-6 text-foreground/90',
                            wordWrap ? 'min-w-0 flex-1 whitespace-pre-wrap break-words' : 'whitespace-pre',
                          )}
                        >
                          {node}
                        </span>
                      </div>
                    );
                  })}
                </div>
                {isEditing && (
                  <textarea
                    ref={editorRef}
                    aria-label={`Edit ${path}`}
                    value={draft}
                    wrap={wordWrap ? 'soft' : 'off'}
                    onChange={(e) => {
                      const next = e.target.value;
                      setDraft(next);
                      updateCompletionFromInput(next, e.target.selectionStart ?? next.length);
                    }}
                    onKeyDown={(e) => {
                      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
                        e.preventDefault();
                        void handleSave();
                        return;
                      }
                      if (e.ctrlKey && e.code === 'Space') {
                        e.preventDefault();
                        updateCompletionFromInput(draft, e.currentTarget.selectionStart ?? draft.length, true);
                        return;
                      }
                      if (compOpen && completionItems.length > 0) {
                        if (e.key === 'ArrowDown') {
                          e.preventDefault();
                          setCompIndex((i) => (i + 1) % completionItems.length);
                          return;
                        }
                        if (e.key === 'ArrowUp') {
                          e.preventDefault();
                          setCompIndex((i) => (i - 1 + completionItems.length) % completionItems.length);
                          return;
                        }
                        if (e.key === 'Tab' || e.key === 'Enter') {
                          e.preventDefault();
                          applyCompletion(completionItems[compIndex] ?? completionItems[0]);
                          return;
                        }
                        if (e.key === 'Escape') {
                          e.preventDefault();
                          setCompOpen(false);
                          return;
                        }
                      }
                    }}
                    onBlur={() => {
                      window.setTimeout(() => setCompOpen(false), 120);
                    }}
                    spellCheck={false}
                    className={cn(
                      'absolute top-0 left-12 m-0 h-full w-[calc(100%-3rem)] resize-none overflow-hidden border-0 bg-transparent py-2 pl-1 pr-6 font-mono text-[12.5px] leading-[20px] text-transparent caret-foreground outline-none [tab-size:4] selection:bg-foreground/15 selection:text-transparent',
                      wordWrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre',
                    )}
                  />
                )}
              </div>
            )}
            {isEditing && compOpen && completionItems.length > 0 && (
              <div className="sticky bottom-2 z-20 ml-12 w-72 max-w-[calc(100%-3.5rem)] rounded-md border border-border bg-popover/95 p-1 shadow-lg backdrop-blur">
                {completionItems.map((item, idx) => (
                  <button
                    key={`${item.label}:${item.source}`}
                    type="button"
                    onMouseDown={(e) => {
                      e.preventDefault();
                      applyCompletion(item);
                    }}
                    className={cn(
                      'flex w-full cursor-pointer items-center gap-2 rounded px-2 py-1 text-left text-xs transition-colors',
                      idx === compIndex ? 'bg-accent text-foreground' : 'text-muted-foreground hover:bg-accent/50',
                    )}
                  >
                    <span
                      className={cn(
                        'shrink-0 rounded px-1 py-px font-mono text-[9px] font-medium uppercase',
                        item.kind === 'fn'
                          ? 'bg-sky-500/15 text-sky-400'
                          : item.kind === 'type'
                            ? 'bg-amber-500/15 text-amber-400'
                            : 'bg-emerald-500/15 text-emerald-400',
                      )}
                    >
                      {item.kind}
                    </span>
                    <span className="min-w-0 flex-1 truncate font-mono">
                      {item.label}
                      {item.kind === 'fn' ? '()' : ''}
                    </span>
                    <span className="shrink-0 truncate text-[10px] text-muted-foreground/70">{item.source}</span>
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>

        {/* Right: Integrated Search + Worktree File Tree */}
        <div
          aria-hidden={!treeOpen}
          className={cn(
            'hidden shrink-0 overflow-hidden border-l border-border bg-sidebar transition-[width,opacity] duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] md:block',
            treeOpen ? 'w-[260px] opacity-100' : 'pointer-events-none w-0 border-l-0 opacity-0',
          )}
        >
          <div className="flex h-full w-[260px] flex-col">
            <div className="flex h-10 shrink-0 items-center gap-1.5 border-b border-border px-2">
              <Button
                variant="ghost"
                size="icon-xs"
                title="Refresh files"
                onClick={() => setRefreshKey((k) => k + 1)}
              >
                <RefreshCw className="size-3.5" />
              </Button>
              <input
                ref={searchInputRef}
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder={
                  searchMode === 'symbols'
                    ? 'Search symbols'
                    : searchMode === 'text'
                      ? 'Search text'
                      : 'Search files'
                }
                className="min-w-0 flex-1 bg-transparent text-xs text-foreground outline-none placeholder:text-muted-foreground"
              />
              {searchQuery && (
                <Button variant="ghost" size="icon-xs" title="Clear search" onClick={() => setSearchQuery('')}>
                  <X className="size-3" />
                </Button>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-1 border-b border-border px-2 py-1">
              {(['files', 'text', 'symbols'] as const).map((mode) => (
                <button
                  key={mode}
                  type="button"
                  onClick={() => setSearchMode(mode)}
                  className={cn(
                    'flex-1 cursor-pointer rounded px-1.5 py-0.5 text-[10px] font-medium capitalize transition-colors',
                    searchMode === mode
                      ? 'bg-accent text-foreground'
                      : 'text-muted-foreground hover:bg-accent/40 hover:text-foreground',
                  )}
                >
                  {mode}
                </button>
              ))}
            </div>
            <WorktreeFileTree
              sessionId={session.id}
              selectedPath={path}
              onSelectFile={handleSelectFile}
              onSelectMatch={handleSelectMatch}
              searchQuery={searchQuery}
              searchMode={searchMode}
              hideHeader
              refreshKey={refreshKey}
            />
          </div>
        </div>
      </div>
    </div>
  );
}
