import { useCallback, useEffect, useMemo, useState, type FormEvent, type ReactNode } from 'react';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpLeft,
  FileDiff,
  Folder,
  FolderGit2,
  FolderPlus,
  GitBranch,
  GitFork,
  ListTree,
  Loader2,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
} from 'lucide-react';
import { api } from '../api';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Input } from '../components/ui/input';
import { cn } from '../lib/utils';
import { WorktreeFileTree } from './WorktreeFileTree';
import {
  isResearchWorkspace,
  type ACPEvent,
  type Session,
  type SessionStatus,
  type Workspace,
  type WorkspaceRepoInfo,
} from '../types/api';

interface InspectorPanelProps {
  workspaces: Workspace[];
  sessions: Session[];
  workingSessionIds?: Record<string, boolean>;
  selectedWorkspace: Workspace | null;
  isResearch?: boolean;
  selectedSession: Session | null;
  selectedFilePath: string | null;
  refreshTick?: number;
  showManualAdd: boolean;
  pickingFolder: boolean;
  repoError: string | null;
  onToggleManualAdd: (open: boolean) => void;
  onPickFolder: () => Promise<void>;
  onSelectWorkspace: (id: string) => void;
  onSelectSession: (session: Session) => void;
  onSpawnSubagent: (parentSession: Session) => void;
  onDeleteSession: (id: string) => Promise<void>;
  onCreateWorkspace: (name: string, repoPath: string) => Promise<void>;
  onDeleteWorkspace: (id: string) => Promise<void>;
  onReviewDiff: () => void;
  onOpenFile: (path: string) => void;
  onJumpToTurn?: (turn: number) => void;
}

type Tab = 'overview' | 'files' | 'repos';

const statusVariant: Record<SessionStatus, 'info' | 'outline' | 'success' | 'destructive'> = {
  running: 'info',
  idle: 'outline',
  completed: 'success',
  error: 'destructive',
};

export function InspectorPanel({
  workspaces,
  sessions,
  workingSessionIds = {},
  selectedWorkspace,
  isResearch = false,
  selectedSession,
  selectedFilePath,
  refreshTick = 0,
  showManualAdd,
  pickingFolder,
  repoError,
  onToggleManualAdd,
  onPickFolder,
  onSelectWorkspace,
  onSelectSession,
  onSpawnSubagent,
  onDeleteSession,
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
  const [diffInfo, setDiffInfo] = useState<{ status: string; diff: string } | null>(null);
  const [repos, setRepos] = useState<WorkspaceRepoInfo[]>([]);
  const [reposLoading, setReposLoading] = useState(false);
  const [reposError, setReposError] = useState<string | null>(null);
  const [reposReloadKey, setReposReloadKey] = useState(0);

  const loadRepos = useCallback(() => {
    setReposReloadKey((k) => k + 1);
  }, []);

  const sessionIsResearch = selectedSession
    ? isResearchWorkspace(selectedSession.workspace_id)
    : isResearch;

  useEffect(() => {
    if (!selectedSession) {
      setEvents([]);
      setDiffInfo(null);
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
      if (isResearchWorkspace(selectedSession.workspace_id)) {
        setDiffInfo(null);
        return;
      }
      void api
        .getSessionDiff(selectedSession.id)
        .then((res) => {
          if (!cancelled) setDiffInfo({ status: res.status ?? '', diff: res.diff ?? '' });
        })
        .catch(() => {
          if (!cancelled) setDiffInfo(null);
        });
    };
    load();
    if (selectedSession.status !== 'running') {
      return () => {
        cancelled = true;
      };
    }
    // Keep context window and git changes updated live during active turns without re-rendering App.
    const timer = window.setInterval(load, 3000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [selectedSession?.id, selectedSession?.status, refreshTick]);

  useEffect(() => {
    if (tab !== 'repos') return;
    if (!selectedWorkspace || isResearchWorkspace(selectedWorkspace.id)) {
      setRepos([]);
      setReposError(null);
      setReposLoading(false);
      return;
    }
    let cancelled = false;
    setReposLoading(true);
    setReposError(null);
    void api
      .listWorkspaceRepos(selectedWorkspace.id)
      .then((res) => {
        if (!cancelled) setRepos(res.repos ?? []);
      })
      .catch((err) => {
        if (!cancelled) {
          setRepos([]);
          setReposError(err instanceof Error ? err.message : 'Failed to load git repositories');
        }
      })
      .finally(() => {
        if (!cancelled) setReposLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [tab, selectedWorkspace?.id, refreshTick, reposReloadKey]);

  const parentSession = useMemo(() => {
    if (!selectedSession?.parent_session_id) return null;
    return sessions.find((s) => s.id === selectedSession.parent_session_id) ?? null;
  }, [sessions, selectedSession?.parent_session_id]);

  const childSubagents = useMemo(() => {
    if (!selectedSession) return [];
    return sessions
      .filter((s) => s.parent_session_id === selectedSession.id)
      .sort((a, b) => a.created_at.localeCompare(b.created_at));
  }, [sessions, selectedSession?.id]);

  const changeSummary = useMemo(() => {
    if (!diffInfo) return { files: 0, additions: 0, deletions: 0 };
    const files = diffInfo.status
      .split('\n')
      .map((l) => l.trim())
      .filter(Boolean).length;
    let additions = 0;
    let deletions = 0;
    for (const line of diffInfo.diff.split('\n')) {
      if (line.startsWith('+') && !line.startsWith('+++')) additions++;
      else if (line.startsWith('-') && !line.startsWith('---')) deletions++;
    }
    return { files, additions, deletions };
  }, [diffInfo]);

  const usage = useMemo(() => {
    let estInputChars = 0;
    let estOutputChars = 0;
    let actualInput = 0;
    let actualOutput = 0;
    let actualCached = 0;
    let hasActualIO = false;
    let contextUsed = 0;
    let contextLimit = 128000;
    let tools = 0;
    let turns = 0;

    for (const ev of events) {
      if (ev.type === 'usage') {
        if (ev.context_limit && ev.context_limit > 0) contextLimit = ev.context_limit;
        if (ev.context_used && ev.context_used > 0) contextUsed = ev.context_used;
        if (ev.status === 'turn' && ((ev.input_tokens ?? 0) > 0 || (ev.output_tokens ?? 0) > 0)) {
          hasActualIO = true;
          actualInput += ev.input_tokens ?? 0;
          actualOutput += ev.output_tokens ?? 0;
          actualCached += ev.cached_tokens ?? 0;
        } else if (!hasActualIO && ((ev.input_tokens ?? 0) > 0 || (ev.output_tokens ?? 0) > 0)) {
          actualInput = ev.input_tokens ?? actualInput;
          actualOutput = ev.output_tokens ?? actualOutput;
          actualCached = ev.cached_tokens ?? actualCached;
        }
        continue;
      }
      if (ev.type === 'user') {
        turns++;
        if (ev.text) estInputChars += ev.text.length;
      } else if (ev.type === 'tool_call') {
        tools++;
        if (ev.title) estInputChars += ev.title.length;
        if (ev.text) estInputChars += ev.text.length;
      } else if (ev.type === 'assistant_chunk' || ev.type === 'thought_chunk') {
        if (ev.text) estOutputChars += ev.text.length;
      }
    }

    const estInput = Math.round(estInputChars / 4);
    const estOutput = Math.round(estOutputChars / 4);
    const hasRealNumbers = hasActualIO || actualInput > 0 || actualOutput > 0;
    const inputTokens = hasRealNumbers ? actualInput : estInput;
    const outputTokens = hasRealNumbers ? actualOutput : estOutput;
    const totalTokens = inputTokens + outputTokens;
    const windowUsed = contextUsed > 0 ? contextUsed : totalTokens;
    const pct = Math.min(100, (windowUsed / contextLimit) * 100);

    return {
      inputTokens,
      outputTokens,
      cachedTokens: actualCached,
      totalTokens,
      windowUsed,
      limit: contextLimit,
      pct,
      tools,
      turns,
      isEstimated: !hasRealNumbers,
    };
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
        <TabButton active={tab === 'repos'} onClick={() => setTab('repos')}>
          Repos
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
      {tab === 'repos' && (
        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto p-3 text-xs">
          {!selectedWorkspace || isResearchWorkspace(selectedWorkspace.id) ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-2 px-4 text-center">
              <div className="flex size-10 items-center justify-center rounded-lg border border-border text-muted-foreground">
                <FolderGit2 className="size-5" />
              </div>
              <p className="text-xs text-muted-foreground">
                Select a project folder to view its git repositories.
              </p>
            </div>
          ) : (
            <>
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="truncate text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
                  {selectedWorkspace.name}
                  {repos.length > 0 ? ` (${repos.length})` : ''}
                </span>
                <button
                  type="button"
                  onClick={loadRepos}
                  disabled={reposLoading}
                  title="Refresh git repositories"
                  aria-label="Refresh git repositories"
                  className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-foreground disabled:opacity-50"
                >
                  <RefreshCw className={cn('size-3.5', reposLoading && 'animate-spin')} />
                </button>
              </div>
              {reposError ? (
                <p className="py-6 text-center text-destructive">{reposError}</p>
              ) : reposLoading && repos.length === 0 ? (
                <div className="flex items-center justify-center py-8 text-muted-foreground">
                  <Loader2 className="size-4 animate-spin" />
                </div>
              ) : repos.length === 0 ? (
                <p className="py-8 text-center text-muted-foreground">No git repositories found.</p>
              ) : (
                <ul className="space-y-1.5">
                  {repos.map((repo) => (
                    <li
                      key={repo.name}
                      className="rounded-md border border-border bg-card/60 px-2.5 py-2"
                    >
                      <div className="flex items-center gap-1.5 text-foreground" title={repo.name}>
                        <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground" />
                        <span className="truncate font-medium">{repo.name}</span>
                      </div>
                      <div
                        className="mt-1 flex items-center gap-1.5 pl-5 font-mono text-[11px] text-muted-foreground"
                        title={repo.branch || 'detached'}
                      >
                        <GitBranch className="size-3 shrink-0" />
                        <span className="truncate">{repo.branch || 'detached'}</span>
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </>
          )}
        </div>
      )}

      {tab === 'overview' && (
        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-3 text-xs">
          {/* Thread */}
          <section>
            <SectionTitle>{selectedSession ? 'Thread' : sessionIsResearch ? 'Research' : 'Repository'}</SectionTitle>
            {selectedSession ? (
              <div className="space-y-3">
                <dl className="space-y-2">
                  <Row label="Status">
                    <Badge variant={statusVariant[selectedSession.status]} className="capitalize">
                      {selectedSession.status}
                    </Badge>
                  </Row>
                  {selectedSession.role && (
                    <Row label="Role">
                      <Badge variant="outline">{selectedSession.role}</Badge>
                    </Row>
                  )}
                  {parentSession && (
                    <Row label="Parent">
                      <button
                        type="button"
                        onClick={() => onSelectSession(parentSession)}
                        className="inline-flex max-w-full cursor-pointer items-center gap-1 truncate text-info hover:underline"
                        title={`Go to parent: ${parentSession.title || parentSession.branch_name}`}
                      >
                        <ArrowUpLeft className="size-3 shrink-0" />
                        <span className="truncate">{parentSession.title || parentSession.branch_name}</span>
                      </button>
                    </Row>
                  )}
                  {!sessionIsResearch && selectedWorkspace?.is_git_repo !== false && (
                    <Row label="Branch" mono>{selectedSession.branch_name}</Row>
                  )}
                  {sessionIsResearch ? (
                    <Row label="Scope">Research (no project)</Row>
                  ) : (
                    <Row label={selectedWorkspace?.is_git_repo === false ? 'Directory' : 'Worktree'} mono>
                      {selectedSession.worktree_path}
                    </Row>
                  )}
                  <Row label="Agent" mono>{selectedSession.agent_command}</Row>
                  {!sessionIsResearch && changeSummary.files > 0 && (
                    <Row label="Changes">
                      <button
                        type="button"
                        onClick={onReviewDiff}
                        title="Open diff & merge view"
                        className="inline-flex cursor-pointer items-center gap-1.5 rounded-md border border-border bg-card/70 px-1.5 py-0.5 font-mono text-[10.5px] transition-colors hover:bg-accent"
                      >
                        <span className="text-foreground">
                          {changeSummary.files} {changeSummary.files === 1 ? 'file' : 'files'}
                        </span>
                        {changeSummary.additions > 0 && (
                          <span className="text-success">+{changeSummary.additions}</span>
                        )}
                        {changeSummary.deletions > 0 && (
                          <span className="text-destructive">-{changeSummary.deletions}</span>
                        )}
                      </button>
                    </Row>
                  )}
                </dl>
                {!sessionIsResearch && selectedWorkspace?.is_git_repo !== false && (
                  <Button variant="outline" size="sm" className="w-full" onClick={onReviewDiff}>
                    <FileDiff className="size-3.5" />
                    <span>Review diff &amp; merge</span>
                    {changeSummary.files > 0 && (
                      <span className="ml-auto rounded-full bg-primary/15 px-1.5 py-px font-mono text-[10px] text-foreground">
                        {changeSummary.files}
                      </span>
                    )}
                  </Button>
                )}
              </div>
            ) : sessionIsResearch ? (
              <p className="text-[11px] text-muted-foreground">
                Standalone reasoning &amp; research (no project bound)
              </p>
            ) : (
              <p className="truncate font-mono text-[11px] text-muted-foreground" title={selectedWorkspace?.repo_path}>
                {selectedWorkspace?.repo_path ?? 'No repository selected'}
              </p>
            )}
          </section>

          {/* Sub-agents */}
          {selectedSession && (
            <section>
              <SectionTitle>
                <span className="inline-flex items-center gap-1.5">
                  <GitFork className="size-3" />
                  Sub-agents
                  {childSubagents.length > 0 && (
                    <span className="font-mono text-[10px] text-muted-foreground/80">
                      {childSubagents.length}
                    </span>
                  )}
                </span>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  title="Spawn sub-agent"
                  onClick={() => onSpawnSubagent(selectedSession)}
                >
                  <Plus className="size-3.5" />
                </Button>
              </SectionTitle>
              {childSubagents.length === 0 ? (
                <div className="space-y-2">
                  <p className="text-[11px] text-muted-foreground">
                    Delegate parallel subtasks into isolated worktrees.
                  </p>
                  <Button
                    variant="outline"
                    size="sm"
                    className="w-full"
                    onClick={() => onSpawnSubagent(selectedSession)}
                  >
                    <GitFork className="size-3.5" />
                    Spawn sub-agent
                  </Button>
                </div>
              ) : (
                <div className="space-y-1.5">
                  <ul className="space-y-1">
                    {childSubagents.map((sub) => {
                      const subWorking =
                        workingSessionIds[sub.id] !== undefined
                          ? workingSessionIds[sub.id]
                          : sub.is_working !== undefined
                            ? sub.is_working
                            : sub.status === 'running';
                      return (
                        <li
                          key={sub.id}
                          className="group flex items-center gap-1.5 rounded-md border border-border bg-card/60 px-2 py-1.5 hover:bg-sidebar-accent/70"
                        >
                          <button
                            type="button"
                            onClick={() => onSelectSession(sub)}
                            className="flex min-w-0 flex-1 cursor-pointer flex-col gap-0.5 text-left"
                          >
                            <div className="flex items-center gap-1.5">
                              {sub.pending_approval ? (
                                <ShieldAlert className="size-3 shrink-0 text-warning" />
                              ) : subWorking ? (
                                <Loader2 className="size-3 shrink-0 animate-spin text-info" />
                              ) : (
                                <span
                                  className={cn(
                                    'size-1.5 shrink-0 rounded-full',
                                    sub.status === 'error'
                                      ? 'bg-destructive'
                                      : sub.status === 'completed'
                                        ? 'bg-success'
                                        : 'bg-muted-foreground/50',
                                  )}
                                />
                              )}
                              {sub.role && (
                                <span className="shrink-0 rounded bg-primary/10 px-1 py-px text-[10px] font-medium text-foreground">
                                  {sub.role}
                                </span>
                              )}
                              <span className="truncate font-medium text-foreground">
                                {sub.title || sub.branch_name}
                              </span>
                            </div>
                            <span className="truncate font-mono text-[10px] text-muted-foreground">
                              {sub.branch_name}
                            </span>
                          </button>
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            title="Delete sub-agent"
                            onClick={() => void onDeleteSession(sub.id)}
                            className="opacity-0 group-hover:opacity-100 hover:text-destructive"
                          >
                            <Trash2 className="size-3" />
                          </Button>
                        </li>
                      );
                    })}
                  </ul>
                  <Button
                    variant="outline"
                    size="xs"
                    className="w-full"
                    onClick={() => onSpawnSubagent(selectedSession)}
                  >
                    <Plus className="size-3" />
                    Spawn another sub-agent
                  </Button>
                </div>
              )}
            </section>
          )}

          {/* Usage */}
          <section>
            <SectionTitle>
              Usage
              <span className="font-mono text-[10px] text-muted-foreground/80">
                {usage.isEstimated ? 'est.' : 'actual'}
              </span>
            </SectionTitle>
            <div className="space-y-2">
              <div className="space-y-1.5">
                <div className="flex justify-between text-muted-foreground">
                  <span>Context window</span>
                  <span className="font-mono">
                    {usage.windowUsed.toLocaleString()} / {formatTokenLimit(usage.limit)}
                  </span>
                </div>
                <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                  <div
                    className="h-full bg-foreground/70 transition-[width] duration-300"
                    style={{ width: `${usage.pct}%` }}
                  />
                </div>
              </div>

              {selectedSession && (
                <>
                  <div className="grid grid-cols-2 gap-1.5 pt-0.5">
                    <div className="rounded-md border border-border bg-card/60 px-2 py-1.5">
                      <div className="flex items-center gap-1 text-[10.5px] text-muted-foreground">
                        <ArrowUp className="size-3 text-info" />
                        <span>Input</span>
                      </div>
                      <div className="mt-0.5 font-mono text-xs font-medium text-foreground tabular-nums">
                        {usage.inputTokens.toLocaleString()}
                      </div>
                    </div>
                    <div className="rounded-md border border-border bg-card/60 px-2 py-1.5">
                      <div className="flex items-center gap-1 text-[10.5px] text-muted-foreground">
                        <ArrowDown className="size-3 text-success" />
                        <span>Output</span>
                      </div>
                      <div className="mt-0.5 font-mono text-xs font-medium text-foreground tabular-nums">
                        {usage.outputTokens.toLocaleString()}
                      </div>
                    </div>
                  </div>
                  <div className="flex items-center justify-between text-[11px] text-muted-foreground">
                    <span>Total tokens</span>
                    <span className="font-mono text-foreground/90 tabular-nums">
                      {usage.totalTokens.toLocaleString()}
                      {usage.cachedTokens > 0 && (
                        <span className="ml-1 text-[10px] text-muted-foreground">
                          ({usage.cachedTokens.toLocaleString()} cached)
                        </span>
                      )}
                    </span>
                  </div>
                  <div className="flex justify-between text-[11px] text-muted-foreground">
                    <span>{usage.turns} turns</span>
                    <span>{usage.tools} tool calls</span>
                  </div>
                </>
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

function formatTokenLimit(limit: number): string {
  if (limit >= 1_000_000) {
    const m = limit / 1_000_000;
    return Number.isInteger(m) ? `${m}M` : `${m.toFixed(1)}M`;
  }
  if (limit >= 1000) {
    const k = Math.round(limit / 1000);
    return `${k}k`;
  }
  return String(limit);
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
