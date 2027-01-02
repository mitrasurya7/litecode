import { useEffect, useState } from 'react';
import { AlertTriangle, Check, FolderGit2, GitFork, Loader2, Split, X } from 'lucide-react';
import { Button } from './ui/button';
import { cn } from '../lib/utils';
import type { CreateSubagentRequest, Session, SpawnProposalState } from '../types/api';

export interface SpawnProposalTask {
  repo: string;
  title: string;
  prompt: string;
  role?: string;
  agent_command?: string;
  model_id?: string;
}

const SPAWN_BLOCK_RE = /```litecode-spawn\s*\n([\s\S]*?)```/g;

export function parseSpawnProposals(
  text: string,
  allowedRepos?: string[],
): { cleanText: string; tasks: SpawnProposalTask[] } {
  const tasks: SpawnProposalTask[] = [];
  const allowed = allowedRepos && allowedRepos.length > 0 ? new Set(allowedRepos) : null;

  const cleanText = text
    .replace(SPAWN_BLOCK_RE, (full, body: string) => {
      try {
        const parsed = JSON.parse(body.trim()) as { tasks?: unknown } | unknown[];
        const rawList = Array.isArray(parsed)
          ? parsed
          : Array.isArray(parsed?.tasks)
            ? parsed.tasks
            : [];
        let found = 0;
        for (const item of rawList) {
          if (!item || typeof item !== 'object') continue;
          const rec = item as Record<string, unknown>;
          const repo = typeof rec.repo === 'string' ? rec.repo.trim() : '';
          const title = typeof rec.title === 'string' ? rec.title.trim() : '';
          const prompt = typeof rec.prompt === 'string' ? rec.prompt.trim() : '';
          const role = typeof rec.role === 'string' ? rec.role.trim() : undefined;
          const agent_command =
            typeof rec.agent_command === 'string' ? rec.agent_command.trim() || undefined : undefined;
          const model_id =
            typeof rec.model_id === 'string' ? rec.model_id.trim() || undefined : undefined;
          if (!prompt) continue;
          if (repo && allowed && !allowed.has(repo)) continue;
          tasks.push({
            repo,
            title: title || (repo ? `Edit ${repo}` : role || 'Sub-agent'),
            prompt,
            role,
            ...(agent_command ? { agent_command } : {}),
            ...(model_id ? { model_id } : {}),
          });
          found++;
        }
        return found > 0 ? '' : full;
      } catch {
        return full;
      }
    })
    .trim();

  return { cleanText, tasks };
}

export function hashSpawnProposal(tasks: SpawnProposalTask[]): string {
  const raw = tasks.map((t) => `${t.repo}\0${t.title}\0${t.prompt}`).join('\n');
  let h = 5381;
  for (let i = 0; i < raw.length; i++) {
    h = ((h << 5) + h + raw.charCodeAt(i)) >>> 0;
  }
  return h.toString(36);
}

function findActiveDuplicate(
  task: SpawnProposalTask,
  existingSubagents?: Session[],
): Session | undefined {
  if (!existingSubagents || existingSubagents.length === 0) return undefined;
  const normTitle = task.title.trim().toLowerCase();
  if (!normTitle) return undefined;
  const normRepo = task.repo.trim();
  return existingSubagents.find((sub) => {
    const isActive = sub.status === 'running' || Boolean(sub.is_working);
    if (!isActive) return false;
    return (
      (sub.repo_subpath ?? '').trim() === normRepo &&
      (sub.title ?? '').trim().toLowerCase() === normTitle
    );
  });
}

interface SpawnProposalCardProps {
  tasks: SpawnProposalTask[];
  existingSubagents?: Session[];
  onOpenSubagent?: (id: string) => void;
  initialState?: SpawnProposalState;
  onStateChange?: (state: SpawnProposalState) => void;
  onApprove: (requests: CreateSubagentRequest[]) => Promise<void>;
}

export function SpawnProposalCard({
  tasks,
  existingSubagents,
  onOpenSubagent,
  initialState,
  onStateChange,
  onApprove,
}: SpawnProposalCardProps) {
  const duplicates = tasks.map((t) => findActiveDuplicate(t, existingSubagents));
  const [selected, setSelected] = useState<Set<number>>(
    () => new Set(tasks.map((_, i) => i).filter((i) => !duplicates[i])),
  );
  const [explicitlyAllowed, setExplicitlyAllowed] = useState<Set<number>>(() => new Set());
  const [useWorktree, setUseWorktree] = useState(true);
  const [spawning, setSpawning] = useState(false);
  const [doneCount, setDoneCount] = useState<number | null>(
    initialState?.status === 'spawned' ? initialState.count : null,
  );
  const [dismissed, setDismissed] = useState<boolean>(initialState?.status === 'dismissed');
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!initialState) return;
    if (initialState.status === 'dismissed') {
      setDismissed(true);
    } else if (initialState.status === 'spawned') {
      setDoneCount(initialState.count);
    }
  }, [initialState?.status, initialState?.count]);

  if (dismissed) return null;

  function toggleIndex(idx: number) {
    const isDup = Boolean(duplicates[idx]);
    const willCheck = !(selected.has(idx) && (!isDup || explicitlyAllowed.has(idx)));
    setSelected((prev) => {
      const next = new Set(prev);
      if (willCheck) next.add(idx);
      else next.delete(idx);
      return next;
    });
    setExplicitlyAllowed((prev) => {
      const next = new Set(prev);
      if (isDup && willCheck) next.add(idx);
      else next.delete(idx);
      return next;
    });
  }

  const effectiveSelectedCount = tasks.filter(
    (_, i) => selected.has(i) && (!duplicates[i] || explicitlyAllowed.has(i)),
  ).length;

  async function handleApprove() {
    const chosen = tasks
      .map((t, i) => ({
        task: t,
        isAllowedDuplicate: Boolean(duplicates[i]) && explicitlyAllowed.has(i),
        idx: i,
      }))
      .filter(({ idx }) => selected.has(idx) && (!duplicates[idx] || explicitlyAllowed.has(idx)));
    if (chosen.length === 0 || spawning) return;
    setSpawning(true);
    setError(null);
    try {
      const reqs: CreateSubagentRequest[] = chosen.map(({ task: t, isAllowedDuplicate }) => ({
        ...(t.repo ? { repo_subpath: t.repo } : {}),
        ...(t.agent_command ? { agent_command: t.agent_command } : {}),
        ...(t.model_id ? { model_id: t.model_id } : {}),
        title: t.title,
        role: t.role || t.repo || t.title,
        prompt: t.prompt,
        use_worktree: useWorktree,
        inherit_context: true,
        ...(isAllowedDuplicate ? { allow_duplicate: true } : {}),
      }));
      await onApprove(reqs);
      onStateChange?.({ status: 'spawned', count: reqs.length });
      setDoneCount(reqs.length);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to spawn threads');
    } finally {
      setSpawning(false);
    }
  }

  return (
    <div className="mt-1 rounded-lg border border-info/30 bg-info/5 p-3.5 text-xs">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2 font-medium text-foreground">
          <GitFork className="size-4 text-info" />
          <span>Spawn isolated threads ({tasks.length})</span>
        </div>
        {doneCount === null && (
          <button
            type="button"
            onClick={() => setUseWorktree((v) => !v)}
            className={cn(
              'inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] transition-colors',
              useWorktree
                ? 'border-info/40 bg-info/15 text-foreground'
                : 'border-border bg-transparent text-muted-foreground hover:text-foreground',
            )}
            title="Create an isolated git worktree branch for each spawned thread"
          >
            <Split className="size-3" />
            {useWorktree ? 'Isolated worktree' : 'Local repo'}
          </button>
        )}
      </div>

      <ul className="mt-2.5 space-y-1.5">
        {tasks.map((t, i) => {
          const dup = duplicates[i];
          const isChecked = selected.has(i) && (!dup || explicitlyAllowed.has(i));
          return (
            <li
              key={`${t.repo}-${i}`}
              className={cn(
                'rounded-md border px-2.5 py-2 transition-colors',
                dup
                  ? 'border-warning/40 bg-warning/5'
                  : isChecked
                    ? 'border-border bg-background/70'
                    : 'border-border/50 bg-background/30 opacity-60',
              )}
            >
              <label className="flex cursor-pointer items-start gap-2">
                <input
                  type="checkbox"
                  checked={isChecked}
                  disabled={spawning || doneCount !== null}
                  onChange={() => toggleIndex(i)}
                  className="mt-0.5 accent-info"
                />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    {t.repo ? (
                      <span className="inline-flex items-center gap-1 rounded bg-accent px-1.5 py-0.5 font-mono text-[10.5px] font-medium text-foreground">
                        <FolderGit2 className="size-3 text-muted-foreground" />
                        {t.repo}
                      </span>
                    ) : t.role ? (
                      <span className="inline-flex items-center gap-1 rounded bg-accent px-1.5 py-0.5 text-[10.5px] font-medium text-foreground">
                        {t.role}
                      </span>
                    ) : null}
                    <span className="font-medium text-foreground">{t.title}</span>
                  </div>
                  {dup && doneCount === null && (
                    <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-warning">
                      <AlertTriangle className="size-3 shrink-0" />
                      <span>Active sub-agent already running ({dup.branch_name || dup.id}).</span>
                      {onOpenSubagent && (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.preventDefault();
                            onOpenSubagent(dup.id);
                          }}
                          className="cursor-pointer underline hover:text-foreground"
                        >
                          Open existing
                        </button>
                      )}
                    </div>
                  )}
                  <p className="mt-1 line-clamp-3 whitespace-pre-wrap text-[11.5px] text-muted-foreground">
                    {t.prompt}
                  </p>
                </div>
              </label>
            </li>
          );
        })}
      </ul>

      {error && <p className="mt-2 text-[11px] text-destructive">{error}</p>}

      {doneCount !== null ? (
        <div className="mt-2.5 flex items-center gap-1.5 text-[11.5px] font-medium text-success">
          <Check className="size-3.5" />
          Spawned {doneCount} thread{doneCount > 1 ? 's' : ''}
        </div>
      ) : (
        <div className="mt-3 flex items-center gap-2">
          <Button
            size="sm"
            disabled={spawning || effectiveSelectedCount === 0}
            onClick={() => void handleApprove()}
          >
            {spawning ? (
              <Loader2 className="size-3.5 animate-spin" />
            ) : (
              <Check className="size-3.5" />
            )}
            Approve &amp; Spawn ({effectiveSelectedCount})
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={spawning}
            onClick={() => {
              onStateChange?.({ status: 'dismissed', count: 0 });
              setDismissed(true);
            }}
          >
            <X className="size-3.5" />
            Dismiss
          </Button>
        </div>
      )}
    </div>
  );
}
