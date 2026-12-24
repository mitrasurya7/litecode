import { useCallback, useEffect, useRef, useState } from 'react';
import {
  CheckCircle2,
  CircleAlert,
  FileDiff,
  Folder,
  GitBranch,
  GitPullRequestArrow,
  Globe,
  PanelLeftOpen,
  PanelRight,
  SquareTerminal,
  X,
} from 'lucide-react';
import { api } from './api';
import { OpenInIDEMenu } from './components/OpenInIDEMenu';
import { Badge } from './components/ui/badge';
import { Button } from './components/ui/button';
import { Dialog } from './components/ui/dialog';
import { Input, Separator } from './components/ui/input';
import { usePrefs } from './lib/prefs';
import { cn } from './lib/utils';
import { AcpAccountModal } from './features/AcpAccountModal';
import { AcpChatPanel } from './features/AcpChatPanel';
import { BrowserPanel } from './features/BrowserPanel';
import { DiffViewer } from './features/DiffViewer';
import { FileViewer } from './features/FileViewer';
import { InspectorPanel } from './features/InspectorPanel';
import { NewThreadComposer } from './features/NewThreadComposer';
import { SettingsDialog } from './features/SettingsDialog';
import { TerminalPanel } from './features/TerminalPanel';
import { ThreadSidebar } from './features/ThreadSidebar';
import type { ACPOption, ACPStatus, Session, SessionStatus, Workspace } from './types/api';

type ActiveTab = 'main' | 'diff' | 'file';

function isAcpSession(session: Session): boolean {
  return /\bacp\b/.test(session.agent_command);
}

export function App() {
  const { prefs, update: updatePrefs, toggleId } = usePrefs();
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [selectedWorkspaceId, setSelectedWorkspaceId] = useState<string | null>(null);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [workingSessionIds, setWorkingSessionIds] = useState<Record<string, boolean>>({});
  const [toast, setToast] = useState<{
    id: number;
    title: string;
    body: string;
    variant: 'success' | 'error';
  } | null>(null);
  const notifyAudioRef = useRef<HTMLAudioElement | null>(null);
  const toastTimerRef = useRef<number | null>(null);

  const notifyDone = useCallback(
    (title: string, body: string, variant: 'success' | 'error' = 'success') => {
      try {
        if (!notifyAudioRef.current) {
          notifyAudioRef.current = new Audio('/notify.mp3');
        }
        notifyAudioRef.current.currentTime = 0;
        void notifyAudioRef.current.play().catch(() => {});
      } catch {
        // ignore audio playback errors
      }

      setToast({ id: Date.now(), title, body, variant });
      if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
      toastTimerRef.current = window.setTimeout(() => {
        setToast(null);
        toastTimerRef.current = null;
      }, 6000);

      if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
        new Notification(title, { body });
      }
    },
    [],
  );

  useEffect(() => {
    return () => {
      if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
    };
  }, []);
  const [selectedSessionId, setSelectedSessionId] = useState<string | null>(null);
  const [activeTab, setActiveTab] = useState<ActiveTab>('main');
  const [selectedFilePath, setSelectedFilePath] = useState<string | null>(null);
  const [inspectorRefreshTick, setInspectorRefreshTick] = useState(0);
  const [fileExpanded, setFileExpanded] = useState(false);
  const [browserOpen, setBrowserOpen] = useState(false);
  const [browserExpanded, setBrowserExpanded] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [inspectorOpen, setInspectorOpen] = useState(true);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerShellId, setDrawerShellId] = useState<string | null>(null);
  const [creatingPR, setCreatingPR] = useState(false);
  const [initGitPrompt, setInitGitPrompt] = useState<{ name: string; repoPath: string } | null>(null);
  const [initGitBusy, setInitGitBusy] = useState(false);
  const [deleteTargetId, setDeleteTargetId] = useState<string | null>(null);
  const [prDialogOpen, setPrDialogOpen] = useState(false);
  const [prTitle, setPrTitle] = useState('');
  const [showManualAdd, setShowManualAdd] = useState(false);
  const [pickingFolder, setPickingFolder] = useState(false);
  const [repoError, setRepoError] = useState<string | null>(null);
  const [acpStatus, setAcpStatus] = useState<ACPStatus | null>(null);
  const [acpModels, setAcpModels] = useState<ACPOption[]>([]);
  const [acpModes, setAcpModes] = useState<ACPOption[]>([]);
  const [showAccountModal, setShowAccountModal] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const prevStatusesRef = useRef<Map<string, SessionStatus>>(new Map());

  const loadWorkspaces = useCallback(async () => {
    try {
      const list = await api.listWorkspaces();
      setWorkspaces(list);
      setSelectedWorkspaceId((prev) =>
        prev && list.some((w) => w.id === prev) ? prev : (list[0]?.id ?? null),
      );
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load repositories');
    }
  }, []);

  const loadAllSessions = useCallback(async () => {
    try {
      const list = await api.listSessions();
      setSessions(list);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load threads');
    }
  }, []);

  const loadACPStatus = useCallback(async () => {
    try {
      const s = await api.getACPStatus();
      setAcpStatus(s);
    } catch {
      // ignore if backend unavailable
    }
    try {
      const m = await api.getACPModels();
      setAcpModels(m.models ?? []);
      setAcpModes(m.modes ?? []);
    } catch {
      // ignore if backend unavailable
    }
  }, []);

  useEffect(() => {
    void loadWorkspaces();
    void loadAllSessions();
    void loadACPStatus();
  }, [loadWorkspaces, loadAllSessions, loadACPStatus]);

  // Update browser tab title and notify on session completion/error transitions.
  useEffect(() => {
    const runningCount = sessions.filter((s) => s.status === 'running').length;
    document.title = runningCount > 0 ? `(${runningCount} running) LiteCode` : 'LiteCode';

    const prev = prevStatusesRef.current;
    const next = new Map<string, SessionStatus>();
    for (const s of sessions) {
      next.set(s.id, s.status);
      const oldStatus = prev.get(s.id);
      if (oldStatus === 'running' && (s.status === 'completed' || s.status === 'error')) {
        notifyDone(
          s.status === 'error' ? 'Agent stopped with error' : 'Agent finished',
          `${s.title || s.branch_name} (${s.agent_command})`,
          s.status === 'error' ? 'error' : 'success',
        );
      }
    }
    prevStatusesRef.current = next;
  }, [sessions, notifyDone]);

  useEffect(() => {
    if (
      typeof Notification !== 'undefined' &&
      Notification.permission === 'default' &&
      sessions.some((s) => s.status === 'running')
    ) {
      void Notification.requestPermission().catch(() => {});
    }
  }, [sessions]);

  const selectedSession = sessions.find((s) => s.id === selectedSessionId) ?? null;
  const activeWorkspaceId = selectedSession?.workspace_id ?? selectedWorkspaceId;
  const selectedWorkspace = workspaces.find((w) => w.id === activeWorkspaceId) ?? null;

  async function handleCreateWorkspace(name: string, repoPath: string) {
    try {
      const ws = await api.createWorkspace({ name, repo_path: repoPath });
      setWorkspaces((prev) => [ws, ...prev]);
      setSelectedWorkspaceId(ws.id);
      setRepoError(null);
      setError(null);
    } catch (err) {
      const msg = err instanceof Error ? err.message : '';
      if (/not a git repository/i.test(msg)) {
        setInitGitPrompt({ name, repoPath });
        return;
      }
      throw err;
    }
  }

  async function confirmInitGit() {
    if (!initGitPrompt || initGitBusy) return;
    setInitGitBusy(true);
    try {
      const ws = await api.createWorkspace({
        name: initGitPrompt.name,
        repo_path: initGitPrompt.repoPath,
        init_git: true,
      });
      setWorkspaces((prev) => [ws, ...prev]);
      setSelectedWorkspaceId(ws.id);
      setInitGitPrompt(null);
      setRepoError(null);
      setError(null);
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Failed to initialize Git repository';
      setError(msg);
      setRepoError(msg);
      setInitGitPrompt(null);
    } finally {
      setInitGitBusy(false);
    }
  }

  async function handleDeleteWorkspace(id: string) {
    await api.deleteWorkspace(id);
    setWorkspaces((prev) => {
      const next = prev.filter((w) => w.id !== id);
      if (selectedWorkspaceId === id) setSelectedWorkspaceId(next[0]?.id ?? null);
      return next;
    });
    setSessions((prev) => prev.filter((s) => s.workspace_id !== id));
    if (selectedSession?.workspace_id === id) {
      setSelectedSessionId(null);
    }
  }

  async function handleLaunchThread(
    workspaceId: string,
    prompt: string,
    agentCommand: string,
    modelId?: string,
    modeId?: string,
    permissionMode?: import('./types/api').PermissionMode,
    useWorktree?: boolean,
  ) {
    const sess = await api.createSession({
      workspace_id: workspaceId,
      title: '',
      agent_command: agentCommand,
      prompt: prompt || undefined,
      model_id: modelId,
      mode_id: modeId,
      permission_mode: permissionMode,
      use_worktree: useWorktree,
    });
    setSessions((prev) => [sess, ...prev]);
    setSelectedWorkspaceId(workspaceId);
    setSelectedSessionId(sess.id);
    setActiveTab('main');
  }

  async function executeDeleteSession(id: string) {
    await api.deleteSession(id);
    setSessions((prev) => prev.filter((s) => s.id !== id));
    if (selectedSessionId === id) {
      setSelectedSessionId(null);
      setDrawerOpen(false);
      setDrawerShellId(null);
      setActiveTab('main');
    }
  }

  async function handleDeleteSession(id: string) {
    if (prefs.confirmDelete) {
      setDeleteTargetId(id);
      return;
    }
    await executeDeleteSession(id);
  }

  async function handleToggleDrawer() {
    if (!selectedSession) return;
    if (drawerOpen) {
      setDrawerOpen(false);
      return;
    }
    try {
      const res = await api.startSessionShell(selectedSession.id);
      setDrawerShellId(res.shell_id);
      setDrawerOpen(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to open terminal drawer');
    }
  }

  function handleCreatePR() {
    if (!selectedSession || creatingPR) return;
    setPrTitle(selectedSession.title || selectedSession.branch_name);
    setPrDialogOpen(true);
  }

  async function confirmCreatePR() {
    if (!selectedSession || creatingPR) return;
    const defaultTitle = selectedSession.title || selectedSession.branch_name;
    setCreatingPR(true);
    setError(null);
    try {
      const res = await api.createSessionPR(selectedSession.id, prTitle.trim() || defaultTitle);
      setPrDialogOpen(false);
      if (res.url && /^https?:\/\//.test(res.url)) {
        window.open(res.url, '_blank', 'noopener,noreferrer');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create PR');
      setPrDialogOpen(false);
    } finally {
      setCreatingPR(false);
    }
  }

  async function handlePickFolder() {
    setPickingFolder(true);
    setRepoError(null);
    setError(null);
    try {
      const res = await api.pickFolder();
      if (res.cancelled || !res.path) return;
      await handleCreateWorkspace('', res.path);
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Failed to open folder picker';
      setRepoError(msg);
      setError(msg);
      setInspectorOpen(true);
      setShowManualAdd(true);
    } finally {
      setPickingFolder(false);
    }
  }

  function handleOpenAddRepo() {
    void handlePickFolder();
  }

  return (
    <div className="flex h-screen w-screen overflow-hidden bg-background text-foreground">
      <div
        aria-hidden={!sidebarOpen}
        className={cn(
          'shrink-0 overflow-hidden transition-[width,opacity] duration-200 ease-[cubic-bezier(0.22,1,0.36,1)]',
          sidebarOpen ? 'w-[268px] opacity-100' : 'pointer-events-none w-0 opacity-0',
        )}
      >
        <ThreadSidebar
          workspaces={workspaces}
          sessions={sessions}
          workingSessionIds={workingSessionIds}
          selectedSessionId={selectedSessionId}
          selectedWorkspaceId={activeWorkspaceId}
          acpStatus={acpStatus}
          pinnedIds={prefs.pinnedIds}
          archivedIds={prefs.archivedIds}
          onTogglePin={(id) => toggleId('pinnedIds', id)}
          onToggleArchive={(id) => toggleId('archivedIds', id)}
          onSelectSession={(s) => {
            setSelectedSessionId(s.id);
            setSelectedWorkspaceId(s.workspace_id);
            setSelectedFilePath(null);
            setDrawerOpen(false);
            setDrawerShellId(null);
            setActiveTab('main');
          }}
          onNewThread={(workspaceId) => {
            if (workspaceId) setSelectedWorkspaceId(workspaceId);
            setSelectedSessionId(null);
            setSelectedFilePath(null);
            setDrawerOpen(false);
            setDrawerShellId(null);
            setActiveTab('main');
          }}
          onDeleteSession={handleDeleteSession}
          onOpenAddRepo={handleOpenAddRepo}
          onOpenAccount={() => setShowAccountModal(true)}
          onOpenSettings={() => setShowSettings(true)}
          onCollapse={() => setSidebarOpen(false)}
        />
      </div>

      <main className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-11 shrink-0 items-center justify-between gap-3 border-b border-border px-3">
          <div className="flex min-w-0 items-center gap-2">
            {!sidebarOpen && (
              <Button variant="ghost" size="icon-sm" title="Show sidebar" onClick={() => setSidebarOpen(true)}>
                <PanelLeftOpen className="size-4" />
              </Button>
            )}
            <h1 className="truncate text-[13px] font-medium">
              {selectedSession ? selectedSession.title || selectedSession.branch_name : 'New thread'}
            </h1>
            {selectedWorkspace && (
              <Badge variant="outline" className="hidden sm:inline-flex">
                <Folder />
                {selectedWorkspace.name}
              </Badge>
            )}
            {selectedSession && (
              <Badge variant="outline" className="hidden font-mono md:inline-flex">
                <GitBranch />
                {selectedSession.branch_name}
              </Badge>
            )}
          </div>

          <div className="flex shrink-0 items-center gap-1">
            {(selectedSession || selectedWorkspace) && (
              <OpenInIDEMenu
                path={selectedSession?.worktree_path ?? selectedWorkspace!.repo_path}
                onError={setError}
              />
            )}
            {selectedSession && (
              <>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={creatingPR}
                  onClick={() => void handleCreatePR()}
                  title="Commit, push & open a GitHub PR"
                  className="hidden xl:inline-flex"
                >
                  <GitPullRequestArrow className="size-3.5" />
                  {creatingPR ? 'Creating…' : 'Create PR'}
                </Button>
                <Separator vertical className="mx-1 hidden xl:block" />
                {isAcpSession(selectedSession) && (
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    title="Toggle terminal drawer"
                    aria-pressed={drawerOpen}
                    onClick={() => void handleToggleDrawer()}
                    className={cn(drawerOpen && 'bg-accent text-foreground')}
                  >
                    <SquareTerminal className="size-4" />
                  </Button>
                )}
                <Button
                  variant="ghost"
                  size="icon-sm"
                  title={activeTab === 'diff' ? 'Back to thread' : 'Review diff & merge'}
                  aria-pressed={activeTab === 'diff'}
                  onClick={() => setActiveTab((t) => (t === 'diff' ? 'main' : 'diff'))}
                  className={cn(activeTab === 'diff' && 'bg-accent text-foreground')}
                >
                  <FileDiff className="size-4" />
                </Button>
              </>
            )}
            <Button
              variant="ghost"
              size="icon-sm"
              title={browserOpen ? 'Close built-in browser' : 'Open built-in browser'}
              aria-pressed={browserOpen}
              onClick={() => {
                setBrowserOpen((v) => {
                  const next = !v;
                  if (next) {
                    setSelectedFilePath(null);
                    setFileExpanded(false);
                  } else {
                    setBrowserExpanded(false);
                  }
                  return next;
                });
              }}
              className={cn(browserOpen && 'bg-accent text-foreground')}
            >
              <Globe className="size-4" />
            </Button>
            <Button
              variant="ghost"
              size="icon-sm"
              title="Toggle context panel"
              aria-pressed={inspectorOpen}
              onClick={() => setInspectorOpen((v) => !v)}
              className={cn('hidden lg:inline-flex', inspectorOpen && 'text-foreground')}
            >
              <PanelRight className="size-4" />
            </Button>
          </div>
        </header>

        {error && (
          <div className="flex items-center justify-between gap-3 border-b border-destructive/20 bg-destructive/10 px-4 py-1.5 text-xs text-destructive">
            <span className="truncate">{error}</span>
            <Button variant="ghost" size="icon-xs" title="Dismiss" onClick={() => setError(null)} className="text-destructive">
              <X className="size-3.5" />
            </Button>
          </div>
        )}

        {selectedSession ? (
          <div className="flex min-h-0 flex-1">
            {/* Keep chat/terminal mounted and visible while viewing a file or browser side-by-side */}
            <div
              className={cn(
                'flex min-h-0 min-w-0 flex-col',
                (selectedFilePath && fileExpanded) || (browserOpen && browserExpanded) ? 'hidden' : 'flex-1',
              )}
            >
              {activeTab === 'diff' ? (
                <DiffViewer
                  session={selectedSession}
                  defaultCleanup={prefs.autoPrune}
                  onMerged={async (cleaned) => {
                    if (cleaned) {
                      setSessions((prev) => prev.filter((s) => s.id !== selectedSession.id));
                      setSelectedSessionId(null);
                      setSelectedFilePath(null);
                      setActiveTab('main');
                    } else {
                      await loadAllSessions();
                    }
                  }}
                  onDiscarded={async () => {
                    setSessions((prev) => prev.filter((s) => s.id !== selectedSession.id));
                    setSelectedSessionId(null);
                    setSelectedFilePath(null);
                    setActiveTab('main');
                  }}
                />
              ) : isAcpSession(selectedSession) ? (
                <AcpChatPanel
                  session={selectedSession}
                  acpModels={acpModels}
                  workspacePath={selectedWorkspace?.repo_path}
                  defaultPermissionMode={prefs.defaultPermissionMode}
                  onPermissionModeChange={(mode) => updatePrefs({ defaultPermissionMode: mode })}
                  onOpenFile={(path) => {
                    setBrowserOpen(false);
                    setBrowserExpanded(false);
                    setSelectedFilePath(path);
                  }}
                  onWorkingChange={(working) =>
                    setWorkingSessionIds((prev) =>
                      prev[selectedSession.id] === working
                        ? prev
                        : { ...prev, [selectedSession.id]: working },
                    )
                  }
                  onTurnDone={(durationSec) => {
                    setInspectorRefreshTick((t) => t + 1);
                    const label = selectedSession.title || selectedSession.branch_name;
                    const suffix =
                      durationSec !== null
                        ? durationSec < 60
                          ? ` · ${durationSec}s`
                          : ` · ${Math.floor(durationSec / 60)}m ${durationSec % 60}s`
                        : '';
                    notifyDone('Agent finished', `${label}${suffix}`, 'success');
                  }}
                  onStreamClosed={() => void loadAllSessions()}
                />
              ) : (
                <TerminalPanel session={selectedSession} onStreamClosed={() => void loadAllSessions()} />
              )}
            </div>

            {selectedFilePath && (
              <div
                className={cn(
                  'flex min-h-0 min-w-0 flex-col border-l border-border',
                  fileExpanded ? 'flex-1 border-l-0' : 'w-[54%] max-w-[920px] min-w-[380px] shrink-0',
                )}
              >
                <FileViewer
                  session={selectedSession}
                  workspaceName={selectedWorkspace?.name}
                  path={selectedFilePath}
                  expanded={fileExpanded}
                  onToggleExpand={() => setFileExpanded((v) => !v)}
                  onSelectPath={setSelectedFilePath}
                  onError={setError}
                  onClose={() => {
                    setSelectedFilePath(null);
                    setFileExpanded(false);
                  }}
                />
              </div>
            )}

            {browserOpen && !selectedFilePath && (
              <div
                className={cn(
                  'flex min-h-0 min-w-0 flex-col border-l border-border',
                  browserExpanded ? 'flex-1 border-l-0' : 'w-[54%] max-w-[920px] min-w-[380px] shrink-0',
                )}
              >
                <BrowserPanel
                  expanded={browserExpanded}
                  onToggleExpand={() => setBrowserExpanded((v) => !v)}
                  onClose={() => {
                    setBrowserOpen(false);
                    setBrowserExpanded(false);
                  }}
                />
              </div>
            )}
          </div>
        ) : (
          <div className="flex min-h-0 flex-1">
            <div
              className={cn(
                'flex min-h-0 min-w-0 flex-col',
                browserOpen && browserExpanded ? 'hidden' : 'flex-1',
              )}
            >
              <NewThreadComposer
                workspaces={workspaces}
                selectedWorkspace={selectedWorkspace}
                acpModels={acpModels}
                acpModes={acpModes}
                defaultModelId={prefs.defaultModelId}
                defaultBaseBranch={prefs.defaultBaseBranch}
                defaultPermissionMode={prefs.defaultPermissionMode}
                onPermissionModeChange={(mode) => updatePrefs({ defaultPermissionMode: mode })}
                onSelectWorkspace={setSelectedWorkspaceId}
                onLaunch={handleLaunchThread}
                onOpenAddRepo={handleOpenAddRepo}
              />
            </div>

            {browserOpen && (
              <div
                className={cn(
                  'flex min-h-0 min-w-0 flex-col border-l border-border',
                  browserExpanded ? 'flex-1 border-l-0' : 'w-[54%] max-w-[920px] min-w-[380px] shrink-0',
                )}
              >
                <BrowserPanel
                  expanded={browserExpanded}
                  onToggleExpand={() => setBrowserExpanded((v) => !v)}
                  onClose={() => {
                    setBrowserOpen(false);
                    setBrowserExpanded(false);
                  }}
                />
              </div>
            )}
          </div>
        )}

        {selectedSession && isAcpSession(selectedSession) && drawerOpen && drawerShellId && (
          <div className="flex h-56 shrink-0 flex-col border-t border-border">
            <div className="flex h-7 shrink-0 items-center justify-between border-b border-border bg-card px-3 text-[11px] text-muted-foreground">
              <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
                <SquareTerminal className="size-3" />
                Terminal
              </span>
              <Button variant="ghost" size="icon-xs" title="Close terminal" onClick={() => setDrawerOpen(false)}>
                <X className="size-3" />
              </Button>
            </div>
            <TerminalPanel
              session={{
                ...selectedSession,
                id: drawerShellId,
                agent_command: 'sh',
                status: 'running',
              }}
              onStreamClosed={() => setDrawerOpen(false)}
            />
          </div>
        )}
      </main>

      <div
        aria-hidden={!inspectorOpen || Boolean(selectedFilePath) || browserOpen}
        className={cn(
          'hidden shrink-0 overflow-hidden transition-[width,opacity] duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] lg:block',
          inspectorOpen && !selectedFilePath && !browserOpen
            ? 'w-[296px] opacity-100'
            : 'pointer-events-none w-0 opacity-0',
        )}
      >
        <InspectorPanel
          workspaces={workspaces}
          selectedWorkspace={selectedWorkspace}
          selectedSession={selectedSession}
          selectedFilePath={selectedFilePath}
          refreshTick={inspectorRefreshTick}
          showManualAdd={showManualAdd}
          pickingFolder={pickingFolder}
          repoError={repoError}
          onToggleManualAdd={setShowManualAdd}
          onPickFolder={handlePickFolder}
          onSelectWorkspace={(id) => {
            setSelectedWorkspaceId(id);
            setSelectedSessionId(null);
            setSelectedFilePath(null);
            setFileExpanded(false);
          }}
          onCreateWorkspace={handleCreateWorkspace}
          onDeleteWorkspace={handleDeleteWorkspace}
          onReviewDiff={() => {
            setActiveTab('diff');
          }}
          onOpenFile={(path) => {
            setBrowserOpen(false);
            setBrowserExpanded(false);
            setSelectedFilePath(path);
          }}
        />
      </div>
      {showAccountModal && (
        <AcpAccountModal
          status={acpStatus}
          onClose={() => setShowAccountModal(false)}
          onRefresh={loadACPStatus}
        />
      )}
      {showSettings && (
        <SettingsDialog
          acpStatus={acpStatus}
          acpModels={acpModels}
          prefs={prefs}
          onUpdatePrefs={updatePrefs}
          onClose={() => setShowSettings(false)}
          onOpenAccount={() => {
            setShowSettings(false);
            setShowAccountModal(true);
          }}
        />
      )}
      {initGitPrompt && (
        <Dialog
          title="Initialize Git repository?"
          description="This folder is not a Git repository yet. LiteCode needs Git to create isolated worktrees."
          onClose={() => !initGitBusy && setInitGitPrompt(null)}
          className="max-w-md"
        >
          <div className="space-y-4 p-5 text-xs">
            <div className="rounded-md border border-border bg-muted/40 px-3 py-2 font-mono text-[11.5px] break-all text-foreground">
              {initGitPrompt.repoPath}
            </div>
            <p className="text-muted-foreground">
              Runs <code className="font-mono text-foreground">git init</code> and creates an empty initial commit without staging your files.
            </p>
            <div className="flex justify-end gap-2 pt-1">
              <Button variant="outline" size="sm" disabled={initGitBusy} onClick={() => setInitGitPrompt(null)}>
                Cancel
              </Button>
              <Button size="sm" disabled={initGitBusy} onClick={() => void confirmInitGit()}>
                {initGitBusy ? 'Initializing…' : 'Initialize Git'}
              </Button>
            </div>
          </div>
        </Dialog>
      )}
      {deleteTargetId && (
        <Dialog
          title="Delete thread?"
          description="This permanently removes the thread, its isolated git worktree, and its branch."
          onClose={() => setDeleteTargetId(null)}
          compact
          className="max-w-[360px]"
        >
          <div className="flex justify-end gap-2 px-5 pt-3 pb-4">
            <Button variant="ghost" size="sm" onClick={() => setDeleteTargetId(null)}>
              Cancel
            </Button>
            <Button
              size="sm"
              className="bg-red-600 text-white shadow-xs hover:bg-red-500"
              onClick={() => {
                const id = deleteTargetId;
                setDeleteTargetId(null);
                void executeDeleteSession(id);
              }}
            >
              Delete
            </Button>
          </div>
        </Dialog>
      )}
      {prDialogOpen && selectedSession && (
        <Dialog
          title="Create Pull Request"
          description={`Commit changes, push ${selectedSession.branch_name}, and open a GitHub PR via gh CLI.`}
          onClose={() => !creatingPR && setPrDialogOpen(false)}
          className="max-w-md"
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void confirmCreatePR();
            }}
            className="space-y-4 p-5 text-xs"
          >
            <div className="space-y-1.5">
              <label className="text-[11px] font-medium text-muted-foreground">Title</label>
              <Input
                autoFocus
                value={prTitle}
                onChange={(e) => setPrTitle(e.target.value)}
                placeholder="Pull request title"
              />
            </div>
            <div className="flex justify-end gap-2">
              <Button variant="outline" size="sm" disabled={creatingPR} onClick={() => setPrDialogOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" size="sm" disabled={creatingPR}>
                {creatingPR ? 'Creating…' : 'Create PR'}
              </Button>
            </div>
          </form>
        </Dialog>
      )}

      {toast && (
        <div
          key={toast.id}
          role="status"
          aria-live="polite"
          className={cn(
            'fixed right-4 top-14 z-50 flex w-[320px] items-start gap-2.5 rounded-xl border bg-popover p-3.5 text-popover-foreground shadow-xl',
            toast.variant === 'error' ? 'border-destructive/40' : 'border-border',
          )}
        >
          {toast.variant === 'error' ? (
            <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" />
          ) : (
            <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />
          )}
          <div className="min-w-0 flex-1">
            <div className="text-[12.5px] font-medium text-foreground">{toast.title}</div>
            <p className="mt-0.5 truncate text-[11.5px] text-muted-foreground">{toast.body}</p>
          </div>
          <button
            type="button"
            aria-label="Dismiss notification"
            onClick={() => setToast(null)}
            className="rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground"
          >
            <X className="size-3.5" />
          </button>
        </div>
      )}
    </div>
  );
}

export default App;
