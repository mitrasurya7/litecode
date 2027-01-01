import { useCallback, useEffect, useRef, useState, type PointerEvent } from 'react';
import {
  ArrowUpLeft,
  Brain,
  CheckCircle2,
  CircleAlert,
  ExternalLink,
  FileDiff,
  Folder,
  GitBranch,
  GitFork,
  GitPullRequestArrow,
  Globe,
  Loader2,
  Maximize2,
  Minimize2,
  PanelLeftOpen,
  PanelRight,
  Plus,
  Send,
  ShieldAlert,
  Sparkles,
  SquareTerminal,
  X,
} from 'lucide-react';
import { api, getApiRemoteHost, setApiRemoteHost } from './api';
import { ContextMenu } from './components/ContextMenu';
import { OpenInIDEMenu } from './components/OpenInIDEMenu';
import { SessionExtrasMenu } from './components/SessionExtrasMenu';
import { SplashScreen } from './components/SplashScreen';
import { Badge } from './components/ui/badge';
import { Button } from './components/ui/button';
import { Dialog } from './components/ui/dialog';
import { Input, Separator } from './components/ui/input';
import { Select } from './components/ui/select';
import { GlobalTooltipHost, Tooltip } from './components/ui/tooltip';
import { usePrefs } from './lib/prefs';
import { useAppLifecycle } from './hooks/useAppLifecycle';
import { cn } from './lib/utils';
import { AcpAccountModal } from './features/AcpAccountModal';
import { AcpChatPanel } from './features/AcpChatPanel';
import { BrowserPanel, type BrowserCommand } from './features/BrowserPanel';
import { type BrowserPanelAction } from './features/AcpChatPanel';
import { DiffViewer } from './features/DiffViewer';
import { FileViewer } from './features/FileViewer';
import { InspectorPanel } from './features/InspectorPanel';
import { NewThreadComposer } from './features/NewThreadComposer';
import { SettingsDialog, type SettingsSection } from './features/SettingsDialog';
import { SkillsModal } from './features/SkillsModal';
import { SubagentModal } from './features/SubagentModal';
import { TerminalPanel } from './features/TerminalPanel';
import { ThreadSidebar } from './features/ThreadSidebar';
import {
  isResearchWorkspace,
  RESEARCH_WORKSPACE_ID,
  type ACPOption,
  type ACPStatus,
  type CreateSubagentRequest,
  type IDEInfo,
  type ProviderInfo,
  type RemoteHost,
  type Session,
  type SessionShell,
  type SessionStatus,
  type ShellInfo,
  type Skill,
  type SkillTemplate,
  type UpdateStatus,
  type Workspace,
} from './types/api';

type ActiveTab = 'main' | 'diff' | 'file';

const DEFAULT_SPLIT_PCT = 54;
const SPLIT_STORAGE_KEY = 'litecode:split-pane-pct';
const MIN_SPLIT_PCT = 25;
const MAX_SPLIT_PCT = 80;
const MIN_PANE_PX = 260;

const DEFAULT_DRAWER_HEIGHT_PX = 224;
const DRAWER_STORAGE_KEY = 'litecode:terminal-drawer-height';
const MIN_DRAWER_HEIGHT_PX = 120;
const MAX_DRAWER_HEIGHT_PX = 720;

function loadDrawerHeight(): number {
  try {
    const raw = Number(localStorage.getItem(DRAWER_STORAGE_KEY));
    if (Number.isFinite(raw) && raw >= MIN_DRAWER_HEIGHT_PX && raw <= MAX_DRAWER_HEIGHT_PX) return raw;
  } catch {
    // ignore storage errors
  }
  return DEFAULT_DRAWER_HEIGHT_PX;
}

function saveDrawerHeight(px: number): void {
  try {
    localStorage.setItem(DRAWER_STORAGE_KEY, String(Math.round(px)));
  } catch {
    // ignore storage errors
  }
}

function loadSplitPct(): number {
  try {
    const raw = Number(localStorage.getItem(SPLIT_STORAGE_KEY));
    if (Number.isFinite(raw) && raw >= MIN_SPLIT_PCT && raw <= MAX_SPLIT_PCT) return raw;
  } catch {
    // ignore storage errors
  }
  return DEFAULT_SPLIT_PCT;
}

function saveSplitPct(pct: number): void {
  try {
    localStorage.setItem(SPLIT_STORAGE_KEY, String(Math.round(pct * 10) / 10));
  } catch {
    // ignore storage errors
  }
}

function SplitResizeHandle({
  value,
  onChange,
  onCommit,
}: {
  value: number;
  onChange: (pct: number) => void;
  onCommit: (pct: number) => void;
}) {
  const cleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => () => cleanupRef.current?.(), []);

  const startDrag = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const container = e.currentTarget.parentElement;
    if (!container) return;
    e.preventDefault();
    const el = e.currentTarget;
    el.setPointerCapture(e.pointerId);
    const prevCursor = document.body.style.cursor;
    const prevSelect = document.body.style.userSelect;
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';
    let lastPct = value;
    let active = true;

    const onMove = (ev: globalThis.PointerEvent) => {
      const rect = container.getBoundingClientRect();
      if (rect.width <= 0) return;
      const rawPx = rect.right - ev.clientX;
      const minPx = Math.min(MIN_PANE_PX, rect.width * 0.25);
      const maxPx = Math.max(minPx, rect.width - minPx);
      const clampedPx = Math.min(maxPx, Math.max(minPx, rawPx));
      lastPct = Math.min(MAX_SPLIT_PCT, Math.max(MIN_SPLIT_PCT, (clampedPx / rect.width) * 100));
      onChange(lastPct);
    };

    const cleanup = () => {
      if (!active) return;
      active = false;
      el.removeEventListener('pointermove', onMove);
      el.removeEventListener('pointerup', onUp);
      el.removeEventListener('pointercancel', onUp);
      document.body.style.cursor = prevCursor;
      document.body.style.userSelect = prevSelect;
      cleanupRef.current = null;
    };

    const onUp = (ev: globalThis.PointerEvent) => {
      try {
        el.releasePointerCapture(ev.pointerId);
      } catch {
        // ignore if already released
      }
      cleanup();
      onCommit(lastPct);
    };

    cleanupRef.current = cleanup;
    el.addEventListener('pointermove', onMove);
    el.addEventListener('pointerup', onUp);
    el.addEventListener('pointercancel', onUp);
  };

  const step = (next: number) => {
    const clamped = Math.min(MAX_SPLIT_PCT, Math.max(MIN_SPLIT_PCT, next));
    onChange(clamped);
    onCommit(clamped);
  };

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize side panel"
      aria-valuemin={MIN_SPLIT_PCT}
      aria-valuemax={MAX_SPLIT_PCT}
      aria-valuenow={Math.round(value)}
      tabIndex={0}
      title="Drag to resize (double-click to reset)"
      onPointerDown={startDrag}
      onDoubleClick={() => step(DEFAULT_SPLIT_PCT)}
      onKeyDown={(e) => {
        if (e.key === 'ArrowLeft') {
          e.preventDefault();
          step(value + 2);
        } else if (e.key === 'ArrowRight') {
          e.preventDefault();
          step(value - 2);
        }
      }}
      className="relative w-px shrink-0 cursor-col-resize bg-border transition-colors before:absolute before:inset-y-0 before:-left-1.5 before:-right-1.5 before:z-20 before:content-[''] hover:bg-primary/60 active:bg-primary focus-visible:bg-primary focus-visible:outline-none"
    />
  );
}

function DrawerResizeHandle({
  value,
  onChange,
  onCommit,
}: {
  value: number;
  onChange: (px: number) => void;
  onCommit: (px: number) => void;
}) {
  const cleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => () => cleanupRef.current?.(), []);

  const clampHeight = (px: number, containerHeight?: number) => {
    const maxPx = containerHeight
      ? Math.max(MIN_DRAWER_HEIGHT_PX, Math.min(MAX_DRAWER_HEIGHT_PX, Math.floor(containerHeight * 0.75)))
      : MAX_DRAWER_HEIGHT_PX;
    return Math.min(maxPx, Math.max(MIN_DRAWER_HEIGHT_PX, Math.round(px)));
  };

  const startDrag = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const container = e.currentTarget.parentElement?.parentElement;
    if (!container) return;
    e.preventDefault();
    const el = e.currentTarget;
    el.setPointerCapture(e.pointerId);
    const prevCursor = document.body.style.cursor;
    const prevSelect = document.body.style.userSelect;
    document.body.style.cursor = 'row-resize';
    document.body.style.userSelect = 'none';
    let lastPx = value;
    let active = true;

    const onMove = (ev: globalThis.PointerEvent) => {
      const rect = container.getBoundingClientRect();
      if (rect.height <= 0) return;
      lastPx = clampHeight(rect.bottom - ev.clientY, rect.height);
      onChange(lastPx);
    };

    const cleanup = () => {
      if (!active) return;
      active = false;
      el.removeEventListener('pointermove', onMove);
      el.removeEventListener('pointerup', onUp);
      el.removeEventListener('pointercancel', onUp);
      document.body.style.cursor = prevCursor;
      document.body.style.userSelect = prevSelect;
      cleanupRef.current = null;
    };

    const onUp = (ev: globalThis.PointerEvent) => {
      try {
        el.releasePointerCapture(ev.pointerId);
      } catch {
        // ignore if already released
      }
      cleanup();
      onCommit(lastPx);
    };

    cleanupRef.current = cleanup;
    el.addEventListener('pointermove', onMove);
    el.addEventListener('pointerup', onUp);
    el.addEventListener('pointercancel', onUp);
  };

  const step = (next: number) => {
    const clamped = clampHeight(next);
    onChange(clamped);
    onCommit(clamped);
  };

  return (
    <div
      role="separator"
      aria-orientation="horizontal"
      aria-label="Resize terminal drawer"
      aria-valuemin={MIN_DRAWER_HEIGHT_PX}
      aria-valuemax={MAX_DRAWER_HEIGHT_PX}
      aria-valuenow={Math.round(value)}
      tabIndex={0}
      title="Drag to resize (double-click to reset)"
      onPointerDown={startDrag}
      onDoubleClick={() => step(DEFAULT_DRAWER_HEIGHT_PX)}
      onKeyDown={(e) => {
        if (e.key === 'ArrowUp') {
          e.preventDefault();
          step(value + 24);
        } else if (e.key === 'ArrowDown') {
          e.preventDefault();
          step(value - 24);
        }
      }}
      className="relative h-px shrink-0 cursor-row-resize bg-border transition-colors before:absolute before:inset-x-0 before:-top-1.5 before:-bottom-1.5 before:z-20 before:content-[''] hover:bg-primary/60 active:bg-primary focus-visible:bg-primary focus-visible:outline-none"
    />
  );
}

function isAcpSession(session: Session): boolean {
  return /\bacp\b|\bapp-server\b|\bstream-json\b|^openai-api:/.test(session.agent_command);
}

function isSessionWorking(session: Session, workingSessionIds: Record<string, boolean>): boolean {
  if (workingSessionIds[session.id] !== undefined) {
    return workingSessionIds[session.id];
  }
  if (session.is_working !== undefined) {
    return session.is_working;
  }
  return session.status === 'running';
}

export function App() {
  const [closeConfirmCount, setCloseConfirmCount] = useState<number | null>(null);
  const [quitting, setQuitting] = useState(false);
  const quittingRef = useRef(false);
  const handleCloseConfirm = useCallback((count: number) => {
    setCloseConfirmCount(count);
  }, []);
  useAppLifecycle(handleCloseConfirm);
  const { prefs, update: updatePrefs, toggleId } = usePrefs();
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [selectedWorkspaceId, setSelectedWorkspaceId] = useState<string | null>(null);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [workingSessionIds, setWorkingSessionIds] = useState<Record<string, boolean>>({});
  const [toast, setToast] = useState<{
    id: number;
    title: string;
    body: string;
    variant: 'success' | 'error' | 'warning';
    sessionId?: string;
  } | null>(null);
  const notifyAudioRef = useRef<HTMLAudioElement | null>(null);
  const toastTimerRef = useRef<number | null>(null);
  const notifiedApprovalsRef = useRef<Map<string, string>>(new Map());
  const prevApprovalsRef = useRef<Map<string, string>>(new Map());

  const notifyDone = useCallback(
    (
      title: string,
      body: string,
      variant: 'success' | 'error' | 'warning' = 'success',
      sessionId?: string,
    ) => {
      if (prefs.notificationSound) {
        try {
          if (!notifyAudioRef.current) {
            notifyAudioRef.current = new Audio('/notify.mp3');
          }
          notifyAudioRef.current.currentTime = 0;
          void notifyAudioRef.current.play().catch(() => {});
        } catch {
          // ignore audio playback errors
        }
      }

      setToast({ id: Date.now(), title, body, variant, sessionId });
      if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
      toastTimerRef.current = window.setTimeout(
        () => {
          setToast(null);
          toastTimerRef.current = null;
        },
        variant === 'warning' ? 9000 : 6000,
      );

      if (
        document.hidden &&
        typeof Notification !== 'undefined' &&
        Notification.permission === 'granted'
      ) {
        const cleanBody = body.length > 80 ? `${body.slice(0, 77).trimEnd()}…` : body;
        const notif = new Notification(title, {
          body: cleanBody,
          icon: '/favicon.png',
          silent: !prefs.notificationSound,
          tag: variant === 'warning' ? `litecode-approval-${sessionId ?? 'active'}` : 'litecode-agent-status',
        });
        notif.onclick = () => {
          window.focus();
          if (sessionId) {
            setSelectedSessionId(sessionId);
            setActiveTab('main');
          }
          notif.close();
        };
      }
    },
    [prefs.notificationSound],
  );

  const notifyApprovalForSession = useCallback(
    (session: Session, approvalTitle: string) => {
      const normalized = approvalTitle.trim() || 'Approval required';
      if (notifiedApprovalsRef.current.get(session.id) === normalized) return;
      notifiedApprovalsRef.current.set(session.id, normalized);
      prevApprovalsRef.current.set(session.id, normalized);
      const label = session.role
        ? `${session.role} · ${session.title || session.branch_name}`
        : session.title || session.branch_name;
      notifyDone('Approval required', `${label} — ${normalized}`, 'warning', session.id);
    },
    [notifyDone],
  );

  useEffect(() => {
    const onFullscreenChange = () => {
      setIsFullscreen(Boolean(document.fullscreenElement));
    };
    document.addEventListener('fullscreenchange', onFullscreenChange);
    return () => document.removeEventListener('fullscreenchange', onFullscreenChange);
  }, []);

  async function handleToggleFullscreen() {
    try {
      if (document.fullscreenElement) {
        await document.exitFullscreen();
      } else {
        await document.documentElement.requestFullscreen();
      }
    } catch {
      // ignore if browser blocks or does not support Fullscreen API
    }
  }

  useEffect(() => {
    return () => {
      if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
    };
  }, []);
  const [selectedSessionId, setSelectedSessionId] = useState<string | null>(null);
  const [selectedSubpath, setSelectedSubpath] = useState<string>('');
  const selectedSessionIdRef = useRef<string | null>(null);
  selectedSessionIdRef.current = selectedSessionId;
  const [activeTab, setActiveTab] = useState<ActiveTab>('main');
  const [selectedFilePath, setSelectedFilePath] = useState<string | null>(null);
  const [inspectorRefreshTick, setInspectorRefreshTick] = useState(0);
  const [fileExpanded, setFileExpanded] = useState(false);
  const [browserOpen, setBrowserOpen] = useState(false);
  const [browserExpanded, setBrowserExpanded] = useState(false);
  const [browserCommand, setBrowserCommand] = useState<BrowserCommand | null>(null);
  const browserCommandIdRef = useRef(0);

  const handleBrowserCommand = useCallback((cmd: BrowserPanelAction) => {
    if (cmd.action === 'close') {
      setBrowserOpen(false);
      setBrowserExpanded(false);
      setBrowserCommand(null);
      return;
    }
    setSelectedFilePath(null);
    setFileExpanded(false);
    setBrowserOpen(true);
    if (cmd.action !== 'open') {
      const id = ++browserCommandIdRef.current;
      setBrowserCommand({ ...cmd, id } as BrowserCommand);
    }
  }, []);
  const [splitPct, setSplitPct] = useState<number>(loadSplitPct);
  const [drawerHeight, setDrawerHeight] = useState<number>(loadDrawerHeight);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [inspectorOpen, setInspectorOpen] = useState(true);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerShells, setDrawerShells] = useState<Array<SessionShell & { restartKey: number }>>([]);
  const [activeShellId, setActiveShellId] = useState<string | null>(null);
  const restartingShellIdsRef = useRef<Set<string>>(new Set());
  const [localShells, setLocalShells] = useState<ShellInfo[]>([]);
  const [localTerminals, setLocalTerminals] = useState<IDEInfo[]>([]);
  const [selectedShell, setSelectedShell] = useState<string>(() => {
    try {
      return localStorage.getItem('litecode:preferred-shell') ?? '';
    } catch {
      return '';
    }
  });
  const [creatingPR, setCreatingPR] = useState(false);
  const [deleteTargetId, setDeleteTargetId] = useState<string | null>(null);
  const [subagentParent, setSubagentParent] = useState<Session | null>(null);
  const [reportingToParent, setReportingToParent] = useState(false);
  const [prDialogOpen, setPrDialogOpen] = useState(false);
  const [prTitle, setPrTitle] = useState('');
  const [generatingPRTitle, setGeneratingPRTitle] = useState(false);
  const [prError, setPrError] = useState<string | null>(null);
  const [ghStatus, setGhStatus] = useState<{
    installed: boolean;
    authenticated: boolean;
    provider?: 'github' | 'gitlab';
    cli?: 'gh' | 'glab';
  } | null>(null);
  const [jumpToTurn, setJumpToTurn] = useState<{ turn: number; nonce: number } | null>(null);
  const [showManualAdd, setShowManualAdd] = useState(false);
  const [pickingFolder, setPickingFolder] = useState(false);
  const [repoError, setRepoError] = useState<string | null>(null);
  const [remoteHosts, setRemoteHosts] = useState<RemoteHost[]>([]);
  const [activeRemoteHostId, setActiveRemoteHostIdState] = useState<string | null>(null);
  const [switchingEnv, setSwitchingEnv] = useState(false);
  const [addProjectOpen, setAddProjectOpen] = useState(false);
  const [addProjectEnv, setAddProjectEnv] = useState('');
  const [addProjectPath, setAddProjectPath] = useState('');
  const [addProjectName, setAddProjectName] = useState('');
  const [addProjectSubmitting, setAddProjectSubmitting] = useState(false);
  const [addProjectError, setAddProjectError] = useState<string | null>(null);
  const [remoteDirCwd, setRemoteDirCwd] = useState('');
  const [remoteDirParent, setRemoteDirParent] = useState('');
  const [remoteDirItems, setRemoteDirItems] = useState<string[]>([]);
  const [remoteDirLoading, setRemoteDirLoading] = useState(false);
  const [remoteDirError, setRemoteDirError] = useState<string | null>(null);
  const [remoteDirShowHidden, setRemoteDirShowHidden] = useState(false);
  const [remoteDirHiddenCount, setRemoteDirHiddenCount] = useState(0);
  const remoteDirReqSeqRef = useRef(0);
  const [acpStatus, setAcpStatus] = useState<ACPStatus | null>(null);
  const [acpModels, setAcpModels] = useState<ACPOption[]>([]);
  const [codexModels, setCodexModels] = useState<ACPOption[]>([]);
  const [providerModels, setProviderModels] = useState<Record<string, ACPOption[]>>({});
  const [acpModes, setAcpModes] = useState<ACPOption[]>([]);
  const [providers, setProviders] = useState<ProviderInfo[]>([]);
  const [showAccountModal, setShowAccountModal] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [settingsSection, setSettingsSection] = useState<SettingsSection>('general');
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [restartingUpdate, setRestartingUpdate] = useState(false);
  const autoStagedVersionRef = useRef<string | null>(null);
  const [showSkillsModal, setShowSkillsModal] = useState(false);
  const [skills, setSkills] = useState<Skill[]>([]);
  const [skillTemplates, setSkillTemplates] = useState<SkillTemplate[]>([]);
  const [skillsDir, setSkillsDir] = useState('');
  const [skillsLoading, setSkillsLoading] = useState(false);
  const [bootReady, setBootReady] = useState(false);
  const [splashDone, setSplashDone] = useState(false);
  const handleSplashDone = useCallback(() => setSplashDone(true), []);
  const [error, setError] = useState<string | null>(null);
  const prevStatusesRef = useRef<Map<string, SessionStatus>>(new Map());
  const prevWorkingRef = useRef<Map<string, boolean>>(new Map());
  const envEpochRef = useRef(0);

  const clearEnvironmentState = useCallback(() => {
    setWorkspaces([]);
    setSessions([]);
    setWorkingSessionIds({});
    setSelectedSessionId(null);
    setSelectedWorkspaceId(null);
    setSelectedSubpath('');
    setSelectedFilePath(null);
    setFileExpanded(false);
    setBrowserOpen(false);
    setBrowserExpanded(false);
    setBrowserCommand(null);
    setDrawerOpen(false);
    setDrawerShells([]);
    setActiveShellId(null);
    setLocalShells([]);
    setLocalTerminals([]);
    setSubagentParent(null);
    setDeleteTargetId(null);
    setShowManualAdd(false);
    setRepoError(null);
    setAcpStatus(null);
    setAcpModels([]);
    setCodexModels([]);
    setProviderModels({});
    setAcpModes([]);
    setProviders([]);
    setSkills([]);
    setSkillTemplates([]);
    setSkillsDir('');
    setActiveTab('main');
    prevStatusesRef.current.clear();
    prevWorkingRef.current.clear();
    setInspectorRefreshTick((n) => n + 1);
  }, []);

  const loadWorkspaces = useCallback(async () => {
    const epoch = envEpochRef.current;
    try {
      const list = await api.listWorkspaces();
      if (epoch !== envEpochRef.current) return;
      setWorkspaces(list);
      setSelectedWorkspaceId((prev) => {
        if (prev === RESEARCH_WORKSPACE_ID) return prev;
        if (prev && list.some((w) => w.id === prev)) return prev;
        return list[0]?.id ?? RESEARCH_WORKSPACE_ID;
      });
      setError(null);
    } catch (err) {
      if (epoch !== envEpochRef.current) return;
      setError(err instanceof Error ? err.message : 'Failed to load repositories');
    }
  }, []);

  const handleWorkingChange = useCallback((sessionId: string, working: boolean) => {
    setWorkingSessionIds((prev) =>
      prev[sessionId] === working ? prev : { ...prev, [sessionId]: working },
    );
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sessionId && s.is_working !== working ? { ...s, is_working: working } : s,
      ),
    );
  }, []);

  const loadAllSessions = useCallback(async () => {
    const epoch = envEpochRef.current;
    try {
      const list = await api.listSessions();
      if (epoch !== envEpochRef.current) return;
      setSessions(list);
      // Clear stale local working overrides for background sessions so the
      // server's live is_working flag remains the source of truth.
      setWorkingSessionIds((prev) => {
        const activeId = selectedSessionIdRef.current;
        let changed = false;
        const next: Record<string, boolean> = {};
        for (const [id, val] of Object.entries(prev)) {
          if (id === activeId) {
            next[id] = val;
          } else {
            changed = true;
          }
        }
        return changed ? next : prev;
      });
    } catch (err) {
      if (epoch !== envEpochRef.current) return;
      setError(err instanceof Error ? err.message : 'Failed to load threads');
    }
  }, []);

  const loadACPStatus = useCallback(async () => {
    const epoch = envEpochRef.current;
    try {
      const s = await api.getACPStatus();
      if (epoch !== envEpochRef.current) return;
      setAcpStatus(s);
    } catch {
      // ignore if backend unavailable
    }
    try {
      const m = await api.getACPModels();
      if (epoch !== envEpochRef.current) return;
      setAcpModels(m.models ?? []);
      setAcpModes(m.modes ?? []);
      setCodexModels(m.codex_models ?? []);
      setProviderModels(m.provider_models ?? {});
    } catch {
      // ignore if backend unavailable
    }
    try {
      const p = await api.listProviders();
      if (epoch !== envEpochRef.current) return;
      setProviders(p.providers ?? []);
    } catch {
      // ignore if backend unavailable
    }
  }, []);

  const loadRemoteHosts = useCallback(async (): Promise<boolean> => {
    try {
      const list = await api.listRemoteHosts();
      setRemoteHosts(list);
      const connected = list.find((h) => h.active && h.connected) ?? list.find((h) => h.connected);
      const nextId = connected ? connected.id : null;
      const changed = nextId !== getApiRemoteHost();
      if (changed) {
        envEpochRef.current += 1;
        setApiRemoteHost(nextId);
        setActiveRemoteHostIdState(nextId);
        clearEnvironmentState();
      }
      return changed;
    } catch {
      return false;
    }
  }, [clearEnvironmentState]);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      await loadRemoteHosts();
      if (cancelled) return;
      void loadACPStatus();
      await Promise.allSettled([loadWorkspaces(), loadAllSessions()]);
      if (!cancelled) setBootReady(true);
    })();
    return () => {
      cancelled = true;
    };
  }, [loadWorkspaces, loadAllSessions, loadACPStatus, loadRemoteHosts]);

  // Check for application updates silently in the background after startup.
  useEffect(() => {
    let cancelled = false;
    const check = () => {
      void api
        .getUpdateStatus(false)
        .then((res) => {
          if (!cancelled) setUpdateStatus(res);
        })
        .catch(() => {});
    };
    const bootTimer = window.setTimeout(check, 1500);
    const interval = window.setInterval(check, 6 * 60 * 60 * 1000);
    return () => {
      cancelled = true;
      window.clearTimeout(bootTimer);
      window.clearInterval(interval);
    };
  }, []);

  // Automatically download & stage updates in the background when enabled and writable.
  useEffect(() => {
    if (
      !prefs.autoUpdate ||
      !updateStatus?.update_available ||
      !updateStatus.can_self_update ||
      updateStatus.requires_elevation ||
      updateStatus.pending_restart_version
    ) {
      return;
    }
    const target = updateStatus.latest_version ?? '';
    if (!target || autoStagedVersionRef.current === target) return;
    autoStagedVersionRef.current = target;

    let cancelled = false;
    void api
      .applyUpdate(false)
      .then(async (res) => {
        if (cancelled || !res.updated) return;
        try {
          const fresh = await api.getUpdateStatus(false);
          if (!cancelled) setUpdateStatus(fresh);
        } catch {
          if (!cancelled) {
            setUpdateStatus((prev) =>
              prev ? { ...prev, pending_restart_version: res.version } : prev,
            );
          }
        }
        if (!cancelled) {
          notifyDone(
            'Update ready',
            `LiteCode v${res.version} is installed — restart anytime to apply.`,
            'success',
          );
        }
      })
      .catch(() => {
        // Allow retry on next update check cycle.
        if (autoStagedVersionRef.current === target) {
          autoStagedVersionRef.current = null;
        }
      });
    return () => {
      cancelled = true;
    };
  }, [prefs.autoUpdate, updateStatus, notifyDone]);

  const handleRestartStagedUpdate = useCallback(async () => {
    if (restartingUpdate) return;
    const workingCount = sessions.filter(
      (s) =>
        isSessionWorking(s, workingSessionIds) ||
        (s.pending_approval_count ?? (s.pending_approval ? 1 : 0)) > 0,
    ).length;
    if (workingCount > 0) {
      setSettingsSection('about');
      setShowSettings(true);
      return;
    }
    setRestartingUpdate(true);
    try {
      const res = await api.applyUpdate(true);
      if (!res.restarting) {
        setRestartingUpdate(false);
        return;
      }
      quittingRef.current = true;
      const targetVersion = res.version;
      const startedAt = Date.now();
      let sawDisconnect = false;
      while (Date.now() - startedAt < 30000) {
        await new Promise((r) => window.setTimeout(r, 600));
        try {
          const health = await api.getHealth();
          if (health.status === 'ok' && (health.version === targetVersion || sawDisconnect)) {
            window.location.reload();
            return;
          }
        } catch {
          sawDisconnect = true;
        }
      }
      window.location.reload();
    } catch (err) {
      quittingRef.current = false;
      setRestartingUpdate(false);
      setError(err instanceof Error ? err.message : 'Failed to restart for update');
    }
  }, [restartingUpdate, sessions, workingSessionIds]);
  // Poll session states lightly only while any session is actively working or
  // waiting on an approval, so idle/finished threads don't keep polling.
  const hasWorkingSession = sessions.some(
    (s) =>
      isSessionWorking(s, workingSessionIds) ||
      (s.pending_approval_count ?? (s.pending_approval ? 1 : 0)) > 0,
  );
  useEffect(() => {
    if (!hasWorkingSession) return;
    const timer = window.setInterval(() => {
      void loadAllSessions();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [hasWorkingSession, loadAllSessions]);

  // Warn before closing or reloading the window while any session is working
  // or awaiting approval (closing the app window triggers backend auto-exit).
  useEffect(() => {
    if (!hasWorkingSession) return;
    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      if (quittingRef.current) return;
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', handleBeforeUnload);
    return () => window.removeEventListener('beforeunload', handleBeforeUnload);
  }, [hasWorkingSession]);

  async function confirmQuitApp() {
    quittingRef.current = true;
    setQuitting(true);
    try {
      await api.quitApp();
    } catch (err) {
      quittingRef.current = false;
      setQuitting(false);
      setCloseConfirmCount(null);
      setError(err instanceof Error ? err.message : 'Failed to close LiteCode');
    }
  }

  // Update browser tab title and notify on session completion/error/approval transitions.
  useEffect(() => {
    const approvalCount = sessions.reduce(
      (sum, s) => sum + (s.pending_approval_count ?? (s.pending_approval ? 1 : 0)),
      0,
    );
    const runningCount = sessions.filter((s) => isSessionWorking(s, workingSessionIds)).length;
    document.title =
      approvalCount > 0
        ? `(!${approvalCount} approval) LiteCode`
        : runningCount > 0
          ? `(${runningCount} running) LiteCode`
          : 'LiteCode';

    const prev = prevStatusesRef.current;
    const next = new Map<string, SessionStatus>();
    const prevWorking = prevWorkingRef.current;
    const nextWorking = new Map<string, boolean>();
    const prevApprovals = prevApprovalsRef.current;
    const nextApprovals = new Map<string, string>();
    for (const s of sessions) {
      const working = isSessionWorking(s, workingSessionIds);
      next.set(s.id, s.status);
      nextWorking.set(s.id, working);
      const oldStatus = prev.get(s.id);
      const wasWorking = prevWorking.get(s.id) ?? false;
      if (
        oldStatus === 'running' &&
        (s.status === 'error' || (s.status === 'completed' && (!isAcpSession(s) || wasWorking)))
      ) {
        notifyDone(
          s.status === 'error' ? 'Agent stopped with error' : 'Agent finished',
          `${s.title || s.branch_name} (${s.agent_command})`,
          s.status === 'error' ? 'error' : 'success',
          s.id,
        );
      }
      if (s.pending_approval) {
        const normalized = s.pending_approval.trim() || 'Approval required';
        nextApprovals.set(s.id, normalized);
        if (prevApprovals.get(s.id) !== normalized) {
          notifyApprovalForSession(s, normalized);
        }
      } else {
        notifiedApprovalsRef.current.delete(s.id);
      }
    }
    prevStatusesRef.current = next;
    prevWorkingRef.current = nextWorking;
    prevApprovalsRef.current = nextApprovals;
  }, [sessions, workingSessionIds, notifyDone, notifyApprovalForSession]);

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
  const parentOfSelected = selectedSession?.parent_session_id
    ? (sessions.find((s) => s.id === selectedSession.parent_session_id) ?? null)
    : null;
  const subagentsOfSelected = selectedSession
    ? sessions.filter((s) => s.parent_session_id === selectedSession.id)
    : [];
  const activeWorkspaceId = selectedSession?.workspace_id ?? selectedWorkspaceId;
  const selectedWorkspace = workspaces.find((w) => w.id === activeWorkspaceId) ?? null;
  const isResearchSession = isResearchWorkspace(selectedSession?.workspace_id);
  const isResearchMode = selectedSession ? isResearchSession : isResearchWorkspace(selectedWorkspaceId);
  const hasSubRepos = (selectedWorkspace?.sub_repos?.length ?? 0) > 0;
  const isSelectedSessionGit = Boolean(
    selectedSession &&
      !isResearchSession &&
      (selectedWorkspace?.is_git_repo !== false || Boolean(selectedSession.repo_subpath)),
  );
  const canShowDiff = isSelectedSessionGit || Boolean(selectedSession && !isResearchSession && hasSubRepos);

  const loadSkills = useCallback(async () => {
    setSkillsLoading(true);
    try {
      const res = await api.listSkills({
        sessionId: selectedSessionId ?? undefined,
        workspaceId: selectedSessionId ? undefined : (activeWorkspaceId ?? undefined),
      });
      setSkills(res.skills ?? []);
      setSkillTemplates(res.templates ?? []);
      setSkillsDir(res.global_dir ?? '');
    } catch {
      // ignore transient skill scan errors
    } finally {
      setSkillsLoading(false);
    }
  }, [selectedSessionId, activeWorkspaceId]);

  useEffect(() => {
    void loadSkills();
  }, [loadSkills]);

  const activeSkillsCount = skills.filter((s) => s.enabled).length;

  async function handleCreateWorkspace(name: string, repoPath: string) {
    const ws = await api.createWorkspace({ name, repo_path: repoPath });
    setWorkspaces((prev) => [ws, ...prev]);
    setSelectedWorkspaceId(ws.id);
    setRepoError(null);
    setError(null);
  }

  async function handleDeleteWorkspace(id: string) {
    await api.deleteWorkspace(id);
    setWorkspaces((prev) => {
      const next = prev.filter((w) => w.id !== id);
      if (selectedWorkspaceId === id) setSelectedWorkspaceId(next[0]?.id ?? RESEARCH_WORKSPACE_ID);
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
    repoSubpath?: string,
  ) {
    const sess = await api.createSession({
      workspace_id: workspaceId,
      repo_subpath: repoSubpath,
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

  useEffect(() => {
    setDrawerOpen(false);
    setDrawerShells([]);
    setActiveShellId(null);
  }, [selectedSessionId]);

  async function handleSpawnSubagent(
    parentId: string,
    req: CreateSubagentRequest,
    switchToSubagent: boolean,
  ) {
    const sub = await api.createSubagent(parentId, req);
    setSessions((prev) => [sub, ...prev]);
    setSelectedWorkspaceId(sub.workspace_id);
    if (switchToSubagent) {
      setSelectedSessionId(sub.id);
      setSelectedFilePath(null);
      setActiveTab('main');
    }
    notifyDone(
      'Sub-agent launched',
      `${sub.role ? `${sub.role} · ` : ''}${sub.title || sub.branch_name}`,
      'success',
    );
  }

  async function handleReportToParent() {
    if (!selectedSession?.parent_session_id || reportingToParent) return;
    setReportingToParent(true);
    setError(null);
    try {
      const res = await api.reportToParent(selectedSession.id);
      await loadAllSessions();
      const parent = sessions.find((s) => s.id === res.parent_session_id);
      notifyDone(
        'Reported to parent thread',
        parent ? `Delivered to ${parent.title || parent.branch_name}` : 'Result sent to parent thread',
        'success',
      );
      if (parent) {
        setSelectedSessionId(parent.id);
        setSelectedFilePath(null);
        setActiveTab('main');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to send result to parent');
    } finally {
      setReportingToParent(false);
    }
  }

  function collectDescendantIds(rootId: string, list: Session[]): Set<string> {
    const removed = new Set<string>([rootId]);
    let changed = true;
    while (changed) {
      changed = false;
      for (const s of list) {
        if (s.parent_session_id && removed.has(s.parent_session_id) && !removed.has(s.id)) {
          removed.add(s.id);
          changed = true;
        }
      }
    }
    return removed;
  }

  async function executeDeleteSession(id: string) {
    const target = sessions.find((s) => s.id === id);
    const removed = collectDescendantIds(id, sessions);
    await api.deleteSession(id);
    setSessions((prev) => prev.filter((s) => !removed.has(s.id)));
    if (selectedSessionId && removed.has(selectedSessionId)) {
      const fallbackParent =
        target?.parent_session_id && !removed.has(target.parent_session_id)
          ? target.parent_session_id
          : null;
      setSelectedSessionId(fallbackParent);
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

  async function handleRenameSession(id: string, title: string) {
    try {
      const updated = await api.updateSessionTitle(id, title);
      setSessions((prev) => prev.map((s) => (s.id === id ? { ...s, ...updated } : s)));
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to rename thread');
      throw err;
    }
  }

  async function handleRegenerateTitle(id: string) {
    try {
      const updated = await api.regenerateSessionTitle(id);
      setSessions((prev) => prev.map((s) => (s.id === id ? { ...s, ...updated } : s)));
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to regenerate title');
    }
  }

  async function handleStopSession(id: string) {
    try {
      const updated = await api.stopSession(id);
      setWorkingSessionIds((prev) => ({ ...prev, [id]: false }));
      setSessions((prev) =>
        prev.map((s) => (s.id === id ? { ...s, ...updated, is_working: false } : s)),
      );
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to stop agent');
    }
  }

  async function loadTerminalOptions() {
    const [shellsRes, idesRes] = await Promise.allSettled([api.listShells(), api.listIDEs()]);
    if (shellsRes.status === 'fulfilled') {
      const list = shellsRes.value.shells ?? [];
      setLocalShells(list);
      if (!selectedShell) {
        const def = list.find((s) => s.is_default) ?? list[0];
        if (def) setSelectedShell(def.id);
      }
    }
    if (idesRes.status === 'fulfilled') {
      setLocalTerminals((idesRes.value.ides ?? []).filter((i) => i.kind === 'terminal'));
    }
  }

  async function handleToggleDrawer() {
    if (!selectedSession) return;
    if (drawerOpen) {
      setDrawerOpen(false);
      return;
    }
    try {
      void loadTerminalOptions();
      const listed = await api.listSessionShells(selectedSession.id);
      let tabs = (listed.shells ?? []).map((sh) => ({ ...sh, restartKey: 0 }));
      if (tabs.length === 0) {
        const created = await api.startSessionShell(selectedSession.id, {
          shell: selectedShell || undefined,
          new: true,
        });
        tabs = [{ ...created, restartKey: 0 }];
      }
      setDrawerShells(tabs);
      setActiveShellId((prev) =>
        prev && tabs.some((t) => t.shell_id === prev) ? prev : tabs[0].shell_id,
      );
      setDrawerOpen(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to open terminal drawer');
    }
  }

  async function handleAddDrawerShell() {
    if (!selectedSession) return;
    try {
      const created = await api.startSessionShell(selectedSession.id, {
        shell: selectedShell || undefined,
        new: true,
      });
      setDrawerShells((prev) => [...prev, { ...created, restartKey: 0 }]);
      setActiveShellId(created.shell_id);
      setDrawerOpen(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create terminal');
    }
  }

  function removeDrawerShellTab(shellId: string) {
    setDrawerShells((prev) => {
      const idx = prev.findIndex((t) => t.shell_id === shellId);
      if (idx === -1) return prev;
      const next = prev.filter((t) => t.shell_id !== shellId);
      if (next.length === 0) {
        setDrawerOpen(false);
        setActiveShellId(null);
      } else {
        setActiveShellId((cur) =>
          cur === shellId ? next[Math.min(idx, next.length - 1)].shell_id : cur,
        );
      }
      return next;
    });
  }

  async function handleCloseDrawerShell(shellId: string) {
    if (!selectedSession) return;
    removeDrawerShellTab(shellId);
    try {
      await api.stopSessionShell(selectedSession.id, shellId);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to close terminal');
    }
  }

  function handleShellStreamClosed(shellId: string) {
    if (restartingShellIdsRef.current.has(shellId)) return;
    removeDrawerShellTab(shellId);
  }

  async function handleSwitchDrawerShell(shellName: string) {
    if (!selectedSession || !activeShellId) return;
    const targetShellId = activeShellId;
    setSelectedShell(shellName);
    try {
      localStorage.setItem('litecode:preferred-shell', shellName);
    } catch {
      // ignore storage errors
    }
    restartingShellIdsRef.current.add(targetShellId);
    try {
      const res = await api.startSessionShell(selectedSession.id, {
        shell: shellName,
        shell_id: targetShellId,
        restart: true,
      });
      setDrawerShells((prev) =>
        prev.map((t) =>
          t.shell_id === targetShellId
            ? { ...res, restartKey: t.restartKey + 1 }
            : t,
        ),
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to switch shell');
    } finally {
      window.setTimeout(() => {
        restartingShellIdsRef.current.delete(targetShellId);
      }, 0);
    }
  }

  async function handleOpenExternalTerminal(term: IDEInfo) {
    if (!selectedSession) return;
    try {
      await api.openInIDE(term.id, selectedSession.worktree_path);
    } catch (err) {
      setError(err instanceof Error ? err.message : `Failed to open ${term.name}`);
    }
  }

  function handleCreatePR() {
    if (!selectedSession || creatingPR) return;
    setPrTitle(selectedSession.title || selectedSession.branch_name);
    setPrError(null);
    setGhStatus(null);
    setPrDialogOpen(true);
    void api
      .getGHStatus(selectedSession.id)
      .then((res) => setGhStatus(res))
      .catch(() => {});
  }

  async function generatePRTitle() {
    if (!selectedSession || generatingPRTitle || creatingPR) return;
    setGeneratingPRTitle(true);
    setPrError(null);
    try {
      const res = await api.generateSessionPRTitle(selectedSession.id);
      if (res.title) setPrTitle(res.title);
    } catch (err) {
      setPrError(err instanceof Error ? err.message : 'Failed to generate title');
    } finally {
      setGeneratingPRTitle(false);
    }
  }

  async function confirmCreatePR() {
    if (!selectedSession || creatingPR) return;
    const defaultTitle = selectedSession.title || selectedSession.branch_name;
    setCreatingPR(true);
    setPrError(null);
    setError(null);
    try {
      const res = await api.createSessionPR(selectedSession.id, prTitle.trim() || defaultTitle);
      setPrDialogOpen(false);
      if (res.url && /^https?:\/\//.test(res.url)) {
        window.open(res.url, '_blank', 'noopener,noreferrer');
      }
    } catch (err) {
      setPrError(err instanceof Error ? err.message : 'Failed to create PR');
    } finally {
      setCreatingPR(false);
    }
  }

  async function loadRemoteDirs(hostId: string, dirPath?: string, showHidden = remoteDirShowHidden) {
    if (!hostId) return;
    const seq = ++remoteDirReqSeqRef.current;
    setRemoteDirLoading(true);
    setRemoteDirError(null);
    try {
      const res = await api.listRemoteDirs(hostId, dirPath, showHidden);
      if (seq !== remoteDirReqSeqRef.current) return;
      setRemoteDirCwd(res.path);
      setRemoteDirParent(res.parent);
      setRemoteDirItems(res.dirs);
      setRemoteDirHiddenCount(res.hidden_count ?? 0);
      setAddProjectPath(res.path);
    } catch (err) {
      if (seq !== remoteDirReqSeqRef.current) return;
      setRemoteDirError(err instanceof Error ? err.message : 'Failed to list remote folders');
    } finally {
      if (seq === remoteDirReqSeqRef.current) {
        setRemoteDirLoading(false);
      }
    }
  }

  function openAddProjectModal(hostId: string) {
    remoteDirReqSeqRef.current += 1;
    setAddProjectEnv(hostId);
    setAddProjectPath('');
    setAddProjectName('');
    setAddProjectError(null);
    setRemoteDirCwd('');
    setRemoteDirParent('');
    setRemoteDirItems([]);
    setRemoteDirError(null);
    setRemoteDirShowHidden(false);
    setRemoteDirHiddenCount(0);
    setAddProjectOpen(true);
    if (hostId) {
      void loadRemoteDirs(hostId, undefined, false);
    }
  }

  async function handlePickFolder() {
    if (activeRemoteHostId) {
      openAddProjectModal(activeRemoteHostId);
      return;
    }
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

  async function handleSwitchEnvironment(hostId: string | null): Promise<boolean> {
    if (hostId === activeRemoteHostId) return true;
    setSwitchingEnv(true);
    setError(null);
    try {
      if (hostId) {
        await api.connectRemoteHost(hostId);
      } else if (activeRemoteHostId) {
        await api.disconnectRemoteHost(activeRemoteHostId);
      }
      envEpochRef.current += 1;
      setApiRemoteHost(hostId);
      setActiveRemoteHostIdState(hostId);
      setRemoteHosts((prev) =>
        prev.map((h) => ({
          ...h,
          active: h.id === hostId,
          connected: hostId ? h.id === hostId : false,
        })),
      );
      clearEnvironmentState();
      await Promise.allSettled([loadWorkspaces(), loadAllSessions(), loadACPStatus()]);
      return true;
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to switch environment');
      return false;
    } finally {
      setSwitchingEnv(false);
    }
  }

  function handleOpenAddRepo() {
    if (activeRemoteHostId) {
      openAddProjectModal(activeRemoteHostId);
      return;
    }
    void handlePickFolder();
  }

  async function handleSubmitAddProject() {
    const trimmedPath = addProjectPath.trim();
    if (!trimmedPath) {
      setAddProjectError('Folder path is required');
      return;
    }
    setAddProjectSubmitting(true);
    setAddProjectError(null);
    try {
      const targetEnv = addProjectEnv || null;
      if (targetEnv !== activeRemoteHostId) {
        const ok = await handleSwitchEnvironment(targetEnv);
        if (!ok) {
          setAddProjectError('Could not connect to selected environment');
          return;
        }
      }
      const derivedName =
        addProjectName.trim() ||
        trimmedPath.replace(/[\\/]+$/, '').split(/[\\/]/).pop() ||
        trimmedPath;
      await handleCreateWorkspace(derivedName, trimmedPath);
      setAddProjectOpen(false);
    } catch (err) {
      setAddProjectError(err instanceof Error ? err.message : 'Failed to add project');
    } finally {
      setAddProjectSubmitting(false);
    }
  }

  return (
    <>
      <div
        className={cn(
          'flex h-screen w-screen overflow-hidden text-foreground',
          prefs.bgImage ? 'bg-transparent' : 'bg-background',
          !splashDone && 'invisible',
        )}
      >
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
          updateStatus={updateStatus}
          pinnedIds={prefs.pinnedIds}
          archivedIds={prefs.archivedIds}
          onTogglePin={(id) => toggleId('pinnedIds', id)}
          onToggleArchive={(id) => toggleId('archivedIds', id)}
          onSelectSession={(s) => {
            setSelectedSessionId(s.id);
            setSelectedWorkspaceId(s.workspace_id);
            setSelectedFilePath(null);
            setActiveTab('main');
          }}
          onNewThread={(workspaceId, repoSubpath) => {
            if (workspaceId) setSelectedWorkspaceId(workspaceId);
            setSelectedSubpath(repoSubpath ?? '');
            setSelectedSessionId(null);
            setSelectedFilePath(null);
            setActiveTab('main');
          }}
          onSpawnSubagent={(parent) => setSubagentParent(parent)}
          onRenameSession={handleRenameSession}
          onRegenerateTitle={handleRegenerateTitle}
          onStopSession={handleStopSession}
          onDeleteSession={handleDeleteSession}
          onOpenAddRepo={handleOpenAddRepo}
          onOpenAccount={() => setShowAccountModal(true)}
          onOpenSkills={() => {
            setShowSkillsModal(true);
            void loadSkills();
          }}
          activeSkillsCount={activeSkillsCount}
          onOpenSettings={() => {
            setSettingsSection('general');
            setShowSettings(true);
          }}
          onOpenUpdate={() => {
            setSettingsSection('about');
            setShowSettings(true);
          }}
          onRestartUpdate={() => void handleRestartStagedUpdate()}
          restartingUpdate={restartingUpdate}
          onCollapse={() => setSidebarOpen(false)}
          remoteHosts={remoteHosts}
          activeRemoteHostId={activeRemoteHostId}
          switchingEnv={switchingEnv}
          onSwitchEnvironment={(id) => void handleSwitchEnvironment(id)}
          onManageRemoteHosts={() => {
            setSettingsSection('remote');
            setShowSettings(true);
          }}
        />
      </div>
      <GlobalTooltipHost />

      <main className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-11 shrink-0 items-center justify-between gap-3 border-b border-border px-3">
          <div className="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
            {!sidebarOpen && (
              <Tooltip content="Show sidebar" side="bottom" triggerClassName="inline-flex shrink-0">
                <Button variant="ghost" size="icon-sm" onClick={() => setSidebarOpen(true)}>
                  <PanelLeftOpen className="size-4" />
                </Button>
              </Tooltip>
            )}
            {parentOfSelected && (
              <>
                <Tooltip content={`Back to parent: ${parentOfSelected.title || parentOfSelected.branch_name}`} side="bottom" triggerClassName="inline-flex min-w-0 max-w-[160px] shrink">
                  <button
                    type="button"
                    onClick={() => {
                      setSelectedSessionId(parentOfSelected.id);
                      setSelectedFilePath(null);
                      setActiveTab('main');
                    }}
                    className="inline-flex max-w-full cursor-pointer items-center gap-1 truncate rounded-md px-1.5 py-0.5 text-xs text-muted-foreground hover:bg-accent hover:text-foreground"
                  >
                    <ArrowUpLeft className="size-3.5 shrink-0" />
                    <span className="truncate">{parentOfSelected.title || parentOfSelected.branch_name}</span>
                  </button>
                </Tooltip>
                <span className="shrink-0 text-muted-foreground/50">/</span>
              </>
            )}
            {selectedSession?.role && (
              <Badge variant="outline" title={selectedSession.role} className="min-w-0 max-w-[160px] shrink">
                <GitFork className="shrink-0" />
                <span className="truncate">{selectedSession.role}</span>
              </Badge>
            )}
            <h1 className="min-w-0 truncate text-[13px] font-medium">
              {selectedSession
                ? selectedSession.title || selectedSession.branch_name
                : isResearchMode
                  ? 'New research'
                  : 'New thread'}
            </h1>
            {isResearchMode ? (
              <Badge variant="outline" className="hidden shrink-0 sm:inline-flex">
                <Brain className="shrink-0" />
                Research
              </Badge>
            ) : (
              selectedWorkspace && (
                <Badge
                  variant="outline"
                  title={`${selectedWorkspace.name}${selectedSession?.repo_subpath ? ` / ${selectedSession.repo_subpath}` : ''}`}
                  className="hidden min-w-0 max-w-[200px] shrink sm:inline-flex"
                >
                  <Folder className="shrink-0" />
                  <span className="truncate">
                    {selectedWorkspace.name}
                    {selectedSession?.repo_subpath ? ` / ${selectedSession.repo_subpath}` : ''}
                  </span>
                </Badge>
              )
            )}
            {isSelectedSessionGit && selectedSession && (
              <Badge
                variant="outline"
                title={selectedSession.branch_name}
                className="hidden min-w-0 max-w-[200px] shrink font-mono md:inline-flex"
              >
                <GitBranch className="shrink-0" />
                <span className="truncate">{selectedSession.branch_name}</span>
              </Badge>
            )}
          </div>

          <div className="flex shrink-0 items-center gap-1">
            {!isResearchMode && (selectedSession || selectedWorkspace) && (
              <OpenInIDEMenu
                path={selectedSession?.worktree_path ?? selectedWorkspace!.repo_path}
                onError={setError}
              />
            )}
            {selectedSession && (
              <>
                {parentOfSelected && (
                  <Tooltip
                    content="Send this sub-agent's output and file summary to the parent thread"
                    side="bottom"
                    triggerClassName="hidden lg:inline-flex shrink-0"
                  >
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={reportingToParent}
                      onClick={() => void handleReportToParent()}
                      className="inline-flex"
                    >
                      {reportingToParent ? (
                        <Loader2 className="size-3.5 animate-spin" />
                      ) : (
                        <Send className="size-3.5" />
                      )}
                      {reportingToParent ? 'Sending…' : 'Report to parent'}
                    </Button>
                  </Tooltip>
                )}
                <Tooltip
                  content="Spawn a parallel sub-agent from this thread"
                  side="bottom"
                  triggerClassName="hidden md:inline-flex shrink-0"
                >
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setSubagentParent(selectedSession)}
                    className="inline-flex"
                  >
                    <GitFork className="size-3.5" />
                    <span>Sub-agent</span>
                    {subagentsOfSelected.length > 0 && (
                      <span className="rounded-full bg-primary/15 px-1.5 py-px font-mono text-[10px]">
                        {subagentsOfSelected.length}
                      </span>
                    )}
                  </Button>
                </Tooltip>
                {isSelectedSessionGit && (
                  <>
                    <Tooltip content="Commit, push & open a GitHub PR or GitLab MR" side="bottom" triggerClassName="hidden xl:inline-flex shrink-0">
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={creatingPR}
                        onClick={() => void handleCreatePR()}
                        className="inline-flex"
                      >
                        <GitPullRequestArrow className="size-3.5" />
                        {creatingPR ? 'Creating…' : 'Create PR'}
                      </Button>
                    </Tooltip>
                    <Separator vertical className="mx-1 hidden xl:block" />
                  </>
                )}
                <SessionExtrasMenu
                  session={selectedSession}
                  isGit={isSelectedSessionGit}
                  onFixCI={async (prompt) => {
                    await api.sendSessionPrompt(selectedSession.id, prompt);
                    setActiveTab('main');
                  }}
                />
                {isAcpSession(selectedSession) && (
                  <Tooltip content="Toggle terminal drawer" side="bottom" triggerClassName="inline-flex shrink-0">
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-pressed={drawerOpen}
                      onClick={() => void handleToggleDrawer()}
                      className={cn(drawerOpen && 'bg-accent text-foreground')}
                    >
                      <SquareTerminal className="size-4" />
                    </Button>
                  </Tooltip>
                )}
                {canShowDiff && (
                  <Tooltip content={activeTab === 'diff' ? 'Back to thread' : 'Review diff & merge'} side="bottom" triggerClassName="inline-flex shrink-0">
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-pressed={activeTab === 'diff'}
                      onClick={() => setActiveTab((t) => (t === 'diff' ? 'main' : 'diff'))}
                      className={cn(activeTab === 'diff' && 'bg-accent text-foreground')}
                    >
                      <FileDiff className="size-4" />
                    </Button>
                  </Tooltip>
                )}
              </>
            )}
            <Tooltip content={browserOpen ? 'Close built-in browser' : 'Open built-in browser'} side="bottom" triggerClassName="inline-flex shrink-0">
              <Button
                variant="ghost"
                size="icon-sm"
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
            </Tooltip>
            <Tooltip content={isFullscreen ? 'Exit fullscreen' : 'Enter fullscreen'} side="bottom" triggerClassName="inline-flex shrink-0">
              <Button
                variant="ghost"
                size="icon-sm"
                aria-pressed={isFullscreen}
                onClick={() => void handleToggleFullscreen()}
                className={cn(isFullscreen && 'bg-accent text-foreground')}
              >
                {isFullscreen ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}
              </Button>
            </Tooltip>
            <Tooltip content="Toggle context panel" side="bottom" triggerClassName="hidden lg:inline-flex shrink-0">
              <Button
                variant="ghost"
                size="icon-sm"
                aria-pressed={inspectorOpen}
                onClick={() => setInspectorOpen((v) => !v)}
                className={cn('inline-flex', inspectorOpen && 'text-foreground')}
              >
                <PanelRight className="size-4" />
              </Button>
            </Tooltip>
          </div>
        </header>

        {error && (
          <div className="flex items-center justify-between gap-3 border-b border-destructive/20 bg-destructive/10 px-4 py-1.5 text-xs text-destructive">
            <span className="truncate">{error}</span>
            <Tooltip content="Dismiss" side="bottom" triggerClassName="inline-flex shrink-0">
              <Button variant="ghost" size="icon-xs" onClick={() => setError(null)} className="text-destructive">
                <X className="size-3.5" />
              </Button>
            </Tooltip>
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
                  parentSession={parentOfSelected}
                  workspacePath={selectedWorkspace?.repo_path}
                  verifyCommand={selectedWorkspace?.verify_command ?? ''}
                  onWorkspaceUpdated={(updated) =>
                    setWorkspaces((prev) => prev.map((w) => (w.id === updated.id ? updated : w)))
                  }
                  defaultCleanup={prefs.autoPrune}
                  defaultPermissionMode={prefs.defaultPermissionMode}
                  onWorkingChange={(working) => handleWorkingChange(selectedSession.id, working)}
                  onTurnDone={(durationSec) => {
                    setInspectorRefreshTick((t) => t + 1);
                    void loadAllSessions();
                    const label = selectedSession.title || selectedSession.branch_name;
                    const suffix =
                      durationSec !== null
                        ? durationSec < 60
                          ? ` · ${durationSec}s`
                          : ` · ${Math.floor(durationSec / 60)}m ${durationSec % 60}s`
                        : '';
                    notifyDone('Agent finished', `${label}${suffix}`, 'success', selectedSession.id);
                  }}
                  onApprovalRequired={(title) => {
                    notifyApprovalForSession(selectedSession, title);
                    void loadAllSessions();
                  }}
                  onApprovalResolved={() => {
                    notifiedApprovalsRef.current.delete(selectedSession.id);
                    prevApprovalsRef.current.delete(selectedSession.id);
                    void loadAllSessions();
                  }}
                  onSessionChanged={() => void loadAllSessions()}
                  onBackToChat={() => setActiveTab('main')}
                  onMerged={async (cleaned) => {
                    if (cleaned) {
                      const removed = collectDescendantIds(selectedSession.id, sessions);
                      setSessions((prev) => prev.filter((s) => !removed.has(s.id)));
                      setSelectedSessionId(parentOfSelected?.id ?? null);
                      setSelectedFilePath(null);
                      setActiveTab('main');
                    } else {
                      await loadAllSessions();
                    }
                  }}
                  onDiscarded={async () => {
                    const removed = collectDescendantIds(selectedSession.id, sessions);
                    setSessions((prev) => prev.filter((s) => !removed.has(s.id)));
                    setSelectedSessionId(parentOfSelected?.id ?? null);
                    setSelectedFilePath(null);
                    setActiveTab('main');
                  }}
                />
              ) : isAcpSession(selectedSession) ? (
                <AcpChatPanel
                  session={selectedSession}
                  acpModels={acpModels}
                  codexModels={codexModels}
                  providerModels={providerModels}
                  providers={providers}
                  skills={skills}
                  jumpToTurn={jumpToTurn}
                  onOpenSkills={() => {
                    setShowSkillsModal(true);
                    void loadSkills();
                  }}
                  onOpenProviderSetup={() => setShowAccountModal(true)}
                  workspacePath={selectedWorkspace?.repo_path}
                  subRepos={selectedWorkspace?.sub_repos}
                  defaultPermissionMode={prefs.defaultPermissionMode}
                  voiceEnabled={prefs.voiceEnabled}
                  voiceLanguage={prefs.voiceLanguage}
                  voiceOutputEnabled={prefs.voiceOutputEnabled}
                  voiceOutputAutoRead={prefs.voiceOutputAutoRead}
                  voiceOutputRate={prefs.voiceOutputRate}
                  onModelChange={(modelId) => {
                    if (modelId) {
                      updatePrefs({ defaultModelId: modelId });
                    }
                  }}
                  onPermissionModeChange={(mode) => updatePrefs({ defaultPermissionMode: mode })}
                  onSessionUpdated={(updated) => {
                    setSessions((prev) =>
                      prev.map((s) => (s.id === updated.id ? { ...s, ...updated } : s)),
                    );
                  }}
                  onRefreshModels={() => void loadACPStatus()}
                  onSpawnProposedSubagents={async (requests) => {
                    for (let i = 0; i < requests.length; i++) {
                      await handleSpawnSubagent(selectedSession.id, requests[i], i === 0 && requests.length === 1);
                    }
                  }}
                  subagents={subagentsOfSelected}
                  onOpenSubagent={(id) => {
                    setSelectedSessionId(id);
                    setSelectedFilePath(null);
                    setActiveTab('main');
                  }}
                  onOpenFile={(path) => {
                    setBrowserOpen(false);
                    setBrowserExpanded(false);
                    setBrowserCommand(null);
                    setSelectedFilePath(path);
                  }}
                  onBrowserCommand={handleBrowserCommand}
                  onWorkingChange={(working) => handleWorkingChange(selectedSession.id, working)}
                  onTurnDone={(durationSec) => {
                    setInspectorRefreshTick((t) => t + 1);
                    void loadAllSessions();
                    const label = selectedSession.title || selectedSession.branch_name;
                    const suffix =
                      durationSec !== null
                        ? durationSec < 60
                          ? ` · ${durationSec}s`
                          : ` · ${Math.floor(durationSec / 60)}m ${durationSec % 60}s`
                        : '';
                    notifyDone('Agent finished', `${label}${suffix}`, 'success', selectedSession.id);
                  }}
                  onApprovalRequired={(title) => {
                    notifyApprovalForSession(selectedSession, title);
                    void loadAllSessions();
                  }}
                  onApprovalResolved={() => {
                    notifiedApprovalsRef.current.delete(selectedSession.id);
                    prevApprovalsRef.current.delete(selectedSession.id);
                    void loadAllSessions();
                  }}
                  onStreamClosed={() => void loadAllSessions()}
                />
              ) : (
                <TerminalPanel session={selectedSession} onStreamClosed={() => void loadAllSessions()} />
              )}
            </div>

            {selectedFilePath && (
              <>
                {!fileExpanded && (
                  <SplitResizeHandle
                    value={splitPct}
                    onChange={setSplitPct}
                    onCommit={saveSplitPct}
                  />
                )}
                <div
                  style={fileExpanded ? undefined : { width: `${splitPct}%` }}
                  className={cn(
                    'flex min-h-0 min-w-0 flex-col',
                    fileExpanded ? 'flex-1' : 'min-w-[260px] shrink-0',
                  )}
                >
                  <FileViewer
                    session={selectedSession}
                    workspaceName={selectedWorkspace?.name}
                    path={selectedFilePath}
                    editable={prefs.allowFileEditing}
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
              </>
            )}

            {browserOpen && !selectedFilePath && (
              <>
                {!browserExpanded && (
                  <SplitResizeHandle
                    value={splitPct}
                    onChange={setSplitPct}
                    onCommit={saveSplitPct}
                  />
                )}
                <div
                  style={browserExpanded ? undefined : { width: `${splitPct}%` }}
                  className={cn(
                    'flex min-h-0 min-w-0 flex-col',
                    browserExpanded ? 'flex-1' : 'min-w-[260px] shrink-0',
                  )}
                >
                  <BrowserPanel
                    expanded={browserExpanded}
                    command={browserCommand}
                    onToggleExpand={() => setBrowserExpanded((v) => !v)}
                    onClose={() => {
                      setBrowserOpen(false);
                      setBrowserExpanded(false);
                      setBrowserCommand(null);
                    }}
                  />
                </div>
              </>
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
                isResearch={isResearchMode}
                selectedSubpath={selectedSubpath}
                acpModels={acpModels}
                codexModels={codexModels}
                providerModels={providerModels}
                acpModes={acpModes}
                providers={providers}
                skills={skills}
                onOpenSkills={() => {
                  setShowSkillsModal(true);
                  void loadSkills();
                }}
                onOpenProviderSetup={() => setShowAccountModal(true)}
                defaultModelId={prefs.defaultModelId}
                onModelChange={(modelId) => updatePrefs({ defaultModelId: modelId })}
                defaultBaseBranch={prefs.defaultBaseBranch}
                defaultPermissionMode={prefs.defaultPermissionMode}
                voiceEnabled={prefs.voiceEnabled}
                voiceLanguage={prefs.voiceLanguage}
                onPermissionModeChange={(mode) => updatePrefs({ defaultPermissionMode: mode })}
                onSelectWorkspace={setSelectedWorkspaceId}
                onSelectSubpath={setSelectedSubpath}
                onLaunch={handleLaunchThread}
                onOpenAddRepo={handleOpenAddRepo}
              />
            </div>

            {browserOpen && (
              <>
                {!browserExpanded && (
                  <SplitResizeHandle
                    value={splitPct}
                    onChange={setSplitPct}
                    onCommit={saveSplitPct}
                  />
                )}
                <div
                  style={browserExpanded ? undefined : { width: `${splitPct}%` }}
                  className={cn(
                    'flex min-h-0 min-w-0 flex-col',
                    browserExpanded ? 'flex-1' : 'min-w-[260px] shrink-0',
                  )}
                >
                  <BrowserPanel
                    expanded={browserExpanded}
                    command={browserCommand}
                    onToggleExpand={() => setBrowserExpanded((v) => !v)}
                    onClose={() => {
                      setBrowserOpen(false);
                      setBrowserExpanded(false);
                      setBrowserCommand(null);
                    }}
                  />
                </div>
              </>
            )}
          </div>
        )}

        {selectedSession && isAcpSession(selectedSession) && drawerOpen && drawerShells.length > 0 && (
          <div style={{ height: drawerHeight }} className="flex max-h-[75%] shrink-0 flex-col">
            <DrawerResizeHandle
              value={drawerHeight}
              onChange={setDrawerHeight}
              onCommit={saveDrawerHeight}
            />
            <div className="flex h-9 shrink-0 items-center justify-between gap-2 border-b border-border bg-card px-2 text-[11px] text-muted-foreground">
              <div
                onWheel={(e) => {
                  if (e.deltaY !== 0 && e.deltaX === 0 && e.currentTarget.scrollWidth > e.currentTarget.clientWidth) {
                    e.currentTarget.scrollLeft += e.deltaY;
                  }
                }}
                className="flex h-full min-w-0 flex-1 items-center gap-1 overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
                role="tablist"
                aria-label="Session terminals"
              >
                {drawerShells.map((tab, idx) => {
                  const isActive = tab.shell_id === activeShellId;
                  return (
                    <div
                      key={tab.shell_id}
                      role="tab"
                      aria-selected={isActive}
                      tabIndex={isActive ? 0 : -1}
                      onClick={() => setActiveShellId(tab.shell_id)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault();
                          setActiveShellId(tab.shell_id);
                        }
                      }}
                      className={cn(
                        'group inline-flex h-6 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border px-2 font-mono text-[11px] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/40',
                        isActive
                          ? 'border-border bg-background text-foreground shadow-xs'
                          : 'border-transparent text-muted-foreground hover:bg-accent/60 hover:text-foreground',
                      )}
                    >
                      <SquareTerminal className="size-3 shrink-0" />
                      <span>
                        {tab.shell}
                        {drawerShells.length > 1 ? ` ${idx + 1}` : ''}
                      </span>
                      <Tooltip content="Kill terminal" triggerClassName="inline-flex shrink-0">
                        <button
                          type="button"
                          aria-label={`Close terminal ${tab.shell} ${idx + 1}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            void handleCloseDrawerShell(tab.shell_id);
                          }}
                          className="rounded-sm p-0.5 text-muted-foreground/70 transition-colors hover:bg-accent hover:text-foreground"
                        >
                          <X className="size-2.5" />
                        </button>
                      </Tooltip>
                    </div>
                  );
                })}
                <Tooltip content="New terminal" triggerClassName="inline-flex shrink-0">
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    aria-label="New terminal"
                    onClick={() => void handleAddDrawerShell()}
                    className="shrink-0"
                  >
                    <Plus className="size-3.5" />
                  </Button>
                </Tooltip>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                {localShells.length > 0 && (
                  <Select
                    ariaLabel="Select local shell"
                    label="Shell"
                    side="top"
                    align="right"
                    size="xs"
                    className="font-mono"
                    contentClassName="font-mono"
                    value={
                      drawerShells.find((t) => t.shell_id === activeShellId)?.shell ||
                      selectedShell ||
                      localShells[0]?.id ||
                      ''
                    }
                    onValueChange={(val) => void handleSwitchDrawerShell(val)}
                    options={localShells.map((sh) => ({
                      value: sh.id,
                      label: sh.name,
                      hint: sh.is_default ? 'default' : undefined,
                    }))}
                  />
                )}
                {localTerminals.length > 0 && (
                  <Tooltip content={`Open worktree in ${localTerminals[0].name}`} triggerClassName="inline-flex shrink-0">
                    <Button
                      variant="outline"
                      size="xs"
                      onClick={() => void handleOpenExternalTerminal(localTerminals[0])}
                    >
                      <ExternalLink className="size-3" />
                      <span className="hidden sm:inline">{localTerminals[0].name}</span>
                    </Button>
                  </Tooltip>
                )}
                <Separator vertical className="h-3.5" />
                <Tooltip content="Hide terminal drawer" triggerClassName="inline-flex shrink-0">
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Hide terminal drawer"
                    onClick={() => setDrawerOpen(false)}
                  >
                    <X className="size-3.5" />
                  </Button>
                </Tooltip>
              </div>
            </div>
            {drawerShells.map((tab) => {
              const isActive = tab.shell_id === activeShellId;
              return (
                <div
                  key={`${tab.shell_id}-${tab.restartKey}`}
                  className={isActive ? 'flex min-h-0 flex-1 flex-col' : 'hidden'}
                >
                  <TerminalPanel
                    active={isActive}
                    session={{
                      ...selectedSession,
                      id: tab.shell_id,
                      agent_command: tab.shell,
                      status: 'running',
                    }}
                    onStreamClosed={() => handleShellStreamClosed(tab.shell_id)}
                  />
                </div>
              );
            })}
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
          sessions={sessions}
          workingSessionIds={workingSessionIds}
          selectedWorkspace={selectedWorkspace}
          isResearch={isResearchMode}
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
          onSelectSession={(s) => {
            setSelectedSessionId(s.id);
            setSelectedWorkspaceId(s.workspace_id);
            setSelectedFilePath(null);
            setActiveTab('main');
          }}
          onSpawnSubagent={(parent) => setSubagentParent(parent)}
          onDeleteSession={handleDeleteSession}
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
          onJumpToTurn={(turn) => {
            setSelectedFilePath(null);
            setActiveTab('main');
            setJumpToTurn((prev) => ({ turn, nonce: (prev?.nonce ?? 0) + 1 }));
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
          codexModels={codexModels}
          providerModels={providerModels}
          skills={skills}
          skillsDir={skillsDir}
          prefs={prefs}
          initialSection={settingsSection}
          updateStatus={updateStatus}
          activeWorkingCount={
            sessions.filter(
              (s) =>
                isSessionWorking(s, workingSessionIds) ||
                (s.pending_approval_count ?? (s.pending_approval ? 1 : 0)) > 0,
            ).length
          }
          onUpdateStatusChange={setUpdateStatus}
          onBeforeRestart={() => {
            quittingRef.current = true;
          }}
          onUpdatePrefs={updatePrefs}
          onClose={() => {
            setShowSettings(false);
            void loadRemoteHosts().then((changed) => {
              if (changed) {
                void Promise.allSettled([loadWorkspaces(), loadAllSessions(), loadACPStatus()]);
              }
            });
          }}
          onOpenAccount={() => {
            setShowSettings(false);
            setShowAccountModal(true);
          }}
          onOpenSkills={() => {
            setShowSettings(false);
            setShowSkillsModal(true);
            void loadSkills();
          }}
        />
      )}
      {showSkillsModal && (
        <SkillsModal
          skills={skills}
          templates={skillTemplates}
          globalDir={skillsDir}
          loading={skillsLoading}
          onRefresh={loadSkills}
          onClose={() => setShowSkillsModal(false)}
        />
      )}
      {subagentParent && (
        <SubagentModal
          parentSession={subagentParent}
          isGitRepo={
            !isResearchWorkspace(subagentParent.workspace_id) &&
            (Boolean(subagentParent.repo_subpath) ||
              workspaces.find((w) => w.id === subagentParent.workspace_id)?.is_git_repo !== false)
          }
          subRepos={workspaces.find((w) => w.id === subagentParent.workspace_id)?.sub_repos}
          acpModels={acpModels}
          codexModels={codexModels}
          providerModels={providerModels}
          acpModes={acpModes}
          providers={providers}
          defaultModelId={prefs.defaultModelId}
          defaultPermissionMode={prefs.defaultPermissionMode}
          onOpenProviderSetup={() => {
            setSubagentParent(null);
            setShowAccountModal(true);
          }}
          onClose={() => setSubagentParent(null)}
          onSpawn={handleSpawnSubagent}
        />
      )}
      {closeConfirmCount !== null && (
        <Dialog
          title="Close LiteCode?"
          description={`${closeConfirmCount} ${closeConfirmCount > 1 ? 'sessions are' : 'session is'} still working or waiting for approval. Closing LiteCode will stop active processes.`}
          onClose={() => {
            if (!quitting) setCloseConfirmCount(null);
          }}
          compact
          className="max-w-[380px]"
        >
          <div className="flex justify-end gap-2 px-5 pt-3 pb-4">
            <Button
              variant="ghost"
              size="sm"
              disabled={quitting}
              onClick={() => setCloseConfirmCount(null)}
            >
              Cancel
            </Button>
            <Button
              size="sm"
              disabled={quitting}
              className="bg-red-600 text-white shadow-xs hover:bg-red-500"
              onClick={() => void confirmQuitApp()}
            >
              {quitting ? 'Closing…' : 'Close LiteCode'}
            </Button>
          </div>
        </Dialog>
      )}
      {deleteTargetId && (() => {
        const target = sessions.find((s) => s.id === deleteTargetId);
        const targetIsResearch = isResearchWorkspace(target?.workspace_id);
        const hasChildren = sessions.some((s) => s.parent_session_id === deleteTargetId);
        return (
          <Dialog
            title="Delete thread?"
            description={
              targetIsResearch
                ? hasChildren
                  ? 'This permanently removes the research thread, its sub-agents, and conversation history.'
                  : 'This permanently removes the research thread and its conversation history.'
                : hasChildren
                  ? 'This permanently removes the thread, all of its sub-agents, and their isolated git worktrees and branches.'
                  : 'This permanently removes the thread, its isolated git worktree, and its branch.'
            }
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
        );
      })()}
      {prDialogOpen && selectedSession && (() => {
        const isGitLab = ghStatus?.provider === 'gitlab';
        const cliName = isGitLab ? 'glab' : 'gh';
        const providerName = isGitLab ? 'GitLab' : 'GitHub';
        const reqKind = isGitLab ? 'MR' : 'PR';
        return (
        <Dialog
          title={isGitLab ? 'Create Merge Request' : 'Create Pull Request'}
          description={`Commit changes, push ${selectedSession.branch_name}, and open a ${providerName} ${reqKind} via ${cliName} CLI.`}
          onClose={() => !creatingPR && !generatingPRTitle && setPrDialogOpen(false)}
          className="max-w-md"
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void confirmCreatePR();
            }}
            className="space-y-4 p-5 text-xs"
          >
            {ghStatus && !ghStatus.installed && (
              <div className="space-y-1.5 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-[11px] text-amber-200">
                <p className="font-medium">{providerName} CLI ({cliName}) belum terinstall di PATH.</p>
                <p className="text-amber-200/80">Install lalu login terlebih dahulu:</p>
                <code className="block rounded bg-background/60 px-2 py-1 font-mono text-[10.5px] text-foreground">
                  {isGitLab
                    ? 'sudo apt install -y glab && glab auth login'
                    : 'sudo apt install -y gh && gh auth login'}
                </code>
              </div>
            )}
            {ghStatus && ghStatus.installed && !ghStatus.authenticated && (
              <div className="space-y-1.5 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-[11px] text-amber-200">
                <p className="font-medium">{providerName} CLI ({cliName}) belum login.</p>
                <code className="block rounded bg-background/60 px-2 py-1 font-mono text-[10.5px] text-foreground">
                  {cliName} auth login
                </code>
              </div>
            )}
            <div className="space-y-1.5">
              <label className="text-[11px] font-medium text-muted-foreground">Title</label>
              <div className="flex items-center gap-2">
                <Input
                  autoFocus
                  value={prTitle}
                  disabled={generatingPRTitle || creatingPR}
                  onChange={(e) => setPrTitle(e.target.value)}
                  placeholder={isGitLab ? 'Merge request title' : 'Pull request title'}
                  className="min-w-0 flex-1"
                />
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={generatingPRTitle || creatingPR}
                  onClick={() => void generatePRTitle()}
                  title={`Generate commit & ${reqKind} title with AI`}
                  className="shrink-0 gap-1.5 px-2.5"
                >
                  {generatingPRTitle ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : (
                    <Sparkles className="size-3.5" />
                  )}
                  <span className="text-[11px]">
                    {generatingPRTitle ? 'Generating…' : 'AI'}
                  </span>
                </Button>
              </div>
              {prError && (
                <p className="text-[11px] text-destructive">{prError}</p>
              )}
            </div>
            <div className="flex justify-end gap-2">
              <Button variant="outline" size="sm" disabled={creatingPR || generatingPRTitle} onClick={() => setPrDialogOpen(false)}>
                Cancel
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={
                  creatingPR ||
                  generatingPRTitle ||
                  (ghStatus !== null && (!ghStatus.installed || !ghStatus.authenticated))
                }
              >
                {creatingPR ? 'Creating…' : `Create ${reqKind}`}
              </Button>
            </div>
          </form>
        </Dialog>
        );
      })()}

      {toast && (
        <div
          key={toast.id}
          role="status"
          aria-live="polite"
          onClick={() => {
            if (toast.sessionId) {
              const target = sessions.find((s) => s.id === toast.sessionId);
              if (target) {
                setSelectedSessionId(target.id);
                setSelectedWorkspaceId(target.workspace_id);
                setActiveTab('main');
              }
              setToast(null);
            }
          }}
          className={cn(
            'fixed right-4 top-14 z-50 flex w-[340px] items-start gap-2.5 rounded-xl border bg-popover p-3.5 text-popover-foreground shadow-xl',
            toast.sessionId && 'cursor-pointer hover:bg-accent/30',
            toast.variant === 'error'
              ? 'border-destructive/40'
              : toast.variant === 'warning'
                ? 'border-warning/50'
                : 'border-border',
          )}
        >
          {toast.variant === 'error' ? (
            <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" />
          ) : toast.variant === 'warning' ? (
            <ShieldAlert className="mt-0.5 size-4 shrink-0 text-warning" />
          ) : (
            <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />
          )}
          <div className="min-w-0 flex-1">
            <div className="text-[12.5px] font-medium text-foreground">{toast.title}</div>
            <p className="mt-0.5 line-clamp-2 text-[11.5px] text-muted-foreground">{toast.body}</p>
          </div>
          <button
            type="button"
            aria-label="Dismiss notification"
            onClick={(e) => {
              e.stopPropagation();
              setToast(null);
            }}
            className="rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground"
          >
            <X className="size-3.5" />
          </button>
        </div>
      )}
      <ContextMenu />
      {addProjectOpen && (
        <Dialog
          onClose={() => {
            if (!addProjectSubmitting) setAddProjectOpen(false);
          }}
          title="Add project"
          description="Choose an environment and point to a repository folder."
        >
          <div className="space-y-4 px-5 py-4">
            <div className="space-y-1.5">
              <label htmlFor="add-project-env" className="text-xs font-medium text-foreground">
                Environment
              </label>
              <select
                id="add-project-env"
                value={addProjectEnv}
                disabled={addProjectSubmitting}
                onChange={(e) => {
                  remoteDirReqSeqRef.current += 1;
                  const next = e.target.value;
                  setAddProjectEnv(next);
                  setAddProjectError(null);
                  setRemoteDirCwd('');
                  setRemoteDirParent('');
                  setRemoteDirItems([]);
                  setRemoteDirError(null);
                  setRemoteDirShowHidden(false);
                  setRemoteDirHiddenCount(0);
                  if (next) {
                    void loadRemoteDirs(next, undefined, false);
                  } else {
                    setRemoteDirLoading(false);
                  }
                }}
                className="flex h-8 w-full rounded-md border border-input bg-background px-2.5 text-xs text-foreground outline-none focus:border-ring"
              >
                <option value="">Local (this machine)</option>
                {remoteHosts.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.name} ({h.user ? `${h.user}@` : ''}
                    {h.host})
                  </option>
                ))}
              </select>
            </div>

            {!addProjectEnv ? (
              <div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={addProjectSubmitting || pickingFolder}
                  onClick={() => {
                    setAddProjectOpen(false);
                    void (async () => {
                      if (activeRemoteHostId) {
                        const ok = await handleSwitchEnvironment(null);
                        if (!ok) return;
                      }
                      await handlePickFolder();
                    })();
                  }}
                >
                  Browse local folder…
                </Button>
              </div>
            ) : (
              <div className="space-y-1.5 rounded-md border border-border bg-muted/20 p-2">
                <div className="flex items-center justify-between gap-2 px-0.5">
                  <span className="truncate font-mono text-[11px] text-muted-foreground" title={remoteDirCwd || undefined}>
                    {remoteDirCwd || 'Remote folders'}
                  </span>
                  <button
                    type="button"
                    disabled={remoteDirLoading || addProjectSubmitting}
                    onClick={() => {
                      const next = !remoteDirShowHidden;
                      setRemoteDirShowHidden(next);
                      void loadRemoteDirs(addProjectEnv, remoteDirCwd || addProjectPath || undefined, next);
                    }}
                    className={cn(
                      'shrink-0 rounded px-1.5 py-0.5 text-[11px] transition-colors',
                      remoteDirShowHidden
                        ? 'bg-primary/15 text-primary'
                        : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                    )}
                  >
                    {remoteDirShowHidden ? 'Hide hidden' : 'Show hidden'}
                  </button>
                </div>
                {remoteDirError && (
                  <p className="px-0.5 text-[11px] text-destructive">{remoteDirError}</p>
                )}
                <div className="max-h-56 overflow-y-auto rounded border border-border/60 bg-background py-1">
                  {remoteDirCwd && remoteDirParent && remoteDirParent !== remoteDirCwd && (
                    <button
                      type="button"
                      disabled={remoteDirLoading}
                      onClick={() => void loadRemoteDirs(addProjectEnv, remoteDirParent)}
                      className="flex w-full items-center gap-2 px-2.5 py-1.5 text-left text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50"
                    >
                      <ArrowUpLeft className="h-3.5 w-3.5 shrink-0" />
                      <span className="font-mono">..</span>
                    </button>
                  )}
                  {remoteDirItems.map((name) => {
                    const nextPath =
                      remoteDirCwd && remoteDirCwd !== '/'
                        ? `${remoteDirCwd.replace(/\/+$/, '')}/${name}`
                        : `/${name}`;
                    const isHidden = name.startsWith('.');
                    return (
                      <button
                        key={name}
                        type="button"
                        disabled={remoteDirLoading}
                        onClick={() => void loadRemoteDirs(addProjectEnv, nextPath)}
                        className={cn(
                          'flex w-full items-center gap-2 px-2.5 py-1.5 text-left text-xs transition-colors hover:bg-muted disabled:opacity-50',
                          isHidden ? 'text-muted-foreground' : 'text-foreground',
                        )}
                      >
                        <Folder className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                        <span className="truncate font-mono">{name}</span>
                      </button>
                    );
                  })}
                  {remoteDirLoading && remoteDirItems.length === 0 && (
                    <div className="flex items-center gap-2 px-2.5 py-2 text-xs text-muted-foreground">
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      <span>Loading folders…</span>
                    </div>
                  )}
                  {!remoteDirLoading && remoteDirItems.length === 0 && !remoteDirError && (
                    <div className="flex items-center justify-between gap-2 px-2.5 py-2 text-xs text-muted-foreground">
                      <span>
                        {!remoteDirShowHidden && remoteDirHiddenCount > 0
                          ? `No visible subdirectories (${remoteDirHiddenCount} hidden)`
                          : 'No subdirectories'}
                      </span>
                      {!remoteDirShowHidden && remoteDirHiddenCount > 0 && (
                        <button
                          type="button"
                          onClick={() => {
                            setRemoteDirShowHidden(true);
                            void loadRemoteDirs(addProjectEnv, remoteDirCwd || addProjectPath || undefined, true);
                          }}
                          className="shrink-0 text-[11px] font-medium text-primary hover:underline"
                        >
                          Show hidden
                        </button>
                      )}
                    </div>
                  )}
                </div>
              </div>
            )}

            <div className="space-y-1">
              <label htmlFor="add-project-path" className="text-xs font-medium text-foreground">
                {addProjectEnv ? 'Remote folder path' : 'Folder path'}
              </label>
              <div className="flex items-center gap-1.5">
                <Input
                  id="add-project-path"
                  value={addProjectPath}
                  disabled={addProjectSubmitting}
                  onChange={(e) => setAddProjectPath(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void handleSubmitAddProject();
                    }
                  }}
                  placeholder={addProjectEnv ? '/home/ubuntu/my-project' : '/path/to/repo'}
                  className="h-8 font-mono text-xs"
                />
                {addProjectEnv && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="h-8 shrink-0 px-2.5 text-xs"
                    disabled={remoteDirLoading || addProjectSubmitting}
                    onClick={() => void loadRemoteDirs(addProjectEnv, addProjectPath || undefined)}
                  >
                    {remoteDirLoading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : 'Open'}
                  </Button>
                )}
              </div>
            </div>

            <div className="space-y-1">
              <label htmlFor="add-project-name" className="text-xs font-medium text-foreground">
                Name (optional)
              </label>
              <Input
                id="add-project-name"
                value={addProjectName}
                disabled={addProjectSubmitting}
                onChange={(e) => setAddProjectName(e.target.value)}
                placeholder="Defaults to folder name"
                className="h-8 text-xs"
              />
            </div>

            {addProjectError && (
              <p className="text-xs text-destructive">{addProjectError}</p>
            )}

            <div className="flex items-center justify-end gap-2 pt-1">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={addProjectSubmitting}
                onClick={() => setAddProjectOpen(false)}
              >
                Cancel
              </Button>
              <Button
                type="button"
                size="sm"
                disabled={addProjectSubmitting || !addProjectPath.trim()}
                onClick={() => void handleSubmitAddProject()}
              >
                {addProjectSubmitting ? 'Adding…' : 'Add project'}
              </Button>
            </div>
          </div>
        </Dialog>
      )}
      </div>
      <SplashScreen ready={bootReady} onDone={handleSplashDone} />
    </>
  );
}

export default App;
