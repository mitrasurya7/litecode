import { useCallback, useEffect, useMemo, useState } from 'react';
import { Columns2, FileCode2, GitMerge, Loader2, RefreshCw, Rows3, Trash2 } from 'lucide-react';
import { api } from '../api';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input } from '../components/ui/input';
import { fileIconColor, getLang, highlightLine } from '../lib/highlight';
import { cn } from '../lib/utils';
import type { Session, SessionDiffResponse } from '../types/api';

interface DiffViewerProps {
  session: Session;
  defaultCleanup?: boolean;
  onMerged: (cleaned: boolean) => Promise<void>;
  onDiscarded: () => Promise<void>;
}

interface DiffLine {
  kind: 'hunk' | 'add' | 'del' | 'ctx';
  text: string;
  oldNo?: number;
  newNo?: number;
}

interface DiffFile {
  path: string;
  added: number;
  removed: number;
  lines: DiffLine[];
}

/** Splits a unified diff into files with old/new line numbers. */
export function parseUnifiedDiff(raw: string): DiffFile[] {
  const files: DiffFile[] = [];
  let file: DiffFile | null = null;
  let oldNo = 0;
  let newNo = 0;
  const trimmed = raw.endsWith('\n') ? raw.slice(0, -1) : raw;
  for (const line of trimmed.split('\n')) {
    if (line.startsWith('diff --git ')) {
      const m = / b\/(.+)$/.exec(line);
      file = { path: m?.[1] ?? line.slice(11), added: 0, removed: 0, lines: [] };
      files.push(file);
      continue;
    }
    if (!file) continue;
    if (line.startsWith('@@')) {
      const m = /@@ -(\d+)(?:,\d+)? \+(\d+)/.exec(line);
      oldNo = m ? Number(m[1]) : 0;
      newNo = m ? Number(m[2]) : 0;
      file.lines.push({ kind: 'hunk', text: line });
    } else if (file.lines.length === 0) {
      continue; // file header (index, ---, +++, mode lines)
    } else if (line.startsWith('+')) {
      file.added++;
      file.lines.push({ kind: 'add', text: line.slice(1), newNo: newNo++ });
    } else if (line.startsWith('-')) {
      file.removed++;
      file.lines.push({ kind: 'del', text: line.slice(1), oldNo: oldNo++ });
    } else if (!line.startsWith('\\')) {
      file.lines.push({ kind: 'ctx', text: line.slice(1), oldNo: oldNo++, newNo: newNo++ });
    }
  }
  return files;
}

const rowClass: Record<DiffLine['kind'], string> = {
  hunk: 'bg-info/5 text-info/80',
  add: 'bg-success/10',
  del: 'bg-destructive/10',
  ctx: '',
};

const fileId = (path: string) => `diff-${path.replace(/[^a-zA-Z0-9]/g, '-')}`;

interface SplitRow {
  left?: DiffLine;
  right?: DiffLine;
}

function toSplitRows(lines: DiffLine[]): SplitRow[] {
  const rows: SplitRow[] = [];
  let i = 0;
  while (i < lines.length) {
    const l = lines[i];
    if (l.kind === 'hunk') {
      rows.push({ left: l, right: l });
      i++;
      continue;
    }
    if (l.kind === 'ctx') {
      rows.push({ left: l, right: l });
      i++;
      continue;
    }
    const dels: DiffLine[] = [];
    const adds: DiffLine[] = [];
    while (i < lines.length && lines[i].kind === 'del') dels.push(lines[i++]);
    while (i < lines.length && lines[i].kind === 'add') adds.push(lines[i++]);
    const max = Math.max(dels.length, adds.length);
    for (let k = 0; k < max; k++) {
      rows.push({ left: dels[k], right: adds[k] });
    }
  }
  return rows;
}

export function DiffViewer({ session, defaultCleanup = true, onMerged, onDiscarded }: DiffViewerProps) {
  const [data, setData] = useState<SessionDiffResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<'merge' | 'discard' | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [message, setMessage] = useState('');
  const [cleanup, setCleanup] = useState(defaultCleanup);
  const [viewMode, setViewMode] = useState<'unified' | 'split'>('unified');
  const [confirmDiscard, setConfirmDiscard] = useState(false);

  const loadDiff = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setData(await api.getSessionDiff(session.id));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load diff');
    } finally {
      setLoading(false);
    }
  }, [session.id]);

  useEffect(() => {
    void loadDiff();
  }, [loadDiff]);

  async function handleMerge() {
    setBusy('merge');
    setError(null);
    try {
      await api.mergeSession(session.id, message.trim(), cleanup);
      await onMerged(cleanup);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to merge session');
    } finally {
      setBusy(null);
    }
  }

  async function handleDiscard() {
    setConfirmDiscard(false);
    setBusy('discard');
    setError(null);
    try {
      await api.deleteSession(session.id);
      await onDiscarded();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to discard session');
    } finally {
      setBusy(null);
    }
  }

  const files = useMemo(() => (data ? parseUnifiedDiff(data.diff) : []), [data]);
  const statusLines = data?.status
    ? data.status
        .split('\n')
        .map((l) => l.trimEnd())
        .filter(Boolean)
    : [];
  const untracked = statusLines.filter((l) => l.startsWith('??')).map((l) => l.slice(3));
  const totals = files.reduce((acc, f) => ({ a: acc.a + f.added, r: acc.r + f.removed }), { a: 0, r: 0 });

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <span>
            {statusLines.length} {statusLines.length === 1 ? 'file' : 'files'} changed
          </span>
          <span className="font-mono text-success">+{totals.a}</span>
          <span className="font-mono text-destructive">−{totals.r}</span>
        </div>
        <div className="ml-1 flex rounded-md border border-border p-0.5">
          <Button
            variant="ghost"
            size="icon-xs"
            title="Unified view"
            onClick={() => setViewMode('unified')}
            className={cn(viewMode === 'unified' && 'bg-accent text-foreground')}
          >
            <Rows3 className="size-3.5" />
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            title="Split view"
            onClick={() => setViewMode('split')}
            className={cn(viewMode === 'split' && 'bg-accent text-foreground')}
          >
            <Columns2 className="size-3.5" />
          </Button>
        </div>

        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Input
            value={message}
            onChange={(e) => setMessage(e.target.value)}
            placeholder="Commit message (optional)"
            className="h-7 w-56 text-xs"
          />
          <label className="flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground select-none">
            <input
              type="checkbox"
              checked={cleanup}
              onChange={(e) => setCleanup(e.target.checked)}
              className="size-3.5 accent-foreground"
            />
            Remove worktree
          </label>
          <Button variant="ghost" size="icon-sm" title="Refresh" onClick={() => void loadDiff()} disabled={loading || busy !== null}>
            <RefreshCw className={cn('size-3.5', loading && 'animate-spin')} />
          </Button>
          <Button variant="outline" size="sm" onClick={() => setConfirmDiscard(true)} disabled={busy !== null} className="hover:text-destructive">
            {busy === 'discard' ? <Loader2 className="size-3.5 animate-spin" /> : <Trash2 className="size-3.5" />}
            Discard
          </Button>
          <Button size="sm" onClick={() => void handleMerge()} disabled={busy !== null}>
            {busy === 'merge' ? <Loader2 className="size-3.5 animate-spin" /> : <GitMerge className="size-3.5" />}
            Merge
          </Button>
        </div>
      </div>

      {error && (
        <div className="border-b border-destructive/20 bg-destructive/10 px-4 py-2 text-xs text-destructive">{error}</div>
      )}

      <div className="flex min-h-0 flex-1">
        {/* File list */}
        {(files.length > 0 || untracked.length > 0) && (
          <nav className="hidden w-56 shrink-0 overflow-y-auto border-r border-border p-1.5 md:block">
            {files.map((f) => (
              <a
                key={f.path}
                href={`#${fileId(f.path)}`}
                title={f.path}
                className="flex h-7 items-center gap-2 rounded-md px-2 text-xs text-muted-foreground hover:bg-accent/60 hover:text-foreground"
              >
                <FileCode2 className={cn('size-3.5 shrink-0', fileIconColor(f.path))} />
                <span className="truncate">{f.path.split('/').pop()}</span>
                <span className="ml-auto shrink-0 font-mono text-[10px]">
                  <span className="text-success">+{f.added}</span> <span className="text-destructive">−{f.removed}</span>
                </span>
              </a>
            ))}
            {untracked.map((p) => (
              <div key={p} title={`${p} (untracked)`} className="flex h-7 items-center gap-2 px-2 text-xs text-muted-foreground">
                <FileCode2 className={cn('size-3.5 shrink-0', fileIconColor(p))} />
                <span className="truncate">{p.split('/').pop()}</span>
                <span className="ml-auto shrink-0 text-[10px] text-success">new</span>
              </div>
            ))}
          </nav>
        )}

        {/* Diff body */}
        <div className="min-h-0 flex-1 overflow-auto">
          {loading && !data ? (
            <p className="p-4 text-xs text-muted-foreground">Loading diff…</p>
          ) : files.length === 0 ? (
            <p className="p-4 text-xs text-muted-foreground">
              {untracked.length > 0
                ? 'Only untracked files changed. They will be staged and committed on merge.'
                : 'No uncommitted changes in this worktree.'}
            </p>
          ) : (
            <div className="space-y-3 p-3">
              {files.map((f) => {
                const lang = getLang(f.path);
                return (
                <section key={f.path} id={fileId(f.path)} className="overflow-hidden rounded-lg border border-border">
                  <header className="sticky top-0 z-10 flex h-8 items-center gap-2 border-b border-border bg-card px-3 text-xs">
                    <FileCode2 className={cn('size-3.5 shrink-0', fileIconColor(f.path))} />
                    <span className="truncate font-mono">{f.path}</span>
                    <span className="ml-auto shrink-0 font-mono text-[11px]">
                      <span className="text-success">+{f.added}</span>{' '}
                      <span className="text-destructive">−{f.removed}</span>
                    </span>
                  </header>
                  {viewMode === 'unified' ? (
                    <table className="w-full border-collapse font-mono text-xs leading-5">
                      <tbody>
                        {f.lines.map((l, i) => (
                          <tr key={i} className={rowClass[l.kind]}>
                            <td className="w-10 select-none px-2 text-right text-[10px] text-muted-foreground/60">{l.oldNo ?? ''}</td>
                            <td className="w-10 select-none border-r border-border px-2 text-right text-[10px] text-muted-foreground/60">
                              {l.newNo ?? ''}
                            </td>
                            <td
                              className={cn(
                                'w-4 select-none pl-2',
                                l.kind === 'add'
                                  ? 'text-success'
                                  : l.kind === 'del'
                                    ? 'text-destructive'
                                    : 'text-muted-foreground',
                              )}
                            >
                              {l.kind === 'add' ? '+' : l.kind === 'del' ? '−' : ''}
                            </td>
                            <td className="whitespace-pre pr-3">
                              {l.text ? (l.kind === 'hunk' ? l.text : highlightLine(l.text, lang)) : ' '}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  ) : (
                    <table className="w-full table-fixed border-collapse font-mono text-xs leading-5">
                      <tbody>
                        {toSplitRows(f.lines).map((row, i) => {
                          if (row.left?.kind === 'hunk') {
                            return (
                              <tr key={i} className={rowClass.hunk}>
                                <td colSpan={4} className="px-3 py-0.5 text-[11px]">
                                  {row.left.text}
                                </td>
                              </tr>
                            );
                          }
                          return (
                            <tr key={i}>
                              <td className={cn('w-10 select-none px-2 text-right text-[10px] text-muted-foreground/60', row.left && rowClass[row.left.kind])}>
                                {row.left?.oldNo ?? ''}
                              </td>
                              <td className={cn('overflow-hidden whitespace-pre border-r border-border px-2', row.left ? rowClass[row.left.kind] : 'bg-muted/20')}>
                                {row.left?.text ? highlightLine(row.left.text, lang) : ' '}
                              </td>
                              <td className={cn('w-10 select-none px-2 text-right text-[10px] text-muted-foreground/60', row.right && rowClass[row.right.kind])}>
                                {row.right?.newNo ?? ''}
                              </td>
                              <td className={cn('overflow-hidden whitespace-pre px-2', row.right ? rowClass[row.right.kind] : 'bg-muted/20')}>
                                {row.right?.text ? highlightLine(row.right.text, lang) : ' '}
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  )}
                </section>
                );
              })}
            </div>
          )}
        </div>
      </div>
      {confirmDiscard && (
        <Dialog
          title="Discard thread?"
          description="Its worktree and branch will be permanently deleted."
          onClose={() => setConfirmDiscard(false)}
          className="max-w-sm"
        >
          <div className="flex justify-end gap-2 p-5 pt-4">
            <Button variant="outline" size="sm" onClick={() => setConfirmDiscard(false)}>
              Cancel
            </Button>
            <Button variant="destructive" size="sm" onClick={() => void handleDiscard()}>
              Discard
            </Button>
          </div>
        </Dialog>
      )}
    </div>
  );
}
