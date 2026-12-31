import { useCallback, useEffect, useState } from 'react';
import { ChevronRight, Loader2, RefreshCw } from 'lucide-react';
import { api } from '../api';
import { FileIcon, FolderIcon } from '../components/FileIcon';
import { Button } from '../components/ui/button';
import { cn } from '../lib/utils';
import type { FileEntry, FileSearchMatch, FileSearchMode } from '../types/api';

interface WorktreeFileTreeProps {
  sessionId: string;
  selectedPath: string | null;
  onSelectFile: (path: string) => void;
  /** Optional callback when a content/symbol match is clicked. */
  onSelectMatch?: (path: string, line: number) => void;
  /** Optional external filter query; when non-empty, renders flat search results. */
  searchQuery?: string;
  /** Search mode when searchQuery is non-empty. */
  searchMode?: FileSearchMode;
  /** Hides the built-in header row when embedded in a parent with its own toolbar. */
  hideHeader?: boolean;
  /** Increment to force a tree refresh from a parent toolbar. */
  refreshKey?: number;
}

export function WorktreeFileTree({
  sessionId,
  selectedPath,
  onSelectFile,
  onSelectMatch,
  searchQuery = '',
  searchMode = 'files',
  hideHeader = false,
  refreshKey = 0,
}: WorktreeFileTreeProps) {
  const [cache, setCache] = useState<Record<string, FileEntry[]>>({});
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [loading, setLoading] = useState<Set<string>>(new Set());
  const [searchResults, setSearchResults] = useState<FileEntry[] | null>(null);
  const [grepResults, setGrepResults] = useState<FileSearchMatch[] | null>(null);
  const [searching, setSearching] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadDir = useCallback(
    async (dirPath: string) => {
      setLoading((prev) => new Set(prev).add(dirPath));
      setError(null);
      try {
        const res = await api.listSessionFiles(sessionId, dirPath);
        setCache((prev) => ({ ...prev, [dirPath]: res.entries }));
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to list files');
      } finally {
        setLoading((prev) => {
          const next = new Set(prev);
          next.delete(dirPath);
          return next;
        });
      }
    },
    [sessionId],
  );

  useEffect(() => {
    setCache({});
    setExpanded(new Set());
    void loadDir('');
  }, [loadDir, refreshKey]);

  useEffect(() => {
    const q = searchQuery.trim();
    if (!q) {
      setSearchResults(null);
      setGrepResults(null);
      setSearching(false);
      return;
    }
    let cancelled = false;
    setSearching(true);
    const t = window.setTimeout(() => {
      if (searchMode === 'files') {
        setGrepResults(null);
        void api
          .searchSessionFiles(sessionId, q)
          .then((res) => {
            if (!cancelled) setSearchResults(res.entries ?? []);
          })
          .catch(() => {
            if (!cancelled) setSearchResults([]);
          })
          .finally(() => {
            if (!cancelled) setSearching(false);
          });
      } else {
        setSearchResults(null);
        void api
          .grepSessionFiles(sessionId, q, searchMode)
          .then((res) => {
            if (!cancelled) setGrepResults(res.matches ?? []);
          })
          .catch(() => {
            if (!cancelled) setGrepResults([]);
          })
          .finally(() => {
            if (!cancelled) setSearching(false);
          });
      }
    }, searchMode === 'files' ? 100 : 180);
    return () => {
      cancelled = true;
      window.clearTimeout(t);
    };
  }, [sessionId, searchQuery, searchMode]);

  function toggleDir(path: string) {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(path)) {
        next.delete(path);
      } else {
        next.add(path);
        if (!cache[path]) void loadDir(path);
      }
      return next;
    });
  }

  function renderEntries(dirPath: string, depth: number) {
    const entries = cache[dirPath];
    if (!entries) return null;
    if (entries.length === 0 && depth === 0) {
      return <p className="px-2 py-4 text-center text-[11px] text-muted-foreground">Empty worktree.</p>;
    }
    return entries.map((entry) => {
      const isOpen = entry.is_dir && expanded.has(entry.path);
      const isLoading = loading.has(entry.path);
      const active = !entry.is_dir && selectedPath === entry.path;

      return (
        <div key={entry.path}>
          <button
            type="button"
            title={entry.path}
            onClick={() => (entry.is_dir ? toggleDir(entry.path) : onSelectFile(entry.path))}
            style={{ paddingLeft: `${8 + depth * 12}px` }}
            className={cn(
              'flex h-7 w-full cursor-pointer items-center gap-1.5 rounded-md pr-2 text-left text-xs transition-colors',
              active
                ? 'bg-accent text-foreground font-medium'
                : 'text-muted-foreground hover:bg-accent/50 hover:text-foreground',
            )}
          >
            {entry.is_dir ? (
              <>
                <ChevronRight
                  className={cn('size-3 shrink-0 transition-transform', isOpen && 'rotate-90')}
                />
                {isLoading ? (
                  <Loader2 className="size-3.5 shrink-0 animate-spin" />
                ) : (
                  <FolderIcon name={entry.name} open={isOpen} />
                )}
              </>
            ) : (
              <FileIcon name={entry.name} className="ml-4" />
            )}
            <span className="truncate">{entry.name}</span>
          </button>

          {entry.is_dir && isOpen && renderEntries(entry.path, depth + 1)}
        </div>
      );
    });
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {!hideHeader && (
        <div className="flex h-8 shrink-0 items-center justify-between border-b border-border px-3 text-[11px] text-muted-foreground">
          <span>Worktree files</span>
          <Button
            variant="ghost"
            size="icon-xs"
            title="Refresh files"
            onClick={() => {
              setCache({});
              setExpanded(new Set());
              void loadDir('');
            }}
          >
            <RefreshCw className={cn('size-3', loading.has('') && 'animate-spin')} />
          </Button>
        </div>
      )}

      {error && (
        <p className="m-2 rounded-md border border-destructive/20 bg-destructive/10 px-2 py-1.5 text-[11px] text-destructive">
          {error}
        </p>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {grepResults !== null ? (
          searching && grepResults.length === 0 ? (
            <div className="flex items-center gap-2 px-2 py-4 text-xs text-muted-foreground">
              <Loader2 className="size-3.5 animate-spin" />
              Searching…
            </div>
          ) : grepResults.length === 0 ? (
            <p className="px-2 py-4 text-center text-[11px] text-muted-foreground">
              {searchMode === 'symbols' ? 'No matching symbols.' : 'No matching lines.'}
            </p>
          ) : (
            <div className="space-y-0.5">
              {grepResults.map((match, idx) => {
                const fileName = match.path.split('/').pop() || match.path;
                const active = selectedPath === match.path;
                return (
                  <button
                    key={`${match.path}:${match.line}:${idx}`}
                    type="button"
                    title={`${match.path}:${match.line}\n${match.snippet}`}
                    onClick={() => (onSelectMatch ? onSelectMatch(match.path, match.line) : onSelectFile(match.path))}
                    className={cn(
                      'flex w-full cursor-pointer flex-col gap-0.5 rounded-md px-2 py-1.5 text-left transition-colors',
                      active
                        ? 'bg-accent/80 text-foreground'
                        : 'text-muted-foreground hover:bg-accent/50 hover:text-foreground',
                    )}
                  >
                    <div className="flex items-center gap-1.5">
                      {searchMode === 'symbols' && match.kind ? (
                        <span
                          className={cn(
                            'shrink-0 rounded px-1 py-px font-mono text-[9px] font-medium uppercase',
                            match.kind === 'fn'
                              ? 'bg-sky-500/15 text-sky-400'
                              : match.kind === 'type'
                                ? 'bg-amber-500/15 text-amber-400'
                                : 'bg-emerald-500/15 text-emerald-400',
                          )}
                        >
                          {match.kind}
                        </span>
                      ) : (
                        <FileIcon name={fileName} className="size-3 shrink-0" />
                      )}
                      <span className="min-w-0 flex-1 truncate text-xs font-medium text-foreground/90">
                        {searchMode === 'symbols' && match.symbol ? match.symbol : fileName}
                      </span>
                      <span className="shrink-0 font-mono text-[10px] tabular-nums text-muted-foreground/70">
                        :{match.line}
                      </span>
                    </div>
                    <div className="truncate pl-0.5 font-mono text-[10px] text-muted-foreground/80">
                      {searchMode === 'symbols' ? match.path : match.snippet}
                    </div>
                  </button>
                );
              })}
            </div>
          )
        ) : searchResults !== null ? (
          searching && searchResults.length === 0 ? (
            <div className="flex items-center gap-2 px-2 py-4 text-xs text-muted-foreground">
              <Loader2 className="size-3.5 animate-spin" />
              Searching…
            </div>
          ) : searchResults.length === 0 ? (
            <p className="px-2 py-4 text-center text-[11px] text-muted-foreground">No matching files.</p>
          ) : (
            searchResults.map((entry) => {
              const active = selectedPath === entry.path;
              return (
                <button
                  key={entry.path}
                  type="button"
                  title={entry.path}
                  onClick={() => onSelectFile(entry.path)}
                  className={cn(
                    'flex h-7 w-full cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-xs transition-colors',
                    active
                      ? 'bg-accent text-foreground font-medium'
                      : 'text-muted-foreground hover:bg-accent/50 hover:text-foreground',
                  )}
                >
                  <FileIcon name={entry.name} />
                  <span className="truncate">{entry.path}</span>
                </button>
              );
            })
          )
        ) : loading.has('') && !cache[''] ? (
          <div className="flex items-center gap-2 px-2 py-4 text-xs text-muted-foreground">
            <Loader2 className="size-3.5 animate-spin" />
            Loading…
          </div>
        ) : (
          renderEntries('', 0)
        )}
      </div>
    </div>
  );
}
