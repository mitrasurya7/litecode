import { useCallback, useEffect, useState } from 'react';
import { ChevronRight, FileCode2, Folder, FolderOpen, Image as ImageIcon, Loader2, RefreshCw } from 'lucide-react';
import { api } from '../api';
import { Button } from '../components/ui/button';
import { fileIconColor, isImageFile } from '../lib/highlight';
import { cn } from '../lib/utils';
import type { FileEntry } from '../types/api';

interface WorktreeFileTreeProps {
  sessionId: string;
  selectedPath: string | null;
  onSelectFile: (path: string) => void;
  /** Optional external filter query; when non-empty, renders flat search results. */
  searchQuery?: string;
  /** Hides the built-in header row when embedded in a parent with its own toolbar. */
  hideHeader?: boolean;
  /** Increment to force a tree refresh from a parent toolbar. */
  refreshKey?: number;
}

export function WorktreeFileTree({
  sessionId,
  selectedPath,
  onSelectFile,
  searchQuery = '',
  hideHeader = false,
  refreshKey = 0,
}: WorktreeFileTreeProps) {
  const [cache, setCache] = useState<Record<string, FileEntry[]>>({});
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [loading, setLoading] = useState<Set<string>>(new Set());
  const [searchResults, setSearchResults] = useState<FileEntry[] | null>(null);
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
      setSearching(false);
      return;
    }
    let cancelled = false;
    setSearching(true);
    const t = window.setTimeout(() => {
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
    }, 100);
    return () => {
      cancelled = true;
      window.clearTimeout(t);
    };
  }, [sessionId, searchQuery]);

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
                ) : isOpen ? (
                  <FolderOpen className="size-3.5 shrink-0" />
                ) : (
                  <Folder className="size-3.5 shrink-0" />
                )}
              </>
            ) : isImageFile(entry.name) ? (
              <ImageIcon className={cn('ml-4 size-3.5 shrink-0 opacity-90', fileIconColor(entry.name))} />
            ) : (
              <FileCode2 className={cn('ml-4 size-3.5 shrink-0 opacity-90', fileIconColor(entry.name))} />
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
        {searchResults !== null ? (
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
                  {isImageFile(entry.name) ? (
                    <ImageIcon className={cn('size-3.5 shrink-0', fileIconColor(entry.name))} />
                  ) : (
                    <FileCode2 className={cn('size-3.5 shrink-0', fileIconColor(entry.name))} />
                  )}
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
