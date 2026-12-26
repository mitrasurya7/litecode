import { useMemo, useState, type FormEvent } from 'react';
import { Folder, GitFork, Loader2, Sparkles, Split } from 'lucide-react';
import {
  buildLaunchModels,
  inferModelIdFromCommand,
  ModelPickerPopover,
  resolveLaunchCommand,
} from '../components/ModelPickerPopover';
import { PermissionPickerPopover } from '../components/PermissionPickerPopover';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input } from '../components/ui/input';
import { cn } from '../lib/utils';
import type {
  ACPOption,
  CreateSubagentRequest,
  PermissionMode,
  ProviderInfo,
  Session,
} from '../types/api';

interface SubagentModalProps {
  parentSession: Session;
  isGitRepo?: boolean;
  subRepos?: string[];
  acpModels: ACPOption[];
  codexModels?: ACPOption[];
  providerModels?: Record<string, ACPOption[]>;
  acpModes: ACPOption[];
  providers: ProviderInfo[];
  defaultModelId?: string;
  defaultPermissionMode?: PermissionMode;
  onOpenProviderSetup?: () => void;
  onClose: () => void;
  onSpawn: (
    parentId: string,
    req: CreateSubagentRequest,
    switchToSubagent: boolean,
  ) => Promise<void>;
}

const ROLE_PRESETS = [
  'Researcher',
  'Implementer',
  'Test Writer',
  'Reviewer',
  'Debugger',
];

export function SubagentModal({
  parentSession,
  isGitRepo = true,
  subRepos = [],
  acpModels,
  codexModels = [],
  providerModels = {},
  acpModes,
  providers,
  defaultModelId = '',
  defaultPermissionMode = 'approval-required',
  onOpenProviderSetup,
  onClose,
  onSpawn,
}: SubagentModalProps) {
  const pickerModels = useMemo(
    () => buildLaunchModels(acpModels, providers, codexModels, providerModels),
    [acpModels, providers, codexModels, providerModels],
  );

  const [role, setRole] = useState('Implementer');
  const [repoSubpath, setRepoSubpath] = useState(parentSession.repo_subpath ?? '');
  const [prompt, setPrompt] = useState('');
  const [selectedModelId, setSelectedModelId] = useState(() =>
    inferModelIdFromCommand(parentSession.agent_command, pickerModels, defaultModelId),
  );
  const [selectedRightId, setSelectedRightId] = useState('');
  const [permissionMode, setPermissionMode] = useState<PermissionMode>(defaultPermissionMode);
  const effectiveIsGitRepo = isGitRepo || Boolean(repoSubpath);
  const [useWorktree, setUseWorktree] = useState(effectiveIsGitRepo);
  const [inheritContext, setInheritContext] = useState(true);
  const [switchAfterSpawn, setSwitchAfterSpawn] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const selectedModel =
    (selectedModelId
      ? pickerModels.find((m) => m.id === selectedModelId && m.installed !== false)
      : undefined) ??
    pickerModels.find((m) => m.installed !== false) ??
    pickerModels[0];
  const activeModelId = selectedModel?.id ?? 'agy-acp';

  const isPrimaryAcp =
    selectedModel?.provider === 'acp' &&
    (!selectedModel.command || /^agy(\s|$)/.test(selectedModel.command));

  const rightOptions = isPrimaryAcp ? acpModes : [];
  const activeRightId = rightOptions.some((o) => o.id === selectedRightId)
    ? selectedRightId
    : (rightOptions[0]?.id ?? '');
  const sandbox = permissionMode !== 'full-access';
  const effectiveCommand = resolveLaunchCommand(selectedModel, sandbox);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (submitting) return;
    setSubmitting(true);
    setError(null);
    try {
      const modelToSend =
        selectedModel?.provider === 'acp' && selectedModel.isModel
          ? (selectedModel.rawModelId ?? activeModelId)
          : undefined;
      const modeToSend =
        isPrimaryAcp && acpModes.length > 0 ? activeRightId : undefined;

      await onSpawn(
        parentSession.id,
        {
          role: role.trim() || undefined,
          repo_subpath: repoSubpath || undefined,
          agent_command: effectiveCommand,
          prompt: prompt.trim() || undefined,
          model_id: modelToSend,
          mode_id: modeToSend,
          permission_mode: permissionMode,
          use_worktree: effectiveIsGitRepo ? useWorktree : false,
          inherit_context: inheritContext,
        },
        switchAfterSpawn,
      );
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to spawn sub-agent');
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Dialog
      title="Spawn sub-agent"
      description={`Delegate a parallel subtask from "${parentSession.title || parentSession.branch_name}".`}
      onClose={() => !submitting && onClose()}
      className="max-w-lg"
    >
      <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4 p-5 text-xs">
        {/* Target sub-repo selector when parent is a multi-repo workspace */}
        {subRepos.length > 0 && (
          <div className="space-y-1.5">
            <label className="text-[11px] font-medium text-muted-foreground">Target repository</label>
            <div className="flex flex-wrap gap-1">
              <button
                type="button"
                onClick={() => {
                  setRepoSubpath('');
                  if (!isGitRepo) setUseWorktree(false);
                }}
                className={cn(
                  'cursor-pointer rounded-md border px-2 py-0.5 text-[11px] transition-colors',
                  repoSubpath === ''
                    ? 'border-primary/40 bg-primary/15 font-medium text-foreground'
                    : 'border-border bg-card/60 text-muted-foreground hover:bg-accent hover:text-foreground',
                )}
              >
                Parent root
              </button>
              {subRepos.map((sub) => (
                <button
                  key={sub}
                  type="button"
                  onClick={() => {
                    setRepoSubpath(sub);
                    setUseWorktree(true);
                  }}
                  className={cn(
                    'cursor-pointer rounded-md border px-2 py-0.5 font-mono text-[11px] transition-colors',
                    repoSubpath === sub
                      ? 'border-primary/40 bg-primary/15 font-medium text-foreground'
                      : 'border-border bg-card/60 text-muted-foreground hover:bg-accent hover:text-foreground',
                  )}
                >
                  {sub}
                </button>
              ))}
            </div>
          </div>
        )}

        {/* Role presets + input */}
        <div className="space-y-1.5">
          <label className="text-[11px] font-medium text-muted-foreground">Role</label>
          <div className="flex flex-wrap gap-1">
            {ROLE_PRESETS.map((preset) => (
              <button
                key={preset}
                type="button"
                onClick={() => setRole(preset)}
                className={cn(
                  'cursor-pointer rounded-md border px-2 py-0.5 text-[11px] transition-colors',
                  role === preset
                    ? 'border-primary/40 bg-primary/15 text-foreground font-medium'
                    : 'border-border bg-card/60 text-muted-foreground hover:bg-accent hover:text-foreground',
                )}
              >
                {preset}
              </button>
            ))}
          </div>
          <Input
            value={role}
            onChange={(e) => setRole(e.target.value)}
            placeholder="Custom role (e.g. API Debugger, UI Refactor)"
            className="h-8 text-xs"
          />
        </div>

        {/* Prompt */}
        <div className="space-y-1.5">
          <label className="text-[11px] font-medium text-muted-foreground">Task instructions</label>
          <textarea
            autoFocus
            rows={4}
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault();
                void handleSubmit(e);
              }
            }}
            placeholder="Describe the subtask for this sub-agent…"
            className="w-full resize-none rounded-lg border border-border bg-background px-3 py-2 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:border-ring"
          />
        </div>

        {/* Model + permission bar */}
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card/50 px-2.5 py-1.5">
          <ModelPickerPopover
            models={pickerModels}
            selectedModelId={activeModelId}
            onSelectModel={setSelectedModelId}
            rightLabel="Mode"
            rightOptions={rightOptions}
            selectedRightId={activeRightId}
            onSelectRight={setSelectedRightId}
            permissionMode={permissionMode}
            onPermissionModeChange={setPermissionMode}
            onOpenProviderSetup={onOpenProviderSetup}
          />
          <PermissionPickerPopover value={permissionMode} onChange={setPermissionMode} />
        </div>

        {/* Execution options */}
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={!effectiveIsGitRepo}
            onClick={() => effectiveIsGitRepo && setUseWorktree((v) => !v)}
            title={
              !effectiveIsGitRepo
                ? "Runs directly inside the parent thread's folder (pick a git subfolder to enable isolated worktrees)"
                : useWorktree
                  ? 'Creates a dedicated git worktree on a new branch'
                  : 'Runs directly inside the target repository directory'
            }
            className={cn(
              'border',
              effectiveIsGitRepo && useWorktree
                ? 'border-primary/30 bg-accent/60 text-foreground'
                : 'border-border text-muted-foreground hover:text-foreground',
            )}
          >
            {effectiveIsGitRepo && useWorktree ? <Split className="size-3.5" /> : <Folder className="size-3.5" />}
            {effectiveIsGitRepo && useWorktree ? 'Isolated worktree' : 'Share directory'}
          </Button>

          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => setInheritContext((v) => !v)}
            title="Include a summary of the parent thread conversation as starting context"
            className={cn(
              'border',
              inheritContext
                ? 'border-primary/30 bg-accent/60 text-foreground'
                : 'border-border text-muted-foreground hover:text-foreground',
            )}
          >
            <Sparkles className="size-3.5" />
            {inheritContext ? 'Inherit parent context' : 'Fresh context'}
          </Button>

          <label className="ml-auto flex cursor-pointer items-center gap-1.5 text-[11px] text-muted-foreground select-none">
            <input
              type="checkbox"
              checked={switchAfterSpawn}
              onChange={(e) => setSwitchAfterSpawn(e.target.checked)}
              className="size-3.5 rounded accent-primary"
            />
            Open sub-agent
          </label>
        </div>

        {error && (
          <p className="rounded-md border border-destructive/20 bg-destructive/10 px-2.5 py-1.5 text-[11px] text-destructive">
            {error}
          </p>
        )}

        <div className="flex justify-end gap-2 pt-1">
          <Button type="button" variant="outline" size="sm" disabled={submitting} onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" size="sm" disabled={submitting}>
            {submitting ? (
              <>
                <Loader2 className="size-3.5 animate-spin" />
                Spawning…
              </>
            ) : (
              <>
                <GitFork className="size-3.5" />
                Launch sub-agent
              </>
            )}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
