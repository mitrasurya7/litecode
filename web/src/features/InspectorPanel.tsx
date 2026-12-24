import { useEffect, useMemo, useState, type FormEvent, type ReactNode } from 'react';
import { FileDiff, Folder, FolderPlus, History, ListTree, Loader2, Trash2 } from 'lucide-react';
import { api } from '../api';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Input } from '../components/ui/input';
import { cn } from '../lib/utils';
import { WorktreeFileTree } from './WorktreeFileTree';
import type { ACPEvent, Session, SessionStatus, Workspace } from '../types/api';

interface InspectorPanelProps {
  workspaces: Workspace[];
  selectedWorkspace: Workspace | null;
  selectedSession: Session | null;
  selectedFilePath: string | null;
  refreshTick?: number;
  showManualAdd: boolean;
  pickingFolder: boolean;
  repoError: string | null;
  onToggleManualAdd: (open: boolean) => void;
  onPickFolder: () => Promise<void>;
  onSelectWorkspace: (id: string) => void;
  onCreateWorkspace: (name: string, repoPath: string) => Promise<void>;
  onDeleteWorkspace: (id: string) => Promise<void>;
  onReviewDiff: () => void;
  onOpenFile: (path: string) => void;
}

type Tab = 'overview' | 'files' | 'checkpoints';

const statusVariant: Record<SessionStatus, 'info' | 'outline' | 'success' | 'destructive'> = {
  running: 'info',
  idle: 'outline',
  completed: 'success',
  error: 'destructive',
};

export function InspectorPanel({
  workspaces,
  selectedWorkspace,
  selectedSession,
  selectedFilePath,
  refreshTick = 0,
  showManualAdd,
  pickingFolder,
  repoError,
  onToggleManualAdd,
  onPickFolder,
  onSelectWorkspace,
  onCreateWorkspace,
  onDeleteWorkspace,
  onReviewDiff,
  onOpenFile,
}: InspectorPanelProps) {
  const [tab, setTab] = useState<Tab>('overview');
  const [name, setName] = useState('');
  const [repoPath, setRepoPath] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [events, setEvents] = useState<ACPEvent[]>([]);

  useEffect(() => {
    if (!selectedSession) {
      setEvents([]);
      return;
    }
    let cancelled = false;
    const load = () => {
      void api
        .getSessionEvents(selectedSession.id)
        .then((list) => {
          if (!cancelled) setEvents(list);
        })
        .catch(() => {
          if (!cancelled) setEvents([]);
        });
    };
    load();
    if (selectedSession.status !== 'running') {
      return () => {
        cancelled = true;
      };
    }
    // Keep context window & checkpoints updated live during active turns without re-rendering App.
    const timer = window.setInterval(load, 3000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [selectedSession?.id, selectedSession?.status, refreshTick]);

  const usage = useMemo(() => {
    let chars = 0;
    let tools = 0;
    let turns = 0;
    for (const ev of events) {
      if (ev.text) chars += ev.text.length;
      if (ev.title) chars += ev.title.length;
      if (ev.type === 'tool_call') tools++;
      if (ev.type === 'user') turns++;
    }
    const tokens = Math.round(chars / 4);
    const limit = 128000;
    const pct = Math.min(100, (tokens / limit) * 100);
    return { tokens, limit, pct, tools, turns };
  }, [events]);

  const checkpoints = useMemo(() => {
    const out: { turn: number; prompt: string; tools: number }[] = [];
    for (const ev of events) {
      if (ev.type === 'user' && ev.text?.trim()) {
        out.push({ turn: out.length + 1, prompt: ev.text.trim(), tools: 0 });
      } else if (ev.type === 'tool_call' && out.length > 0) {
        out[out.length - 1].tools++;
      }
    }
    return out;
  }, [events]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!repoPath.trim()) return;
    setSubmitting(true);
    setError(null);
    try {
      await onCreateWorkspace(name.trim(), repoPath.trim());
      setName('');
      setRepoPath('');
      onToggleManualAdd(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to register repository');
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <aside className="flex h-full w-[296px] shrink-0 flex-col border-l border-border bg-sidebar">
      {/* Tabs */}
      <div className="flex h-11 shrink-0 items-center gap-0.5 border-b border-border px-2">
        <TabButton active={tab === 'overview'} onClick={() => setTab('overview')}>
          Overview
        </TabButton>
        <TabButton active={tab === 'files'} onClick={() => setTab('files')}>
          Files
        </TabButton>
        <TabButton active={tab === 'checkpoints'} onClick={() => setTab('checkpoints')}>
          Checkpoints
        </TabButton>
      </div>

      {tab === 'files' &&
        (selectedSession ? (
          <WorktreeFileTree
            sessionId={selectedSession.id}
            selectedPath={selectedFilePath}
            onSelectFile={onOpenFile}
          />
        ) : (
          <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
            <div className="flex size-10 items-center justify-center rounded-lg border border-border text-muted-foreground">
              <ListTree className="size-5" />
            </div>
            <p className="text-xs text-muted-foreground">
              Select or start a thread to browse its worktree files.
            </p>
          </div>
        ))}
      {tab === 'checkpoints' && (
        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto p-3 text-xs">
          {!selectedSession ? (
            <p className="py-8 text-center text-muted-foreground">Select a thread to inspect turns.</p>
          ) : checkpoints.length === 0 ? (
            <p className="py-8 text-center text-muted-foreground">No turns recorded yet.</p>
          ) : (
            <ul className="space-y-1.5">
              {checkpoints.map((cp) => (
                <li key={cp.turn} className="rounded-md border border-border bg-card/60 px-2.5 py-2">
                  <div className="flex items-center justify-between text-[11px] text-muted-foreground">
                    <span className="inline-flex items-center gap-1 font-medium text-foreground">
                      <History className="size-3" />
                      Turn {cp.turn}
                    </span>
                    <span>
                      {cp.tools} {cp.tools === 1 ? 'tool' : 'tools'}
                    </span>
                  </div>
                  <p className="mt-1 line-clamp-2 text-[11.5px] text-muted-foreground">{cp.prompt}</p>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {tab === 'overview' && (
        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-3 text-xs">
          {/* Thread */}
          <section>
            <SectionTitle>{selectedSession ? 'Thread' : 'Repository'}</SectionTitle>
            {selectedSession ? (
              <div className="space-y-3">
                <dl className="space-y-2">
                  <Row label="Status">
                    <Badge variant={statusVariant[selectedSession.status]} className="capitalize">
                      {selectedSession.status}
                    </Badge>
                  </Row>
                  <Row label="Branch" mono>{selectedSession.branch_name}</Row>
                  <Row label="Worktree" mono>{selectedSession.worktree_path}</Row>
                  <Row label="Agent" mono>{selectedSession.agent_command}</Row>
                </dl>
                <Button variant="outline" size="sm" className="w-full" onClick={onReviewDiff}>
                  <FileDiff className="size-3.5" />
                  Review diff &amp; merge
                </Button>
              </div>
            ) : (
              <p className="truncate font-mono text-[11px] text-muted-foreground" title={selectedWorkspace?.repo_path}>
                {selectedWorkspace?.repo_path ?? 'No repository selected'}
              </p>
            )}
          </section>

          {/* Usage */}
          <section>
            <SectionTitle>
              Usage
              <span className="font-mono text-[10px] text-muted-foreground/80">est.</span>
            </SectionTitle>
            <div className="space-y-1.5">
              <div className="flex justify-between text-muted-foreground">
                <span>Context window</span>
                <span className="font-mono">
                  {usage.tokens.toLocaleString()} / 128k
                </span>
              </div>
              <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                <div
                  className="h-full bg-foreground/70 transition-[width] duration-300"
                  style={{ width: `${usage.pct}%` }}
                />
              </div>
              {selectedSession && (
                <div className="flex justify-between pt-0.5 text-[11px] text-muted-foreground">
                  <span>{usage.turns} turns</span>
                  <span>{usage.tools} tool calls</span>
                </div>
              )}
            </div>
          </section>

          {/* Repositories */}
          <section className="flex min-h-0 flex-col">
            <SectionTitle>
              Repositories
              <Button
                variant="ghost"
                size="icon-xs"
                title="Add repository"
                disabled={pickingFolder}
                onClick={() => void onPickFolder()}
              >
                {pickingFolder ? <Loader2 className="size-3.5 animate-spin" /> : <FolderPlus className="size-3.5" />}
              </Button>
            </SectionTitle>

            {(repoError || error) && (
              <p className="mb-2 rounded-md border border-destructive/20 bg-destructive/10 px-2 py-1.5 text-[11px] text-destructive">
                {error || repoError}
              </p>
            )}

            {showManualAdd && (
              <form onSubmit={handleSubmit} className="mb-3 space-y-1.5">
                <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Name (optional)" className="h-7 text-xs" />
                <Input
                  required
                  value={repoPath}
                  onChange={(e) => setRepoPath(e.target.value)}
                  placeholder="/path/to/git/repo"
                  className="h-7 font-mono text-[11px]"
                />
                <div className="flex gap-1.5">
                  <Button type="submit" size="xs" disabled={submitting} className="flex-1">
                    {submitting ? 'Adding…' : 'Register'}
                  </Button>
                  <Button variant="outline" size="xs" onClick={() => onToggleManualAdd(false)}>
                    Cancel
                  </Button>
                </div>
              </form>
            )}

            {workspaces.length === 0 ? (
              <p className="text-[11px] text-muted-foreground">Add a local Git repository to start threads.</p>
            ) : (
              <ul className="space-y-px">
                {workspaces.map((ws) => {
                  const active = ws.id === selectedWorkspace?.id;
                  return (
                    <li
                      key={ws.id}
                      className={cn(
                        'group flex h-7 items-center gap-1 rounded-md pl-2 pr-1',
                        active ? 'bg-sidebar-accent text-foreground' : 'text-muted-foreground hover:bg-sidebar-accent/60',
                      )}
                    >
                      <button
                        type="button"
                        onClick={() => onSelectWorkspace(ws.id)}
                        title={ws.repo_path}
                        className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
                      >
                        <Folder className="size-3.5 shrink-0" />
                        <span className="truncate">{ws.name}</span>
                      </button>
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title="Remove repository"
                        onClick={() => void onDeleteWorkspace(ws.id)}
                        className="opacity-0 group-hover:opacity-100 hover:text-destructive"
                      >
                        <Trash2 className="size-3" />
                      </Button>
                    </li>
                  );
                })}
              </ul>
            )}

            <button
              type="button"
              onClick={() => {
                onToggleManualAdd(!showManualAdd);
                setError(null);
              }}
              className="mt-2 cursor-pointer self-start text-[11px] text-muted-foreground hover:text-foreground"
            >
              {showManualAdd ? 'Hide manual path input' : 'Enter path manually…'}
            </button>
          </section>
        </div>
      )}
    </aside>
  );
}

function TabButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        'inline-flex h-7 cursor-pointer items-center gap-1 rounded-md px-1.5 text-xs font-medium whitespace-nowrap transition-colors',
        active ? 'bg-sidebar-accent text-foreground' : 'text-muted-foreground hover:text-foreground',
      )}
    >
      {children}
    </button>
  );
}

function SectionTitle({ children }: { children: ReactNode }) {
  return (
    <h3 className="mb-2 flex h-6 items-center justify-between text-[11px] font-medium text-muted-foreground">
      {children}
    </h3>
  );
}

function Row({ label, mono, children }: { label: string; mono?: boolean; children: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-3">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className={cn('min-w-0 truncate text-right text-foreground', mono && 'font-mono text-[11px]')} title={typeof children === 'string' ? children : undefined}>
        {children}
      </dd>
    </div>
  );
}
