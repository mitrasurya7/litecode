import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  ChevronRight,
  Code2,
  Copy,
  Download,
  Eye,
  FileCode2,
  Image as ImageIcon,
  Loader2,
  Maximize2,
  Minimize2,
  PanelRight,
  Plus,
  RefreshCw,
  WrapText,
  X,
} from 'lucide-react';
import { api } from '../api';
import { MarkdownMessage } from '../components/MarkdownMessage';
import { OpenInIDEMenu } from '../components/OpenInIDEMenu';
import { Button } from '../components/ui/button';
import { fileIconColor, getLang, highlightLine, isImageFile } from '../lib/highlight';
import { cn } from '../lib/utils';
import type { Session, SessionFileResponse } from '../types/api';
import { WorktreeFileTree } from './WorktreeFileTree';

interface FileViewerProps {
  session: Session;
  workspaceName?: string;
  path: string;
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

export function FileViewer({
  session,
  workspaceName,
  path,
  expanded = false,
  onToggleExpand,
  onSelectPath,
  onClose,
  onError,
}: FileViewerProps) {
  const [openTabs, setOpenTabs] = useState<string[]>([path]);
  const [treeOpen, setTreeOpen] = useState(true);
  const [searchQuery, setSearchQuery] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);
  const [wordWrap, setWordWrap] = useState(false);
  const [mdPreview, setMdPreview] = useState(false);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  const isImage = isImageFile(path);
  const lang = getLang(path);
  const isMarkdown = lang === 'md' || lang === 'mdx';

  const [data, setData] = useState<SessionFileResponse | null>(null);
  const [loading, setLoading] = useState(!isImage);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [imgVersion, setImgVersion] = useState(0);
  const [imgDims, setImgDims] = useState<{ w: number; h: number } | null>(null);
  const [imgZoom, setImgZoom] = useState<'fit' | 'actual'>('fit');

  useEffect(() => {
    setOpenTabs((prev) => (prev.includes(path) ? prev : [...prev, path]));
  }, [path]);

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
    setImgDims(null);
    setImgZoom('fit');
    setError(null);
    if (!isMarkdown) setMdPreview(false);
    if (!isImage) void load();
  }, [load, isImage, isMarkdown]);

  // Track fenced code blocks inside Markdown files so bash/ts/go/text blocks highlight properly.
  const renderedLines = useMemo(() => {
    if (!data || data.binary) return [];
    const rawLines = data.content.replace(/\n$/, '').split('\n');
    let fenceLang: string | null = null;
    return rawLines.map((line) => {
      if (isMarkdown) {
        const fence = /^\s*```([\w-]*)/.exec(line);
        if (fence) {
          if (fenceLang === null) {
            fenceLang = (fence[1] || 'text').toLowerCase();
          } else {
            fenceLang = null;
          }
          return <span className="text-neutral-500">{line}</span>;
        }
        if (fenceLang !== null) {
          return highlightLine(line, fenceLang);
        }
      }
      return line ? highlightLine(line, lang) : ' ';
    });
  }, [data, isMarkdown, lang]);

  function closeTab(tabPath: string) {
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
    <div className="flex min-h-0 flex-1 flex-col bg-background">
      {/* Top Tab Bar */}
      <div className="flex h-10 shrink-0 items-center justify-between gap-2 border-b border-border px-2">
        <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
          {openTabs.map((tabPath) => {
            const active = tabPath === path;
            const name = tabPath.split('/').pop() || tabPath;
            const tabImg = isImageFile(tabPath);
            return (
              <div
                key={tabPath}
                className={cn(
                  'group flex h-7 shrink-0 items-center gap-1.5 rounded-md pl-2 pr-1 text-xs transition-colors',
                  active
                    ? 'bg-accent text-foreground font-medium'
                    : 'text-muted-foreground hover:bg-accent/50 hover:text-foreground',
                )}
              >
                <button
                  type="button"
                  onClick={() => onSelectPath(tabPath)}
                  className="flex cursor-pointer items-center gap-1.5"
                >
                  {tabImg ? (
                    <ImageIcon className={cn('size-3.5 shrink-0', fileIconColor(name))} />
                  ) : (
                    <FileCode2 className={cn('size-3.5 shrink-0', fileIconColor(name))} />
                  )}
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
          <Button variant="ghost" size="icon-sm" title="Close file viewer" onClick={onClose}>
            <X className="size-4" />
          </Button>
        </div>
      </div>

      {/* Main Split Body */}
      <div className="flex min-h-0 flex-1">
        {/* Left: Breadcrumb + Toolbar + Code/Preview */}
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex h-10 shrink-0 items-center justify-between gap-2 border-b border-border px-3 text-xs">
            <div className="flex min-w-0 items-center gap-1 text-muted-foreground">
              <span className="shrink-0 truncate">{workspaceName || 'Worktree'}</span>
              {segments.map((seg, idx) => (
                <span key={idx} className="flex min-w-0 items-center gap-1">
                  <ChevronRight className="size-3 shrink-0 opacity-50" />
                  <span className={cn('truncate', idx === segments.length - 1 && 'font-medium text-foreground')}>
                    {seg}
                  </span>
                </span>
              ))}
              {isImage && imgDims && (
                <span className="ml-2 shrink-0 font-mono text-[11px] text-muted-foreground/80">
                  {imgDims.w}×{imgDims.h}
                </span>
              )}
              {!isImage && data && (
                <span className="ml-2 shrink-0 font-mono text-[11px] text-muted-foreground/80">
                  {formatBytes(data.size)}
                </span>
              )}
            </div>

            <div className="flex shrink-0 items-center gap-1">
              <OpenInIDEMenu path={fullAbsPath} onError={onError} />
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
                onClick={() => void load()}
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

          <div className="min-h-0 flex-1 overflow-auto">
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
            ) : mdPreview && data ? (
              <div className="mx-auto max-w-3xl px-8 py-6">
                <MarkdownMessage
                  text={data.content}
                  basePaths={[session.worktree_path]}
                  onOpenFile={onSelectPath}
                />
              </div>
            ) : data && data.content === '' ? (
              <p className="p-4 text-xs text-muted-foreground">Empty file.</p>
            ) : (
              <table className="w-full border-collapse py-2 font-mono text-[12.5px] leading-[1.6]">
                <tbody>
                  {renderedLines.map((node, i) => (
                    <tr key={i} className="hover:bg-accent/25">
                      <td className="w-12 select-none px-3 text-right text-[11px] tabular-nums text-muted-foreground/45">
                        {i + 1}
                      </td>
                      <td className={cn('pr-6 pl-1 text-foreground/90', wordWrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre')}>
                        {node}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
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
                placeholder="Search files"
                className="min-w-0 flex-1 bg-transparent text-xs text-foreground outline-none placeholder:text-muted-foreground"
              />
              {searchQuery && (
                <Button variant="ghost" size="icon-xs" title="Clear search" onClick={() => setSearchQuery('')}>
                  <X className="size-3" />
                </Button>
              )}
            </div>
            <WorktreeFileTree
              sessionId={session.id}
              selectedPath={path}
              onSelectFile={onSelectPath}
              searchQuery={searchQuery}
              hideHeader
              refreshKey={refreshKey}
            />
          </div>
        </div>
      </div>
    </div>
  );
}
