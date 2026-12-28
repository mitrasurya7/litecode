import { useEffect, useMemo, useState } from 'react';
import { Brain, Check, ChevronDown, Folder, FolderPlus, GitBranch, Split } from 'lucide-react';
import { api } from '../api';
import { Composer, formatPromptWithAttachments, parseDelegatedModel } from '../components/Composer';
import {
  buildLaunchModels,
  ModelPickerPopover,
  resolveLaunchCommand,
} from '../components/ModelPickerPopover';
import { PermissionPickerPopover } from '../components/PermissionPickerPopover';
import { Button } from '../components/ui/button';
import { cn, usePopover } from '../lib/utils';
import {
  RESEARCH_WORKSPACE_ID,
  type ACPOption,
  type PermissionMode,
  type ProviderInfo,
  type Skill,
  type UploadedAttachment,
  type VoiceLanguage,
  type Workspace,
} from '../types/api';

interface NewThreadComposerProps {
  workspaces: Workspace[];
  selectedWorkspace: Workspace | null;
  isResearch?: boolean;
  selectedSubpath?: string;
  acpModels: ACPOption[];
  codexModels?: ACPOption[];
  providerModels?: Record<string, ACPOption[]>;
  acpModes: ACPOption[];
  providers: ProviderInfo[];
  skills?: Skill[];
  onOpenSkills?: () => void;
  onOpenProviderSetup?: () => void;
  defaultModelId?: string;
  onModelChange?: (modelId: string) => void;
  defaultBaseBranch?: string;
  defaultPermissionMode?: PermissionMode;
  onPermissionModeChange?: (mode: PermissionMode) => void;
  onSelectWorkspace: (id: string) => void;
  onSelectSubpath?: (subpath: string) => void;
  onLaunch: (
    workspaceId: string,
    prompt: string,
    agentCommand: string,
    modelId?: string,
    modeId?: string,
    permissionMode?: PermissionMode,
    useWorktree?: boolean,
    repoSubpath?: string,
  ) => Promise<void>;
  onOpenAddRepo: () => void;
  voiceEnabled?: boolean;
  voiceLanguage?: VoiceLanguage;
}

export function NewThreadComposer({
  workspaces,
  selectedWorkspace,
  isResearch = false,
  selectedSubpath = '',
  acpModels,
  codexModels = [],
  providerModels = {},
  acpModes,
  providers,
  skills = [],
  onOpenSkills,
  onOpenProviderSetup,
  defaultModelId = '',
  onModelChange,
  defaultBaseBranch = 'HEAD',
  defaultPermissionMode = 'approval-required',
  onPermissionModeChange,
  onSelectWorkspace,
  onSelectSubpath,
  onLaunch,
  onOpenAddRepo,
  voiceEnabled = false,
  voiceLanguage = 'auto',
}: NewThreadComposerProps) {
  const [prompt, setPrompt] = useState('');
  const [attachments, setAttachments] = useState<UploadedAttachment[]>([]);
  const [selectedModelId, setSelectedModelId] = useState<string>(defaultModelId);
  const [selectedRightId, setSelectedRightId] = useState<string>('');
  const [permissionMode, setPermissionMode] = useState<PermissionMode>(defaultPermissionMode);
  const [branches, setBranches] = useState<string[]>(['HEAD']);
  const [baseBranch, setBaseBranch] = useState<string>(defaultBaseBranch);
  const [useWorktree, setUseWorktree] = useState<boolean>(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setSelectedModelId(defaultModelId);
  }, [defaultModelId]);

  useEffect(() => {
    setPermissionMode(defaultPermissionMode);
  }, [defaultPermissionMode]);

  useEffect(() => {
    setBaseBranch(defaultBaseBranch);
  }, [defaultBaseBranch]);

  const subRepos = isResearch ? [] : (selectedWorkspace?.sub_repos ?? []);
  const activeSubpath = subRepos.includes(selectedSubpath) ? selectedSubpath : '';
  const isGitRepo = !isResearch && (selectedWorkspace?.is_git_repo !== false || Boolean(activeSubpath));

  useEffect(() => {
    if (!isGitRepo && useWorktree) {
      setUseWorktree(false);
    }
  }, [isGitRepo, useWorktree]);

  useEffect(() => {
    if (isResearch || !selectedWorkspace || !isGitRepo) {
      setBranches(['HEAD']);
      return;
    }
    let cancelled = false;
    void api
      .listBranches(selectedWorkspace.id, activeSubpath || undefined)
      .then((res) => {
        if (!cancelled && res.branches?.length) setBranches(res.branches);
      })
      .catch(() => {
        if (!cancelled) setBranches(['HEAD']);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedWorkspace?.id, activeSubpath, isGitRepo]);

  const pickerModels = useMemo(
    () => buildLaunchModels(acpModels, providers, codexModels, providerModels),
    [acpModels, providers, codexModels, providerModels],
  );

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

  function handleModelChange(modelId: string) {
    setSelectedModelId(modelId);
    onModelChange?.(modelId);
  }

  function handlePermissionModeChange(mode: PermissionMode) {
    setPermissionMode(mode);
    onPermissionModeChange?.(mode);
  }

  async function submit() {
    if (!isResearch && !selectedWorkspace) {
      onOpenAddRepo();
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const mention = parseDelegatedModel(prompt, pickerModels);
      const targetModel = mention?.model ?? selectedModel;
      const effectivePrompt = mention ? mention.rest : prompt;
      const targetIsPrimaryAcp =
        targetModel?.provider === 'acp' &&
        (!targetModel.command || /^agy(\s|$)/.test(targetModel.command));
      const targetCommand = resolveLaunchCommand(targetModel, sandbox);
      const modelToSend =
        targetModel?.provider === 'acp' && targetModel.isModel
          ? (targetModel.rawModelId ?? targetModel.id)
          : undefined;
      const modeToSend =
        targetIsPrimaryAcp && acpModes.length > 0 ? activeRightId : undefined;
      const fullPrompt = formatPromptWithAttachments(effectivePrompt, attachments);
      await onLaunch(
        isResearch ? RESEARCH_WORKSPACE_ID : selectedWorkspace!.id,
        fullPrompt,
        targetCommand,
        modelToSend,
        modeToSend,
        permissionMode,
        !isResearch && isGitRepo ? useWorktree : false,
        !isResearch ? (activeSubpath || undefined) : undefined,
      );
      setPrompt('');
      setAttachments([]);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to start thread');
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="flex flex-1 flex-col items-center justify-center overflow-y-auto px-6 py-10">
      <div className="w-full max-w-[680px]">
        <div className="mb-6">
          <h2 className="text-xl font-semibold tracking-tight">
            {isResearch
              ? 'Research & Reasoning'
              : selectedWorkspace
                ? `New thread in ${selectedWorkspace.name}${activeSubpath ? ` / ${activeSubpath}` : ''}`
                : 'Add a folder to begin'}
          </h2>
          <p className="mt-1 text-[13px] text-muted-foreground">
            {isResearch
              ? 'Discuss ideas, reason through problems, or explore topics without opening a project.'
              : !selectedWorkspace
                ? 'Add any local folder or Git repository to start coding with agents.'
                : !isGitRepo
                  ? subRepos.length > 0
                    ? 'Parent folder (no Git). Pick a subfolder below for isolated worktrees, or plan here and spawn sub-agents.'
                    : 'Runs directly in this local folder (Git is not required).'
                  : useWorktree
                    ? activeSubpath
                      ? `Isolated git worktree for ${activeSubpath} — sibling repos in ${selectedWorkspace.name} remain readable for reference.`
                      : 'This thread will run on its own branch inside an isolated git worktree.'
                    : 'Runs directly in your local folder, or toggle Isolated worktree to branch off.'}
          </p>
        </div>

        {!isResearch && workspaces.length === 0 ? (
          <Button variant="outline" onClick={onOpenAddRepo}>
            <FolderPlus className="size-4" />
            Add repository
          </Button>
        ) : (
          <>
            <Composer
              value={prompt}
              onChange={setPrompt}
              onSubmit={() => void submit()}
              workspaceId={!isResearch ? selectedWorkspace?.id : undefined}
              workspaceSubpath={!isResearch ? (activeSubpath || undefined) : undefined}
              skills={skills}
              models={pickerModels}
              onOpenSkills={onOpenSkills}
              attachments={attachments}
              onAttachmentsChange={setAttachments}
              voiceEnabled={voiceEnabled}
              voiceLanguage={voiceLanguage}
              submitting={submitting}
              rows={3}
              placeholder={
                isResearch
                  ? 'Ask anything, brainstorm, or start a research discussion…'
                  : 'Ask anything, or leave blank to open an interactive session…'
              }
              toolbar={
                <ModelPickerPopover
                  models={pickerModels}
                  selectedModelId={activeModelId}
                  onSelectModel={handleModelChange}
                  rightLabel="Mode"
                  rightOptions={rightOptions}
                  selectedRightId={activeRightId}
                  onSelectRight={setSelectedRightId}
                  permissionMode={permissionMode}
                  onPermissionModeChange={handlePermissionModeChange}
                  onOpenProviderSetup={onOpenProviderSetup}
                />
              }
            />

            {error && <p className="mt-2 text-xs text-destructive">{error}</p>}

            <div className="mt-2 flex flex-wrap items-center gap-1 text-muted-foreground">
              <RepoSelect
                workspaces={workspaces}
                selected={selectedWorkspace}
                isResearch={isResearch}
                onSelect={(id) => {
                  onSelectWorkspace(id);
                  onSelectSubpath?.('');
                }}
                onAdd={onOpenAddRepo}
              />
              {!isResearch && subRepos.length > 0 && onSelectSubpath && (
                <SubRepoSelect
                  subRepos={subRepos}
                  value={activeSubpath}
                  onChange={onSelectSubpath}
                />
              )}
              {!isResearch && (
                <Button
                  variant="ghost"
                  size="xs"
                  disabled={!isGitRepo}
                  onClick={() => isGitRepo && setUseWorktree((v) => !v)}
                  title={
                    !isGitRepo
                      ? 'Runs directly in this folder (initialize Git to enable isolated worktrees)'
                      : useWorktree
                        ? 'Runs in an isolated git worktree on a new branch (click to switch to Local)'
                        : 'Runs directly in the main project folder (click to switch to Isolated worktree)'
                  }
                  className={cn(
                    isGitRepo && useWorktree
                      ? 'bg-accent/60 text-foreground'
                      : 'text-muted-foreground hover:text-foreground',
                  )}
                >
                  {isGitRepo && useWorktree ? <Split className="size-3.5" /> : <Folder className="size-3.5" />}
                  {isGitRepo && useWorktree ? 'Isolated worktree' : 'Local'}
                </Button>
              )}
              <div className="ml-auto flex items-center gap-1">
                {!isResearch && isGitRepo && useWorktree && (
                  <BranchSelect
                    branches={branches}
                    value={branches.includes(baseBranch) ? baseBranch : 'HEAD'}
                    onChange={setBaseBranch}
                  />
                )}
                <PermissionPickerPopover
                  value={permissionMode}
                  onChange={handlePermissionModeChange}
                />
              </div>
            </div>
          </>
        )}
      </div>
    </div>
  );
}

function BranchSelect({
  branches,
  value,
  onChange,
}: {
  branches: string[];
  value: string;
  onChange: (branch: string) => void;
}) {
  const { open, setOpen, ref } = usePopover();
  return (
    <div ref={ref} className="relative">
      <Button
        variant="ghost"
        size="xs"
        onClick={() => setOpen((v) => !v)}
        title="Base branch"
        aria-haspopup="listbox"
        aria-expanded={open}
        className="max-w-[160px] text-muted-foreground hover:text-foreground"
      >
        <GitBranch className="size-3.5 shrink-0" />
        <span className="truncate font-mono">{value}</span>
        <ChevronDown className="size-3 shrink-0 opacity-70" />
      </Button>
      {open && (
        <div
          role="listbox"
          aria-label="Base branch"
          className="absolute right-0 top-full z-50 mt-1 max-h-60 w-52 overflow-y-auto rounded-lg border border-border bg-popover p-1 shadow-lg"
        >
          {branches.map((b) => {
            const active = b === value;
            return (
              <button
                key={b}
                type="button"
                role="option"
                aria-selected={active}
                onClick={() => {
                  onChange(b);
                  setOpen(false);
                }}
                className={cn(
                  'flex h-7 w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 text-left font-mono text-[11px]',
                  active
                    ? 'bg-accent text-accent-foreground'
                    : 'text-popover-foreground hover:bg-accent/60',
                )}
              >
                <span className="truncate">{b}</span>
                {active && <Check className="size-3.5 shrink-0" />}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

function RepoSelect({
  workspaces,
  selected,
  isResearch,
  onSelect,
  onAdd,
}: {
  workspaces: Workspace[];
  selected: Workspace | null;
  isResearch: boolean;
  onSelect: (id: string) => void;
  onAdd: () => void;
}) {
  const { open, setOpen, ref } = usePopover();
  return (
    <div ref={ref} className="relative">
      <Button variant="ghost" size="xs" onClick={() => setOpen((v) => !v)} className="text-foreground/90">
        {isResearch ? <Brain className="size-3.5" /> : <Folder className="size-3.5" />}
        {isResearch ? 'Research' : (selected?.name ?? 'Select repository')}
        <ChevronDown className="size-3 text-muted-foreground" />
      </Button>
      {open && (
        <div className="absolute left-0 top-full z-50 mt-1 w-56 rounded-lg border border-border bg-popover p-1 shadow-lg">
          <button
            type="button"
            title="Standalone reasoning & research discussion without a project"
            onClick={() => {
              onSelect(RESEARCH_WORKSPACE_ID);
              setOpen(false);
            }}
            className={cn(
              'flex h-8 w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 text-left text-xs',
              isResearch ? 'bg-accent text-accent-foreground' : 'text-popover-foreground hover:bg-accent/60',
            )}
          >
            <span className="flex min-w-0 items-center gap-2">
              <Brain className="size-3.5 shrink-0 text-muted-foreground" />
              <span className="truncate">Research</span>
            </span>
            <span className="shrink-0 text-[10px] text-muted-foreground">No project</span>
          </button>
          {workspaces.length > 0 && <div className="my-1 h-px bg-border" />}
          {workspaces.map((w) => (
            <button
              key={w.id}
              type="button"
              title={w.repo_path}
              onClick={() => {
                onSelect(w.id);
                setOpen(false);
              }}
              className={cn(
                'flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs',
                !isResearch && w.id === selected?.id ? 'bg-accent text-accent-foreground' : 'text-popover-foreground hover:bg-accent/60',
              )}
            >
              <Folder className="size-3.5 shrink-0 text-muted-foreground" />
              <span className="truncate">{w.name}</span>
            </button>
          ))}
          <div className="my-1 h-px bg-border" />
          <button
            type="button"
            onClick={() => {
              setOpen(false);
              onAdd();
            }}
            className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs text-muted-foreground hover:bg-accent/60 hover:text-foreground"
          >
            <FolderPlus className="size-3.5" />
            Add repository…
          </button>
        </div>
      )}
    </div>
  );
}

function SubRepoSelect({
  subRepos,
  value,
  onChange,
}: {
  subRepos: string[];
  value: string;
  onChange: (subpath: string) => void;
}) {
  const { open, setOpen, ref } = usePopover();
  return (
    <div ref={ref} className="relative">
      <Button
        variant="ghost"
        size="xs"
        onClick={() => setOpen((v) => !v)}
        className={cn(value ? 'bg-accent/60 text-foreground' : 'text-muted-foreground hover:text-foreground')}
        title="Target subfolder repository"
      >
        <span className="font-mono text-[11px]">{value ? `/ ${value}` : '/ root'}</span>
        <ChevronDown className="size-3 text-muted-foreground" />
      </Button>
      {open && (
        <div className="absolute left-0 top-full z-50 mt-1 w-48 rounded-lg border border-border bg-popover p-1 shadow-lg">
          <button
            type="button"
            onClick={() => {
              onChange('');
              setOpen(false);
            }}
            className={cn(
              'flex h-7 w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 text-left text-xs',
              !value ? 'bg-accent text-accent-foreground' : 'text-popover-foreground hover:bg-accent/60',
            )}
          >
            <span className="truncate">Parent root (plan)</span>
            {!value && <Check className="size-3.5 shrink-0" />}
          </button>
          <div className="my-1 h-px bg-border" />
          {subRepos.map((sub) => {
            const active = sub === value;
            return (
              <button
                key={sub}
                type="button"
                onClick={() => {
                  onChange(sub);
                  setOpen(false);
                }}
                className={cn(
                  'flex h-7 w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 text-left font-mono text-[11px]',
                  active
                    ? 'bg-accent text-accent-foreground'
                    : 'text-popover-foreground hover:bg-accent/60',
                )}
              >
                <span className="truncate">{sub}</span>
                {active && <Check className="size-3.5 shrink-0" />}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
