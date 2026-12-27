import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import {
  Archive,
  ArchiveRestore,
  ArrowUpCircle,
  Brain,
  ChevronRight,
  Copy,
  Folder,
  FolderOpen,
  FolderPlus,
  GitFork,
  Loader2,
  PanelLeftClose,
  Pencil,
  Pin,
  PinOff,
  RefreshCw,
  Search,
  Settings,
  ShieldAlert,
  Sparkles,
  Square,
  SquarePen,
  Trash2,
  UserRound,
} from 'lucide-react';
import { LiteCodeLogo } from '../components/LiteCodeLogo';
import { AntigravityMark, ProviderMark } from '../components/ModelPickerPopover';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input, Kbd } from '../components/ui/input';
import { cn, relativeTime } from '../lib/utils';
import {
  RESEARCH_WORKSPACE_ID,
  type ACPStatus,
  type Session,
  type SessionStatus,
  type UpdateStatus,
  type Workspace,
} from '../types/api';

interface ThreadSidebarProps {
  workspaces: Workspace[];
  sessions: Session[];
  workingSessionIds?: Record<string, boolean>;
  selectedSessionId: string | null;
  selectedWorkspaceId: string | null;
  acpStatus: ACPStatus | null;
  updateStatus?: UpdateStatus | null;
  pinnedIds: string[];
  archivedIds: string[];
  onTogglePin: (id: string) => void;
  onToggleArchive: (id: string) => void;
  onSelectSession: (session: Session) => void;
  onNewThread: (workspaceId?: string, repoSubpath?: string) => void;
  onSpawnSubagent: (parentSession: Session) => void;
  onRenameSession: (id: string, title: string) => Promise<void>;
  onRegenerateTitle: (id: string) => Promise<void>;
  onStopSession: (id: string) => Promise<void>;
  onDeleteSession: (id: string) => Promise<void>;
  onOpenAddRepo: () => void;
  onOpenAccount: () => void;
  onOpenSkills: () => void;
  activeSkillsCount?: number;
  onOpenSettings: () => void;
  onOpenUpdate?: () => void;
  onRestartUpdate?: () => void;
  restartingUpdate?: boolean;
  onCollapse: () => void;
}

const dotClass: Record<SessionStatus, string> = {
  running: 'bg-info animate-pulse',
  idle: 'bg-muted-foreground/50',
  completed: 'bg-success',
  error: 'bg-destructive',
};

const MOD_KEY = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl ';

const PROJECT_ORDER_KEY = 'litecode:project-order';

function loadProjectOrder(): string[] {
  try {
    const raw = localStorage.getItem(PROJECT_ORDER_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === 'string') : [];
  } catch {
    return [];
  }
}

interface Group {
  id: string;
  name: string;
  subRepos: string[];
  threads: Session[];
}

export function ThreadSidebar({
  workspaces,
  sessions,
  workingSessionIds = {},
  selectedSessionId,
  selectedWorkspaceId,
  acpStatus,
  updateStatus,
  pinnedIds,
  archivedIds,
  onTogglePin,
  onToggleArchive,
  onSelectSession,
  onNewThread,
  onSpawnSubagent,
  onRenameSession,
  onRegenerateTitle,
  onStopSession,
  onDeleteSession,
  onOpenAddRepo,
  onOpenAccount,
  onOpenSkills,
  activeSkillsCount = 0,
  onOpenSettings,
  onOpenUpdate,
  onRestartUpdate,
  restartingUpdate = false,
  onCollapse,
}: ThreadSidebarProps) {
  const [query, setQuery] = useState('');
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const [showArchived, setShowArchived] = useState(false);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const [contextMenu, setContextMenu] = useState<{ sessionId: string; x: number; y: number } | null>(null);
  const [menuPos, setMenuPos] = useState<{ left: number; top: number } | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const [regeneratingIds, setRegeneratingIds] = useState<Set<string>>(new Set());
  const [stoppingIds, setStoppingIds] = useState<Set<string>>(new Set());
  const [renameTarget, setRenameTarget] = useState<{ id: string; title: string } | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const [renaming, setRenaming] = useState(false);
  const [projectOrder, setProjectOrder] = useState<string[]>(loadProjectOrder);
  const [dragProjectId, setDragProjectId] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState<{ id: string; pos: 'above' | 'below' } | null>(null);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => {
    if (!contextMenu) return;
    const close = () => setContextMenu(null);
    const onPointerDown = (e: globalThis.MouseEvent) => {
      if (menuRef.current && e.target instanceof Node && menuRef.current.contains(e.target)) {
        return;
      }
      setContextMenu(null);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setContextMenu(null);
    };
    document.addEventListener('mousedown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('blur', close);
    window.addEventListener('resize', close);
    window.addEventListener('scroll', close, true);
    return () => {
      document.removeEventListener('mousedown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('blur', close);
      window.removeEventListener('resize', close);
      window.removeEventListener('scroll', close, true);
    };
  }, [contextMenu]);

  useLayoutEffect(() => {
    if (!contextMenu || !menuRef.current) return;
    const rect = menuRef.current.getBoundingClientRect();
    const margin = 8;
    const left = Math.max(margin, Math.min(contextMenu.x, window.innerWidth - rect.width - margin));
    const top = Math.max(margin, Math.min(contextMenu.y, window.innerHeight - rect.height - margin));
    setMenuPos({ left, top });
  }, [contextMenu]);

  function openContextMenu(session: Session, e: MouseEvent) {
    e.preventDefault();
    setMenuPos({ left: e.clientX, top: e.clientY });
    setContextMenu({ sessionId: session.id, x: e.clientX, y: e.clientY });
  }

  function handleTriggerRegenerate(id: string) {
    if (regeneratingIds.has(id)) return;
    setRegeneratingIds((prev) => new Set(prev).add(id));
    void onRegenerateTitle(id).finally(() => {
      setRegeneratingIds((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    });
  }

  function handleTriggerStop(id: string) {
    if (stoppingIds.has(id)) return;
    setStoppingIds((prev) => new Set(prev).add(id));
    void onStopSession(id).finally(() => {
      setStoppingIds((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    });
  }

  function openRenameDialog(session: Session) {
    setRenameTarget({ id: session.id, title: session.title || session.branch_name });
    setRenameValue(session.title || session.branch_name);
  }

  async function submitRename() {
    if (!renameTarget || renaming) return;
    const trimmed = renameValue.trim();
    if (!trimmed) return;
    setRenaming(true);
    try {
      await onRenameSession(renameTarget.id, trimmed);
      setRenameTarget(null);
    } finally {
      setRenaming(false);
    }
  }

  const menuSession = contextMenu ? (sessions.find((s) => s.id === contextMenu.sessionId) ?? null) : null;
  const menuWorking = menuSession
    ? workingSessionIds[menuSession.id] !== undefined
      ? workingSessionIds[menuSession.id]
      : menuSession.is_working !== undefined
        ? menuSession.is_working
        : menuSession.status === 'running'
    : false;
  const canStopMenuSession = Boolean(
    menuSession && (menuWorking || menuSession.status === 'running') && !stoppingIds.has(menuSession.id),
  );

  const pinnedSet = useMemo(() => new Set(pinnedIds), [pinnedIds]);
  const archivedSet = useMemo(() => new Set(archivedIds), [archivedIds]);
  const workspaceNames = useMemo(() => {
    const m = new Map(workspaces.map((w) => [w.id, w.name]));
    m.set(RESEARCH_WORKSPACE_ID, 'Research');
    return m;
  }, [workspaces]);

  const { groups, researchThreads, pinnedThreads, archivedThreads, childrenByParent } = useMemo(() => {
    const q = query.trim().toLowerCase();
    const match = (s: Session) =>
      !q ||
      s.title.toLowerCase().includes(q) ||
      (s.role ?? '').toLowerCase().includes(q) ||
      s.branch_name.toLowerCase().includes(q) ||
      s.agent_command.toLowerCase().includes(q);

    const sessionById = new Map(sessions.map((s) => [s.id, s]));
    const childMap = new Map<string, Session[]>();
    for (const s of sessions) {
      if (s.parent_session_id && sessionById.has(s.parent_session_id) && !archivedSet.has(s.id)) {
        const list = childMap.get(s.parent_session_id);
        if (list) list.push(s);
        else childMap.set(s.parent_session_id, [s]);
      }
    }
    for (const list of childMap.values()) {
      list.sort((a, b) => a.created_at.localeCompare(b.created_at));
    }

    const subtreeMatches = (s: Session): boolean => {
      if (match(s)) return true;
      const kids = childMap.get(s.id);
      return kids ? kids.some((k) => subtreeMatches(k)) : false;
    };

    const pinned = sessions.filter((s) => pinnedSet.has(s.id) && !archivedSet.has(s.id) && match(s));
    const archived = sessions.filter((s) => archivedSet.has(s.id) && match(s));

    const isTopLevel = (s: Session) =>
      !s.parent_session_id || !sessionById.has(s.parent_session_id);

    const research = sessions.filter(
      (s) =>
        s.workspace_id === RESEARCH_WORKSPACE_ID &&
        isTopLevel(s) &&
        !archivedSet.has(s.id) &&
        (subtreeMatches(s) || 'research'.includes(q) || 'reasoning'.includes(q)),
    );

    const known = new Set(workspaces.map((w) => w.id));
    known.add(RESEARCH_WORKSPACE_ID);
    const list: Group[] = workspaces.map((w) => ({
      id: w.id,
      name: w.name,
      subRepos: w.sub_repos ?? [],
      threads: sessions.filter(
        (s) =>
          s.workspace_id === w.id &&
          isTopLevel(s) &&
          !archivedSet.has(s.id) &&
          (subtreeMatches(s) ||
            w.name.toLowerCase().includes(q) ||
            (s.repo_subpath ?? '').toLowerCase().includes(q)),
      ),
    }));
    const orderIndex = new Map(projectOrder.map((id, i) => [id, i]));
    list.sort((a, b) => {
      const ia = orderIndex.get(a.id);
      const ib = orderIndex.get(b.id);
      if (ia !== undefined && ib !== undefined) return ia - ib;
      if (ia !== undefined) return -1;
      if (ib !== undefined) return 1;
      return 0;
    });

    const orphans = sessions.filter(
      (s) => !known.has(s.workspace_id) && isTopLevel(s) && !archivedSet.has(s.id) && subtreeMatches(s),
    );
    if (orphans.length > 0) list.push({ id: '__orphans', name: 'Unknown repository', subRepos: [], threads: orphans });
    return {
      groups: q
        ? list.filter((g) => g.threads.length > 0 || g.subRepos.some((r) => r.toLowerCase().includes(q)))
        : list,
      researchThreads: research,
      pinnedThreads: pinned,
      archivedThreads: archived,
      childrenByParent: childMap,
    };
  }, [workspaces, sessions, query, pinnedSet, archivedSet, projectOrder]);

  function handleProjectDrop(targetId: string, pos: 'above' | 'below') {
    if (!dragProjectId || dragProjectId === targetId || targetId === '__orphans') return;
    const orderIndex = new Map(projectOrder.map((id, i) => [id, i]));
    const orderedIds = workspaces
      .map((w) => w.id)
      .sort((a, b) => {
        const ia = orderIndex.get(a);
        const ib = orderIndex.get(b);
        if (ia !== undefined && ib !== undefined) return ia - ib;
        if (ia !== undefined) return -1;
        if (ib !== undefined) return 1;
        return 0;
      });
    const fromIdx = orderedIds.indexOf(dragProjectId);
    if (fromIdx === -1) return;
    orderedIds.splice(fromIdx, 1);
    const toIdx = orderedIds.indexOf(targetId);
    if (toIdx === -1) return;
    orderedIds.splice(pos === 'above' ? toIdx : toIdx + 1, 0, dragProjectId);
    setProjectOrder(orderedIds);
    try {
      localStorage.setItem(PROJECT_ORDER_KEY, JSON.stringify(orderedIds));
    } catch {
      // ignore storage quota / privacy mode errors
    }
  }

  function toggle(id: string) {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  return (
    <aside className="flex h-full w-[268px] shrink-0 flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground">
      {/* Brand */}
      <div className="flex h-11 items-center justify-between px-3">
        <div className="flex items-center gap-2">
          <LiteCodeLogo className="size-5" />
          <span className="text-[13px] font-semibold tracking-tight">LiteCode</span>
          <span className="rounded border border-border px-1 font-mono text-[9px] uppercase text-muted-foreground">
            alpha
          </span>
        </div>
        <div className="flex items-center">
          <Button variant="ghost" size="icon-sm" title="New thread" onClick={() => onNewThread()}>
            <SquarePen className="size-4" />
          </Button>
          <Button variant="ghost" size="icon-sm" title="Hide sidebar" onClick={onCollapse}>
            <PanelLeftClose className="size-4" />
          </Button>
        </div>
      </div>

      {/* Search */}
      <div className="px-2 pb-2">
        <label className="flex h-8 items-center gap-2 rounded-md border border-transparent bg-sidebar-accent/60 px-2.5 text-muted-foreground focus-within:border-border">
          <Search className="size-3.5 shrink-0" />
          <input
            ref={searchRef}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search threads"
            className="min-w-0 flex-1 bg-transparent text-xs text-foreground outline-none placeholder:text-muted-foreground"
          />
          <Kbd>{MOD_KEY}K</Kbd>
        </label>
      </div>

      <div className="flex-1 overflow-y-auto px-2 pb-2">
        {pinnedThreads.length > 0 && (
          <div className="mb-1">
            <SectionLabel>
              <span className="flex items-center gap-1.5">
                <Pin className="size-3" />
                Pinned
              </span>
              <span className="text-[10px] text-muted-foreground/70">{pinnedThreads.length}</span>
            </SectionLabel>
            <ul className="space-y-px">
              {pinnedThreads.map((s) => (
                <ThreadRow
                  key={`pin-${s.id}`}
                  session={s}
                  workspaceName={workspaceNames.get(s.workspace_id)}
                  working={workingSessionIds[s.id]}
                  regenerating={regeneratingIds.has(s.id)}
                  stopping={stoppingIds.has(s.id)}
                  contextOpen={contextMenu?.sessionId === s.id}
                  active={s.id === selectedSessionId}
                  pinned
                  archived={false}
                  onTogglePin={() => onTogglePin(s.id)}
                  onToggleArchive={() => onToggleArchive(s.id)}
                  onSelect={() => onSelectSession(s)}
                  onSpawnSubagent={() => onSpawnSubagent(s)}
                  onDelete={() => void onDeleteSession(s.id)}
                  onContextMenu={(e) => openContextMenu(s, e)}
                />
              ))}
            </ul>
          </div>
        )}

        {(!query.trim() || researchThreads.length > 0) && (() => {
          const researchOpen = !collapsed.has(RESEARCH_WORKSPACE_ID) || query.trim() !== '';
          return (
            <div className="mb-1.5">
              <SectionLabel>
                <button
                  type="button"
                  onClick={() => toggle(RESEARCH_WORKSPACE_ID)}
                  className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left hover:text-foreground"
                >
                  <span className="truncate">Research</span>
                  {researchThreads.length > 0 && (
                    <span className="text-[10px] text-muted-foreground/70">
                      {researchThreads.length}
                    </span>
                  )}
                </button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  title="New research thread"
                  onClick={() => onNewThread(RESEARCH_WORKSPACE_ID)}
                >
                  <SquarePen className="size-3.5" />
                </Button>
              </SectionLabel>

              <div
                className={cn(
                  'grid transition-[grid-template-rows,opacity] duration-200 ease-[cubic-bezier(0.22,1,0.36,1)]',
                  researchOpen ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0',
                )}
              >
                <div className="ml-3 min-h-0 overflow-hidden border-l border-sidebar-border pl-1.5">
                  {researchThreads.length === 0 ? (
                    <button
                      type="button"
                      onClick={() => onNewThread(RESEARCH_WORKSPACE_ID)}
                      className={cn(
                        'flex w-full cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-xs transition-colors',
                        selectedSessionId === null && selectedWorkspaceId === RESEARCH_WORKSPACE_ID
                          ? 'bg-sidebar-accent text-foreground'
                          : 'text-muted-foreground hover:bg-sidebar-accent/60 hover:text-foreground',
                      )}
                    >
                      <Brain className="size-3.5 shrink-0 opacity-75" />
                      <span className="truncate">Start a research chat…</span>
                    </button>
                  ) : (
                    <ul className="space-y-px">
                      {researchThreads.map((s) => (
                        <ThreadTree
                          key={s.id}
                          session={s}
                          workspaceName="Research"
                          childrenByParent={childrenByParent}
                          workingSessionIds={workingSessionIds}
                          regeneratingIds={regeneratingIds}
                          stoppingIds={stoppingIds}
                          contextMenuSessionId={contextMenu?.sessionId ?? null}
                          selectedSessionId={selectedSessionId}
                          pinnedSet={pinnedSet}
                          onTogglePin={onTogglePin}
                          onToggleArchive={onToggleArchive}
                          onSelectSession={onSelectSession}
                          onSpawnSubagent={onSpawnSubagent}
                          onDeleteSession={onDeleteSession}
                          onContextMenu={openContextMenu}
                          depth={0}
                        />
                      ))}
                    </ul>
                  )}
                </div>
              </div>
            </div>
          );
        })()}

        <SectionLabel>
          <span>Projects</span>
          <Button variant="ghost" size="icon-xs" title="Add project" onClick={onOpenAddRepo}>
            <FolderPlus className="size-3.5" />
          </Button>
        </SectionLabel>

        {groups.length === 0 ? (
          <p className="px-2 py-6 text-center text-xs text-muted-foreground">
            {workspaces.length === 0 ? 'Add a Git repository to get started.' : 'No matching threads.'}
          </p>
        ) : (
          <ul className="space-y-0.5">
            {groups.map((g) => {
              const isOpen = !collapsed.has(g.id) || query.trim() !== '';
              const isActiveProject = g.id === selectedWorkspaceId;
              const isDraggable = g.id !== '__orphans';
              const isDragging = dragProjectId === g.id;
              const dropPos = dragOver?.id === g.id && dragProjectId !== g.id ? dragOver.pos : null;
              return (
                <li
                  key={g.id}
                  draggable={isDraggable}
                  onDragStart={(e) => {
                    if (!isDraggable) return;
                    setDragProjectId(g.id);
                    e.dataTransfer.effectAllowed = 'move';
                    e.dataTransfer.setData('text/plain', g.id);
                  }}
                  onDragOver={(e) => {
                    if (!isDraggable || !dragProjectId || dragProjectId === g.id) return;
                    e.preventDefault();
                    e.dataTransfer.dropEffect = 'move';
                    const rect = e.currentTarget.getBoundingClientRect();
                    const pos = e.clientY < rect.top + rect.height / 2 ? 'above' : 'below';
                    setDragOver((prev) => (prev?.id === g.id && prev.pos === pos ? prev : { id: g.id, pos }));
                  }}
                  onDragLeave={(e) => {
                    if (!e.currentTarget.contains(e.relatedTarget as Node)) {
                      setDragOver((prev) => (prev?.id === g.id ? null : prev));
                    }
                  }}
                  onDrop={(e) => {
                    if (!isDraggable || !dragProjectId) return;
                    e.preventDefault();
                    handleProjectDrop(g.id, dragOver?.id === g.id ? dragOver.pos : 'below');
                    setDragProjectId(null);
                    setDragOver(null);
                  }}
                  onDragEnd={() => {
                    setDragProjectId(null);
                    setDragOver(null);
                  }}
                  className={cn(
                    'relative',
                    isDragging && 'opacity-50',
                    dropPos === 'above' && 'before:absolute before:inset-x-1 before:top-0 before:h-0.5 before:rounded-full before:bg-primary',
                    dropPos === 'below' && 'after:absolute after:inset-x-1 after:bottom-0 after:h-0.5 after:rounded-full after:bg-primary',
                  )}
                >
                  <div
                    className={cn(
                      'group/project flex h-7 items-center gap-1 rounded-md pl-1 pr-1 text-[13px] hover:bg-sidebar-accent',
                      isActiveProject && 'text-foreground',
                    )}
                  >
                    <button
                      type="button"
                      onClick={() => toggle(g.id)}
                      className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left"
                    >
                      <ChevronRight
                        className={cn('size-3.5 shrink-0 text-muted-foreground transition-transform', isOpen && 'rotate-90')}
                      />
                      {isOpen ? (
                        <FolderOpen className="size-3.5 shrink-0 text-muted-foreground" />
                      ) : (
                        <Folder className="size-3.5 shrink-0 text-muted-foreground" />
                      )}
                      <span className="truncate font-medium">{g.name}</span>
                      <span className="text-[11px] text-muted-foreground/70">{g.threads.length || ''}</span>
                    </button>
                    {g.id !== '__orphans' && (
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title={`New thread in ${g.name}`}
                        onClick={() => onNewThread(g.id)}
                        className="opacity-0 group-hover/project:opacity-100"
                      >
                        <SquarePen className="size-3.5" />
                      </Button>
                    )}
                  </div>

                  <div
                    className={cn(
                      'grid transition-[grid-template-rows,opacity] duration-200 ease-[cubic-bezier(0.22,1,0.36,1)]',
                      isOpen ? 'mb-1 grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0',
                    )}
                  >
                    <ul className="ml-3 min-h-0 space-y-px overflow-hidden border-l border-sidebar-border pl-1.5">
                      {g.subRepos.length > 0 ? (
                        <>
                          {g.threads
                            .filter((s) => !s.repo_subpath || !g.subRepos.includes(s.repo_subpath))
                            .map((s) => (
                              <ThreadTree
                                key={s.id}
                                session={s}
                                workspaceName={g.name}
                                childrenByParent={childrenByParent}
                                workingSessionIds={workingSessionIds}
                                regeneratingIds={regeneratingIds}
                                stoppingIds={stoppingIds}
                                contextMenuSessionId={contextMenu?.sessionId ?? null}
                                selectedSessionId={selectedSessionId}
                                pinnedSet={pinnedSet}
                                onTogglePin={onTogglePin}
                                onToggleArchive={onToggleArchive}
                                onSelectSession={onSelectSession}
                                onSpawnSubagent={onSpawnSubagent}
                                onDeleteSession={onDeleteSession}
                                onContextMenu={openContextMenu}
                                depth={0}
                              />
                            ))}
                          {g.subRepos.map((sub) => {
                            const subKey = `${g.id}::${sub}`;
                            const subThreads = g.threads.filter((s) => s.repo_subpath === sub);
                            const subOpen = !collapsed.has(subKey) || query.trim() !== '';
                            return (
                              <li key={subKey}>
                                <div className="group/subrepo flex h-6.5 items-center gap-1 rounded-md pl-1 pr-1 text-[12px] text-muted-foreground hover:bg-sidebar-accent hover:text-foreground">
                                  <button
                                    type="button"
                                    onClick={() => toggle(subKey)}
                                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left"
                                  >
                                    <ChevronRight
                                      className={cn(
                                        'size-3 shrink-0 text-muted-foreground transition-transform',
                                        subOpen && 'rotate-90',
                                      )}
                                    />
                                    {subOpen ? (
                                      <FolderOpen className="size-3 shrink-0 text-muted-foreground" />
                                    ) : (
                                      <Folder className="size-3 shrink-0 text-muted-foreground" />
                                    )}
                                    <span className="truncate font-medium">{sub}</span>
                                    <span className="text-[10px] text-muted-foreground/70">
                                      {subThreads.length || ''}
                                    </span>
                                  </button>
                                  <Button
                                    variant="ghost"
                                    size="icon-xs"
                                    title={`New thread in ${g.name}/${sub}`}
                                    onClick={() => onNewThread(g.id, sub)}
                                    className="opacity-0 group-hover/subrepo:opacity-100"
                                  >
                                    <SquarePen className="size-3" />
                                  </Button>
                                </div>
                                {subOpen && subThreads.length > 0 && (
                                  <ul className="ml-2.5 space-y-px border-l border-sidebar-border/80 pl-1.5">
                                    {subThreads.map((s) => (
                                      <ThreadTree
                                        key={s.id}
                                        session={s}
                                        workspaceName={`${g.name}/${sub}`}
                                        childrenByParent={childrenByParent}
                                        workingSessionIds={workingSessionIds}
                                        regeneratingIds={regeneratingIds}
                                        stoppingIds={stoppingIds}
                                        contextMenuSessionId={contextMenu?.sessionId ?? null}
                                        selectedSessionId={selectedSessionId}
                                        pinnedSet={pinnedSet}
                                        onTogglePin={onTogglePin}
                                        onToggleArchive={onToggleArchive}
                                        onSelectSession={onSelectSession}
                                        onSpawnSubagent={onSpawnSubagent}
                                        onDeleteSession={onDeleteSession}
                                        onContextMenu={openContextMenu}
                                        depth={0}
                                      />
                                    ))}
                                  </ul>
                                )}
                              </li>
                            );
                          })}
                        </>
                      ) : (
                        <>
                          {g.threads.length === 0 && (
                            <li className="px-2 py-1 text-[11px] text-muted-foreground/70">No threads</li>
                          )}
                          {g.threads.map((s) => (
                            <ThreadTree
                              key={s.id}
                              session={s}
                              workspaceName={g.name}
                              childrenByParent={childrenByParent}
                              workingSessionIds={workingSessionIds}
                              regeneratingIds={regeneratingIds}
                              stoppingIds={stoppingIds}
                              contextMenuSessionId={contextMenu?.sessionId ?? null}
                              selectedSessionId={selectedSessionId}
                              pinnedSet={pinnedSet}
                              onTogglePin={onTogglePin}
                              onToggleArchive={onToggleArchive}
                              onSelectSession={onSelectSession}
                              onSpawnSubagent={onSpawnSubagent}
                              onDeleteSession={onDeleteSession}
                              onContextMenu={openContextMenu}
                              depth={0}
                            />
                          ))}
                        </>
                      )}
                    </ul>
                  </div>
                </li>
              );
            })}
          </ul>
        )}

        {archivedThreads.length > 0 && (
          <div className="mt-2 border-t border-sidebar-border pt-1">
            <button
              type="button"
              onClick={() => setShowArchived((v) => !v)}
              className="flex h-7 w-full cursor-pointer items-center gap-1.5 rounded-md px-2 text-[11px] font-medium text-muted-foreground hover:bg-sidebar-accent hover:text-foreground"
            >
              <ChevronRight className={cn('size-3 transition-transform', showArchived && 'rotate-90')} />
              <Archive className="size-3" />
              <span>Archived</span>
              <span className="ml-auto text-[10px] text-muted-foreground/70">{archivedThreads.length}</span>
            </button>
            {showArchived && (
              <ul className="mt-0.5 space-y-px">
                {archivedThreads.map((s) => (
                  <ThreadRow
                    key={`arch-${s.id}`}
                    session={s}
                    workspaceName={workspaceNames.get(s.workspace_id)}
                    working={workingSessionIds[s.id]}
                    regenerating={regeneratingIds.has(s.id)}
                    stopping={stoppingIds.has(s.id)}
                    contextOpen={contextMenu?.sessionId === s.id}
                    active={s.id === selectedSessionId}
                    pinned={pinnedSet.has(s.id)}
                    archived
                    onTogglePin={() => onTogglePin(s.id)}
                    onToggleArchive={() => onToggleArchive(s.id)}
                    onSelect={() => onSelectSession(s)}
                    onSpawnSubagent={() => onSpawnSubagent(s)}
                    onDelete={() => void onDeleteSession(s.id)}
                    onContextMenu={(e) => openContextMenu(s, e)}
                  />
                ))}
              </ul>
            )}
          </div>
        )}
      </div>

      {updateStatus?.update_available && (
        <div className="mx-2 mb-1.5 flex items-center justify-between gap-2 rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-1.5 text-xs">
          <div className="flex min-w-0 items-center gap-1.5 text-emerald-400">
            <ArrowUpCircle className="size-3.5 shrink-0" />
            <span className="truncate font-medium">
              {updateStatus.pending_restart_version
                ? `v${updateStatus.pending_restart_version} ready`
                : `v${updateStatus.latest_version} available`}
            </span>
          </div>
          <Button
            size="xs"
            disabled={restartingUpdate}
            onClick={
              updateStatus.pending_restart_version && onRestartUpdate
                ? onRestartUpdate
                : (onOpenUpdate ?? onOpenSettings)
            }
            className="h-6 shrink-0 bg-emerald-600 px-2 text-[11px] text-white hover:bg-emerald-500"
          >
            {restartingUpdate ? (
              <>
                <Loader2 className="size-3 animate-spin" />
                Restarting
              </>
            ) : updateStatus.pending_restart_version ? (
              'Restart'
            ) : (
              'Update'
            )}
          </Button>
        </div>
      )}

      {/* Footer */}
      <div className="flex items-center justify-between gap-1 border-t border-sidebar-border p-2">
        <Button variant="ghost" size="sm" onClick={onOpenAccount} title="Isolated ACP account" className="min-w-0">
          <span className="relative">
            <UserRound className="size-3.5" />
            <span
              className={cn(
                'absolute -right-0.5 -bottom-0.5 size-1.5 rounded-full ring-2 ring-sidebar',
                acpStatus?.authenticated ? 'bg-success' : 'bg-warning',
              )}
            />
          </span>
          <span className="truncate">{acpStatus?.authenticated ? 'ACP account' : 'Sign in to ACP'}</span>
        </Button>
        <div className="flex shrink-0 items-center gap-0.5">
          <Button
            variant="ghost"
            size="icon-sm"
            title={
              activeSkillsCount > 0
                ? `Global Skills (${activeSkillsCount} active)`
                : 'Global & Workspace Skills'
            }
            onClick={onOpenSkills}
            className={cn('relative', activeSkillsCount > 0 && 'text-amber-300')}
          >
            <Sparkles className="size-4" />
            {activeSkillsCount > 0 && (
              <span className="absolute -right-0.5 -top-0.5 flex size-3.5 items-center justify-center rounded-full bg-amber-500 font-mono text-[9px] font-bold text-black">
                {activeSkillsCount}
              </span>
            )}
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            title={updateStatus?.update_available ? `Settings (Update v${updateStatus.latest_version} available)` : 'Settings'}
            onClick={onOpenSettings}
            className="relative"
          >
            <Settings className="size-4" />
            {updateStatus?.update_available && (
              <span className="absolute right-1 top-1 size-1.5 rounded-full bg-emerald-500" />
            )}
          </Button>
        </div>
      </div>

      {menuSession && menuPos && (
        <div
          ref={menuRef}
          role="menu"
          aria-label="Thread actions"
          style={{ left: menuPos.left, top: menuPos.top }}
          onMouseDown={(e) => e.preventDefault()}
          onContextMenu={(e) => {
            e.preventDefault();
            e.stopPropagation();
          }}
          className="fixed z-[100] min-w-[200px] select-none rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-xl"
        >
          <ThreadMenuItem
            icon={
              pinnedSet.has(menuSession.id) ? (
                <PinOff className="size-3.5 shrink-0 text-muted-foreground" />
              ) : (
                <Pin className="size-3.5 shrink-0 text-muted-foreground" />
              )
            }
            label={pinnedSet.has(menuSession.id) ? 'Unpin' : 'Pin'}
            onClick={() => {
              setContextMenu(null);
              onTogglePin(menuSession.id);
            }}
          />
          <ThreadMenuItem
            icon={
              archivedSet.has(menuSession.id) ? (
                <ArchiveRestore className="size-3.5 shrink-0 text-muted-foreground" />
              ) : (
                <Archive className="size-3.5 shrink-0 text-muted-foreground" />
              )
            }
            label={archivedSet.has(menuSession.id) ? 'Unarchive' : 'Archive'}
            onClick={() => {
              setContextMenu(null);
              onToggleArchive(menuSession.id);
            }}
          />
          <ThreadMenuItem
            icon={<Pencil className="size-3.5 shrink-0 text-muted-foreground" />}
            label="Rename…"
            onClick={() => {
              setContextMenu(null);
              openRenameDialog(menuSession);
            }}
          />
          <ThreadMenuItem
            icon={
              <RefreshCw
                className={cn(
                  'size-3.5 shrink-0 text-muted-foreground',
                  regeneratingIds.has(menuSession.id) && 'animate-spin',
                )}
              />
            }
            label={regeneratingIds.has(menuSession.id) ? 'Regenerating title…' : 'Regenerate title'}
            disabled={regeneratingIds.has(menuSession.id)}
            onClick={() => {
              setContextMenu(null);
              handleTriggerRegenerate(menuSession.id);
            }}
          />
          <ThreadMenuItem
            icon={<GitFork className="size-3.5 shrink-0 text-muted-foreground" />}
            label="Spawn sub-agent"
            onClick={() => {
              setContextMenu(null);
              onSpawnSubagent(menuSession);
            }}
          />
          <ThreadMenuItem
            icon={<Copy className="size-3.5 shrink-0 text-muted-foreground" />}
            label="Copy title"
            onClick={() => {
              const text = menuSession.title || menuSession.branch_name;
              setContextMenu(null);
              if (text && navigator.clipboard?.writeText) {
                void navigator.clipboard.writeText(text).catch(() => {});
              }
            }}
          />
          <div role="separator" className="my-1 border-t border-border" />
          <ThreadMenuItem
            icon={<Square className="size-3.5 shrink-0 text-muted-foreground" />}
            label={stoppingIds.has(menuSession.id) ? 'Stopping agent…' : 'Stop agent'}
            disabled={!canStopMenuSession}
            onClick={() => {
              setContextMenu(null);
              handleTriggerStop(menuSession.id);
            }}
          />
          <div role="separator" className="my-1 border-t border-border" />
          <ThreadMenuItem
            icon={<Trash2 className="size-3.5 shrink-0" />}
            label="Delete"
            destructive
            onClick={() => {
              setContextMenu(null);
              void onDeleteSession(menuSession.id);
            }}
          />
        </div>
      )}

      {renameTarget && (
        <Dialog
          title="Rename thread"
          onClose={() => !renaming && setRenameTarget(null)}
          className="max-w-sm"
          compact
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void submitRename();
            }}
            className="space-y-4 px-5 pb-5 pt-2"
          >
            <Input
              autoFocus
              value={renameValue}
              onChange={(e) => setRenameValue(e.target.value)}
              maxLength={120}
              placeholder="Thread title"
              disabled={renaming}
            />
            <div className="flex justify-end gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={renaming}
                onClick={() => setRenameTarget(null)}
              >
                Cancel
              </Button>
              <Button type="submit" size="sm" disabled={renaming || !renameValue.trim()}>
                {renaming ? 'Saving…' : 'Save'}
              </Button>
            </div>
          </form>
        </Dialog>
      )}
    </aside>
  );
}

function ThreadMenuItem({
  icon,
  label,
  disabled = false,
  destructive = false,
  onClick,
}: {
  icon: ReactNode;
  label: string;
  disabled?: boolean;
  destructive?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      role="menuitem"
      disabled={disabled}
      onClick={onClick}
      className={cn(
        'flex h-7 w-full items-center gap-2.5 rounded-md px-2 text-left text-xs transition-colors',
        disabled
          ? 'cursor-default opacity-40'
          : destructive
            ? 'cursor-pointer text-destructive hover:bg-destructive/15'
            : 'cursor-pointer hover:bg-accent hover:text-accent-foreground',
      )}
    >
      {icon}
      <span className="flex-1 truncate">{label}</span>
    </button>
  );
}

function SectionLabel({ children }: { children: ReactNode }) {
  return (
    <div className="flex h-7 items-center justify-between px-2 pt-1 text-[11px] font-medium text-muted-foreground">
      {children}
    </div>
  );
}

function renderAgentIcon(command: string) {
  const cmd = command.trim().toLowerCase();
  if (cmd.startsWith('agy')) return <AntigravityMark className="size-3.5" />;
  if (cmd.startsWith('omp')) return <ProviderMark mark="Om" />;
  if (cmd.startsWith('codex')) return <ProviderMark mark="Cx" />;
  if (cmd.startsWith('claude')) return <ProviderMark mark="Cl" />;
  if (cmd.startsWith('opencode')) return <ProviderMark mark="Oc" />;
  return <ProviderMark provider="terminal" />;
}

function ThreadTree({
  session,
  workspaceName,
  childrenByParent,
  workingSessionIds,
  regeneratingIds,
  stoppingIds,
  contextMenuSessionId,
  selectedSessionId,
  pinnedSet,
  onTogglePin,
  onToggleArchive,
  onSelectSession,
  onSpawnSubagent,
  onDeleteSession,
  onContextMenu,
  depth,
}: {
  session: Session;
  workspaceName?: string;
  childrenByParent: Map<string, Session[]>;
  workingSessionIds: Record<string, boolean>;
  regeneratingIds: Set<string>;
  stoppingIds: Set<string>;
  contextMenuSessionId: string | null;
  selectedSessionId: string | null;
  pinnedSet: Set<string>;
  onTogglePin: (id: string) => void;
  onToggleArchive: (id: string) => void;
  onSelectSession: (s: Session) => void;
  onSpawnSubagent: (s: Session) => void;
  onDeleteSession: (id: string) => Promise<void>;
  onContextMenu: (s: Session, e: MouseEvent) => void;
  depth: number;
}) {
  const children = childrenByParent.get(session.id) ?? [];
  const [expanded, setExpanded] = useState(true);

  return (
    <li>
      <ThreadRow
        session={session}
        workspaceName={workspaceName}
        working={workingSessionIds[session.id]}
        regenerating={regeneratingIds.has(session.id)}
        stopping={stoppingIds.has(session.id)}
        contextOpen={contextMenuSessionId === session.id}
        active={session.id === selectedSessionId}
        pinned={pinnedSet.has(session.id)}
        archived={false}
        isSubagent={depth > 0}
        subagentCount={children.length}
        subagentsExpanded={expanded}
        onToggleSubagents={children.length > 0 ? () => setExpanded((v) => !v) : undefined}
        onTogglePin={() => onTogglePin(session.id)}
        onToggleArchive={() => onToggleArchive(session.id)}
        onSelect={() => onSelectSession(session)}
        onSpawnSubagent={() => onSpawnSubagent(session)}
        onDelete={() => void onDeleteSession(session.id)}
        onContextMenu={(e) => onContextMenu(session, e)}
        asDiv
      />
      {children.length > 0 && expanded && (
        <ul className="mt-0.5 ml-2.5 space-y-px border-l border-sidebar-border/80 pl-1.5">
          {children.map((child) => (
            <ThreadTree
              key={child.id}
              session={child}
              workspaceName={workspaceName}
              childrenByParent={childrenByParent}
              workingSessionIds={workingSessionIds}
              regeneratingIds={regeneratingIds}
              stoppingIds={stoppingIds}
              contextMenuSessionId={contextMenuSessionId}
              selectedSessionId={selectedSessionId}
              pinnedSet={pinnedSet}
              onTogglePin={onTogglePin}
              onToggleArchive={onToggleArchive}
              onSelectSession={onSelectSession}
              onSpawnSubagent={onSpawnSubagent}
              onDeleteSession={onDeleteSession}
              onContextMenu={onContextMenu}
              depth={depth + 1}
            />
          ))}
        </ul>
      )}
    </li>
  );
}

function ThreadRow({
  session,
  workspaceName,
  working,
  regenerating = false,
  stopping = false,
  contextOpen = false,
  active,
  pinned,
  archived,
  isSubagent = false,
  subagentCount = 0,
  subagentsExpanded = true,
  onToggleSubagents,
  onTogglePin,
  onToggleArchive,
  onSelect,
  onSpawnSubagent,
  onDelete,
  onContextMenu,
  asDiv = false,
}: {
  session: Session;
  workspaceName?: string;
  working?: boolean;
  regenerating?: boolean;
  stopping?: boolean;
  contextOpen?: boolean;
  active: boolean;
  pinned: boolean;
  archived: boolean;
  isSubagent?: boolean;
  subagentCount?: number;
  subagentsExpanded?: boolean;
  onToggleSubagents?: () => void;
  onTogglePin: () => void;
  onToggleArchive: () => void;
  onSelect: () => void;
  onSpawnSubagent: () => void;
  onDelete: () => void;
  onContextMenu: (e: MouseEvent) => void;
  asDiv?: boolean;
}) {
  const needsApproval = Boolean(session.pending_approval);
  const isWorking =
    working !== undefined
      ? working
      : session.is_working !== undefined
        ? session.is_working
        : session.status === 'running';
  const statusLabel = stopping
    ? 'Stopping…'
    : regenerating
      ? 'Updating title…'
      : needsApproval
        ? 'Approval needed'
        : isWorking
          ? 'Working'
          : session.status === 'error'
            ? 'Error'
            : 'Idle';
  const statusDot = needsApproval
    ? 'bg-warning animate-pulse'
    : isWorking
      ? dotClass.running
      : session.status === 'error'
        ? dotClass.error
        : dotClass.idle;

  const Container = asDiv ? 'div' : 'li';

  return (
    <Container
      onContextMenu={onContextMenu}
      className={cn(
        'group/thread relative rounded-lg transition-colors',
        contextOpen && 'ring-1 ring-inset ring-border',
        needsApproval
          ? active
            ? 'bg-warning/18 text-foreground ring-1 ring-inset ring-warning/50'
            : 'bg-warning/10 text-foreground ring-1 ring-inset ring-warning/35 hover:bg-warning/16'
          : isWorking
            ? active
              ? 'bg-info/15 text-foreground ring-1 ring-inset ring-info/35'
              : 'bg-info/8 text-foreground ring-1 ring-inset ring-info/20 hover:bg-info/14'
            : active
              ? 'bg-sidebar-accent text-foreground'
              : 'text-muted-foreground hover:bg-sidebar-accent/60 hover:text-foreground',
      )}
    >
      <button
        type="button"
        onClick={onSelect}
        title={`${session.branch_name} · ${session.agent_command}`}
        className={cn(
          'flex w-full min-w-0 cursor-pointer flex-col gap-0.5 text-left',
          isSubagent ? 'px-2 py-1.5' : 'px-2.5 py-2',
        )}
      >
        <div className="flex w-full items-center gap-1.5 text-[11px] text-muted-foreground">
          <span className={cn('size-1.5 shrink-0 rounded-full', statusDot)} />
          {isSubagent && session.role ? (
            <span className="inline-flex items-center gap-1 truncate rounded bg-primary/10 px-1 py-px text-[10px] font-medium text-foreground/90">
              <GitFork className="size-2.5 shrink-0 text-muted-foreground" />
              {session.role}
            </span>
          ) : (
            <span className="truncate">{workspaceName || session.branch_name}</span>
          )}
          <span className="ml-auto shrink-0 tabular-nums text-[10.5px] text-muted-foreground/75 group-hover/thread:invisible">
            {relativeTime(session.created_at)}
          </span>
        </div>
        <span
          className={cn(
            'truncate leading-snug',
            isSubagent ? 'text-[12px]' : 'text-[13px]',
            active ? 'font-semibold text-foreground' : 'font-normal text-foreground/90',
          )}
        >
          {session.title || session.branch_name}
        </span>
        <div className="flex w-full items-center justify-between gap-2 pt-0.5 text-[11px] text-muted-foreground/80">
          <span
            className={cn(
              'inline-flex min-w-0 items-center gap-1.5 truncate',
              needsApproval && 'font-medium text-warning',
              !needsApproval && isWorking && 'font-medium text-info',
              !needsApproval && !isWorking && session.status === 'error' && 'text-destructive',
            )}
          >
            {needsApproval ? (
              <ShieldAlert className="size-3 shrink-0" />
            ) : (
              (isWorking || regenerating || stopping) && <Loader2 className="size-3 shrink-0 animate-spin" />
            )}
            <span className="truncate">{statusLabel}</span>
            {subagentCount > 0 && onToggleSubagents && (
              <span
                role="button"
                tabIndex={-1}
                onClick={(e) => {
                  e.stopPropagation();
                  onToggleSubagents();
                }}
                title={subagentsExpanded ? 'Collapse sub-agents' : 'Expand sub-agents'}
                className="inline-flex items-center gap-0.5 rounded bg-muted/70 px-1 py-px text-[10px] text-muted-foreground hover:bg-accent hover:text-foreground"
              >
                <GitFork className="size-2.5" />
                {subagentCount}
              </span>
            )}
          </span>
          <span className="shrink-0" title={session.agent_command}>
            {renderAgentIcon(session.agent_command)}
          </span>
        </div>
      </button>
      <div className="absolute right-1.5 top-1.5 hidden items-center rounded bg-sidebar-accent/90 group-hover/thread:flex">
        <Button
          variant="ghost"
          size="icon-xs"
          title="Spawn sub-agent"
          onClick={onSpawnSubagent}
        >
          <GitFork className="size-3" />
        </Button>
        <Button
          variant="ghost"
          size="icon-xs"
          title={pinned ? 'Unpin thread' : 'Pin thread'}
          onClick={onTogglePin}
          className={cn(pinned && 'text-warning')}
        >
          <Pin className={cn('size-3', pinned && 'fill-current')} />
        </Button>
        <Button
          variant="ghost"
          size="icon-xs"
          title={archived ? 'Unarchive thread' : 'Archive thread'}
          onClick={onToggleArchive}
        >
          <Archive className="size-3" />
        </Button>
        <Button
          variant="ghost"
          size="icon-xs"
          title="Delete thread & worktree"
          onClick={onDelete}
          className="hover:text-destructive"
        >
          <Trash2 className="size-3" />
        </Button>
      </div>
    </Container>
  );
}
