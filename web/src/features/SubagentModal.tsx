import { useMemo, useState, type FormEvent } from 'react';
import { Folder, GitFork, Loader2, Sparkles, Split } from 'lucide-react';
import { ModelPickerPopover, type PickerModel } from '../components/ModelPickerPopover';
import { PermissionPickerPopover } from '../components/PermissionPickerPopover';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input } from '../components/ui/input';
import { cn } from '../lib/utils';
import type {
  ACPOption,
  CreateSubagentRequest,
  PermissionMode,
  Session,
} from '../types/api';

interface SubagentModalProps {
  parentSession: Session;
  isGitRepo?: boolean;
  acpModels: ACPOption[];
  acpModes: ACPOption[];
  defaultModelId?: string;
  defaultPermissionMode?: PermissionMode;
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

const OMP_ACP_MODEL: PickerModel = {
  id: 'omp-acp',
  name: 'OMP ACP',
  provider: 'acp',
  description: 'Oh My Pi native ACP chat',
};

const TERMINAL_MODELS: PickerModel[] = [
  { id: 'agy-tui', name: 'agy Terminal', provider: 'terminal', description: 'Interactive CLI' },
  { id: 'shell', name: 'Shell (sh)', provider: 'terminal', description: 'Isolated worktree shell' },
];

const FALLBACK_MODELS: PickerModel[] = [
  { id: 'agy-acp', name: 'agy ACP', provider: 'acp', description: 'Native Google ACP chat' },
  OMP_ACP_MODEL,
  ...TERMINAL_MODELS,
];

function inferInitialModelId(parentCmd: string, defaultModelId: string, pickerModels: PickerModel[]): string {
  const cmd = parentCmd.trim().toLowerCase();
  if (cmd.startsWith('omp')) return 'omp-acp';
  if (cmd.startsWith('claude')) return 'claude';
  if (cmd.startsWith('codex')) return 'codex';
  if (cmd.startsWith('opencode')) return 'opencode';
  if (cmd === 'sh' || cmd === 'bash' || cmd === 'zsh') return 'shell';
  if (cmd.startsWith('agy') && !/\bacp\b/.test(cmd)) return 'agy-tui';
  if (defaultModelId && pickerModels.some((m) => m.id === defaultModelId)) return defaultModelId;
  return pickerModels[0]?.id ?? 'agy-acp';
}

export function SubagentModal({
  parentSession,
  isGitRepo = true,
  acpModels,
  acpModes,
  defaultModelId = '',
  defaultPermissionMode = 'approval-required',
  onClose,
  onSpawn,
}: SubagentModalProps) {
  const pickerModels = useMemo<PickerModel[]>(() => {
    if (acpModels.length === 0) return FALLBACK_MODELS;
    return [
      ...acpModels.map((m) => ({
        id: m.id,
        name: m.name,
        provider: 'acp' as const,
        description: m.description,
      })),
      OMP_ACP_MODEL,
      ...TERMINAL_MODELS,
    ];
  }, [acpModels]);

  const [role, setRole] = useState('Implementer');
  const [prompt, setPrompt] = useState('');
  const [selectedModelId, setSelectedModelId] = useState(() =>
    inferInitialModelId(parentSession.agent_command, defaultModelId, pickerModels),
  );
  const [selectedRightId, setSelectedRightId] = useState('');
  const [permissionMode, setPermissionMode] = useState<PermissionMode>(defaultPermissionMode);
  const [useWorktree, setUseWorktree] = useState(isGitRepo);
  const [inheritContext, setInheritContext] = useState(true);
  const [switchAfterSpawn, setSwitchAfterSpawn] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const activeModelId =
    selectedModelId && pickerModels.some((m) => m.id === selectedModelId)
      ? selectedModelId
      : (pickerModels[0]?.id ?? 'agy-acp');

  const isTerminalChoice =
    activeModelId === 'agy-tui' ||
    activeModelId === 'shell' ||
    activeModelId === 'codex' ||
    activeModelId === 'claude' ||
    activeModelId === 'opencode';

  const rightOptions = isTerminalChoice || activeModelId === 'omp-acp' ? [] : acpModes;
  const activeRightId = rightOptions.some((o) => o.id === selectedRightId)
    ? selectedRightId
    : (rightOptions[0]?.id ?? '');
  const sandbox = permissionMode !== 'full-access';

  const effectiveCommand =
    activeModelId === 'agy-tui'
      ? sandbox
        ? 'agy --sandbox'
        : 'agy'
      : activeModelId === 'shell'
        ? 'sh'
        : activeModelId === 'omp-acp'
          ? 'omp --mode=acp'
          : activeModelId === 'codex' || activeModelId === 'claude' || activeModelId === 'opencode'
            ? activeModelId
            : sandbox
              ? 'agy acp --stdio --sandbox'
              : 'agy acp --stdio';

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (submitting) return;
    setSubmitting(true);
    setError(null);
    try {
      const modelToSend =
        !isTerminalChoice && activeModelId !== 'agy-acp' && activeModelId !== 'omp-acp'
          ? activeModelId
          : undefined;
      const modeToSend =
        !isTerminalChoice && activeModelId !== 'omp-acp' && acpModes.length > 0
          ? activeRightId
          : undefined;

      await onSpawn(
        parentSession.id,
        {
          role: role.trim() || undefined,
          agent_command: effectiveCommand,
          prompt: prompt.trim() || undefined,
          model_id: modelToSend,
          mode_id: modeToSend,
          permission_mode: permissionMode,
          use_worktree: isGitRepo ? useWorktree : false,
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
          />
          <PermissionPickerPopover value={permissionMode} onChange={setPermissionMode} />
        </div>

        {/* Execution options */}
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={!isGitRepo}
            onClick={() => isGitRepo && setUseWorktree((v) => !v)}
            title={
              !isGitRepo
                ? "Runs directly inside the parent thread's folder (Git required for isolated worktrees)"
                : useWorktree
                  ? 'Creates a dedicated git worktree branched from the parent thread'
                  : "Runs directly inside the parent thread's working directory"
            }
            className={cn(
              'border',
              isGitRepo && useWorktree
                ? 'border-primary/30 bg-accent/60 text-foreground'
                : 'border-border text-muted-foreground hover:text-foreground',
            )}
          >
            {isGitRepo && useWorktree ? <Split className="size-3.5" /> : <Folder className="size-3.5" />}
            {isGitRepo && useWorktree ? 'Isolated worktree' : 'Share parent directory'}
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
