import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  CircleAlert,
  Columns2,
  GitMerge,
  Loader2,
  MessageSquare,
  MessageSquarePlus,
  RefreshCw,
  Rows3,
  Settings2,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import { FileIcon } from '../components/FileIcon';
import { MarkdownMessage } from '../components/MarkdownMessage';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input } from '../components/ui/input';
import { getLang, highlightLine } from '../lib/highlight';
import { cn } from '../lib/utils';
import type {
  ACPEvent,
  ACPPermissionOption,
  PermissionMode,
  Session,
  SessionDiffResponse,
  VerifyResult,
  Workspace,
} from '../types/api';
import {
  InlineCommentCard,
  InlineCommentComposer,
  buildReviewPrompt,
  commentAnchorKey,
  type CommentTarget,
  type DiffComment,
} from './DiffCommentWidgets';

interface DiffViewerProps {
  session: Session;
  parentSession?: Session | null;
  workspacePath?: string;
  verifyCommand?: string;
  onWorkspaceUpdated?: (ws: Workspace) => void;
  defaultCleanup?: boolean;
  defaultPermissionMode?: PermissionMode;
  onWorkingChange?: (working: boolean) => void;
  onTurnDone?: (durationSec: number | null) => void;
  onApprovalRequired?: (title: string, requestKey: string) => void;
  onApprovalResolved?: () => void;
  onSessionChanged?: () => void;
  onBackToChat?: () => void;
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

interface PendingPermission {
  key: string;
  rawId: unknown;
  title: string;
  options: ACPPermissionOption[];
}

interface ApplyResult {
  count: number;
  durationSec: number | null;
  summary: string;
  error: string | null;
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
  leftIdx?: number;
  right?: DiffLine;
  rightIdx?: number;
}

function toSplitRows(lines: DiffLine[]): SplitRow[] {
  const rows: SplitRow[] = [];
  let i = 0;
  while (i < lines.length) {
    const l = lines[i];
    if (l.kind === 'hunk') {
      rows.push({ left: l, leftIdx: i, right: l, rightIdx: i });
      i++;
      continue;
    }
    if (l.kind === 'ctx') {
      rows.push({ left: l, leftIdx: i, right: l, rightIdx: i });
      i++;
      continue;
    }
    const dels: { line: DiffLine; idx: number }[] = [];
    const adds: { line: DiffLine; idx: number }[] = [];
    while (i < lines.length && lines[i].kind === 'del') {
      dels.push({ line: lines[i], idx: i });
      i++;
    }
    while (i < lines.length && lines[i].kind === 'add') {
      adds.push({ line: lines[i], idx: i });
      i++;
    }
    const max = Math.max(dels.length, adds.length);
    for (let k = 0; k < max; k++) {
      rows.push({
        left: dels[k]?.line,
        leftIdx: dels[k]?.idx,
        right: adds[k]?.line,
        rightIdx: adds[k]?.idx,
      });
    }
  }
  return rows;
}

function buildContextSnippet(lines: DiffLine[], lineIdx: number): string {
  const start = Math.max(0, lineIdx - 2);
  const end = Math.min(lines.length - 1, lineIdx + 2);
  const out: string[] = [];
  for (let i = start; i <= end; i++) {
    const l = lines[i];
    if (l.kind === 'hunk') continue;
    const prefix = l.kind === 'add' ? '+' : l.kind === 'del' ? '-' : ' ';
    out.push(`${prefix}${l.text}`);
  }
  return out.join('\n');
}

function lineAnchor(filePath: string, line: DiffLine): CommentTarget | null {
  if (line.kind === 'hunk') return null;
  if (line.kind === 'del') {
    if (line.oldNo === undefined) return null;
    return {
      filePath,
      scope: 'line',
      side: 'old',
      lineNumber: line.oldNo,
      lineKind: line.kind,
      lineText: line.text,
    };
  }
  if (line.newNo === undefined) return null;
  return {
    filePath,
    scope: 'line',
    side: 'new',
    lineNumber: line.newNo,
    lineKind: line.kind,
    lineText: line.text,
  };
}

function isAcpSession(session: Session): boolean {
  return /\bacp\b|\bapp-server\b|\bstream-json\b|^openai-api:/.test(session.agent_command);
}

function commentStorageKey(sessionId: string): string {
  return `litecode.diff-comments.${sessionId}`;
}

function loadStoredComments(sessionId: string): DiffComment[] {
  try {
    const raw = window.sessionStorage.getItem(commentStorageKey(sessionId));
    if (!raw) return [];
    const parsed = JSON.parse(raw) as unknown;
    return Array.isArray(parsed) ? (parsed as DiffComment[]) : [];
  } catch {
    return [];
  }
}

function saveStoredComments(sessionId: string, comments: DiffComment[]) {
  try {
    const key = commentStorageKey(sessionId);
    if (comments.length === 0) window.sessionStorage.removeItem(key);
    else window.sessionStorage.setItem(key, JSON.stringify(comments));
  } catch {
    // ignore storage errors
  }
}

function makeCommentId(): string {
  return `cmt-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;
}

function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return rem === 0 ? `${m}m` : `${m}m ${rem}s`;
}

export function DiffViewer({
  session,
  parentSession = null,
  workspacePath,
  verifyCommand = '',
  onWorkspaceUpdated,
  defaultCleanup = true,
  defaultPermissionMode = 'approval-required',
  onWorkingChange,
  onTurnDone,
  onApprovalRequired,
  onApprovalResolved,
  onSessionChanged,
  onBackToChat,
  onMerged,
  onDiscarded,
}: DiffViewerProps) {
  const acp = isAcpSession(session);
  const [data, setData] = useState<SessionDiffResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<'merge' | 'discard' | 'check' | 'rebase' | 'verify' | null>(null);
  const [mergeCheckNotice, setMergeCheckNotice] = useState<{ ok: boolean; text: string } | null>(null);
  const [verifyResult, setVerifyResult] = useState<VerifyResult | null>(null);
  const [verifyExpanded, setVerifyExpanded] = useState(false);
  const [verifyEditing, setVerifyEditing] = useState(false);
  const [verifyDraft, setVerifyDraft] = useState(verifyCommand);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setVerifyDraft(verifyCommand);
  }, [verifyCommand]);
  const [message, setMessage] = useState('');
  const [cleanup, setCleanup] = useState(defaultCleanup);
  const [viewMode, setViewMode] = useState<'unified' | 'split'>('unified');
  const [confirmDiscard, setConfirmDiscard] = useState(false);

  // Review comments state
  const [comments, setComments] = useState<DiffComment[]>(() => loadStoredComments(session.id));
  const [activeComposer, setActiveComposer] = useState<CommentTarget | null>(null);
  const [applyingIds, setApplyingIds] = useState<string[]>([]);
  const [sending, setSending] = useState(false);
  const [applyError, setApplyError] = useState<string | null>(null);
  const [lastResult, setLastResult] = useState<ApplyResult | null>(null);
  const [resultExpanded, setResultExpanded] = useState(false);

  // Live agent stream state (stays on Diff page while AI applies comments)
  const [agentStatus, setAgentStatus] = useState<string>(
    session.status === 'running' ? 'ready' : session.status,
  );
  const [connState, setConnState] = useState<'connecting' | 'open' | 'closed'>('closed');
  const [reconnectTick, setReconnectTick] = useState(0);
  const [activeTool, setActiveTool] = useState<{ title: string; status: string } | null>(null);
  const [pendingPermissions, setPendingPermissions] = useState<PendingPermission[]>([]);
  const [elapsedSec, setElapsedSec] = useState(0);

  const wsRef = useRef<WebSocket | null>(null);
  const forceConnectRef = useRef(false);
  const lastSessionIdRef = useRef(session.id);
  const pendingPromptTextRef = useRef<string | null>(null);
  const matchedSentPromptRef = useRef(false);
  const pendingApplyIdsRef = useRef<string[]>([]);
  const liveReplyRef = useRef('');
  const turnErrorRef = useRef<string | null>(null);
  const turnStartRef = useRef<number | null>(null);
  const sawLiveThinkingRef = useRef(false);
  const diffRefreshTimerRef = useRef<number | null>(null);

  const onWorkingChangeRef = useRef(onWorkingChange);
  onWorkingChangeRef.current = onWorkingChange;
  const onTurnDoneRef = useRef(onTurnDone);
  onTurnDoneRef.current = onTurnDone;
  const onApprovalRequiredRef = useRef(onApprovalRequired);
  onApprovalRequiredRef.current = onApprovalRequired;
  const onSessionChangedRef = useRef(onSessionChanged);
  onSessionChangedRef.current = onSessionChanged;

  // Reset per-session state when switching threads
  useEffect(() => {
    if (lastSessionIdRef.current !== session.id) {
      lastSessionIdRef.current = session.id;
      forceConnectRef.current = false;
      pendingPromptTextRef.current = null;
      matchedSentPromptRef.current = false;
      pendingApplyIdsRef.current = [];
      liveReplyRef.current = '';
      turnErrorRef.current = null;
      turnStartRef.current = null;
      sawLiveThinkingRef.current = false;
      setComments(loadStoredComments(session.id));
      setActiveComposer(null);
      setApplyingIds([]);
      setSending(false);
      setApplyError(null);
      setLastResult(null);
      setResultExpanded(false);
      setActiveTool(null);
      setPendingPermissions([]);
      setAgentStatus(session.status === 'running' ? 'ready' : session.status);
    }
  }, [session.id, session.status]);

  useEffect(() => {
    saveStoredComments(session.id, comments);
  }, [session.id, comments]);

  const loadDiff = useCallback(
    async (opts?: { silent?: boolean }) => {
      if (!opts?.silent) setLoading(true);
      setError(null);
      try {
        setData(await api.getSessionDiff(session.id));
      } catch (err) {
        if (!opts?.silent) {
          setError(err instanceof Error ? err.message : 'Failed to load diff');
        }
      } finally {
        if (!opts?.silent) setLoading(false);
      }
    },
    [session.id],
  );

  const scheduleSilentDiffRefresh = useCallback(() => {
    if (diffRefreshTimerRef.current !== null) return;
    diffRefreshTimerRef.current = window.setTimeout(() => {
      diffRefreshTimerRef.current = null;
      void loadDiff({ silent: true });
    }, 600);
  }, [loadDiff]);

  useEffect(() => {
    void loadDiff();
  }, [loadDiff]);

  useEffect(() => {
    return () => {
      if (diffRefreshTimerRef.current !== null) {
        window.clearTimeout(diffRefreshTimerRef.current);
      }
    };
  }, []);

  // Live WebSocket stream to send review comments & observe AI progress without leaving DiffViewer
  useEffect(() => {
    if (session.status !== 'running' && !forceConnectRef.current) {
      setConnState('closed');
      setAgentStatus(session.status);
      return;
    }
    forceConnectRef.current = false;

    let disposed = false;
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const url = `${proto}//${window.location.host}/api/sessions/${encodeURIComponent(session.id)}/stream`;
    setConnState('connecting');

    let replaying = true;
    let snapshotThinking = false;
    const ws = new WebSocket(url);
    wsRef.current = ws;

    ws.onopen = () => {
      if (disposed) return;
      setConnState('open');
    };

    ws.onmessage = (e) => {
      if (disposed || !acp || typeof e.data !== 'string') return;
      let ev: ACPEvent;
      try {
        ev = JSON.parse(e.data) as ACPEvent;
      } catch {
        return;
      }

      if (ev.type === 'snapshot_done') {
        replaying = false;
        if (snapshotThinking) {
          sawLiveThinkingRef.current = true;
          if (turnStartRef.current === null) {
            turnStartRef.current = Date.now();
            setElapsedSec(0);
          }
        }
        return;
      }

      if (ev.type === 'user') {
        const expected = pendingPromptTextRef.current;
        if (expected && (ev.text ?? '').trim() === expected) {
          matchedSentPromptRef.current = true;
          liveReplyRef.current = '';
          turnErrorRef.current = null;
          setActiveTool(null);
          setPendingPermissions([]);
        }
        return;
      }

      if (ev.type === 'status' && ev.status) {
        setAgentStatus(ev.status);
        if (replaying) {
          snapshotThinking = ev.status === 'thinking';
        } else if (ev.status === 'thinking') {
          if (turnStartRef.current === null) {
            turnStartRef.current = Date.now();
            setElapsedSec(0);
          }
          sawLiveThinkingRef.current = true;
        }
        return;
      }

      if (ev.type === 'tool_call') {
        setActiveTool({
          title: ev.title || 'Working…',
          status: ev.status || 'in_progress',
        });
        if (
          !replaying &&
          (matchedSentPromptRef.current || sawLiveThinkingRef.current) &&
          ev.status === 'completed'
        ) {
          scheduleSilentDiffRefresh();
        }
        return;
      }

      if (ev.type === 'permission_request') {
        if (ev.status === 'auto_approved' || ev.status === 'resolved') return;
        const key = JSON.stringify(ev.raw_id ?? `${ev.title}-${Date.now()}`);
        const title = ev.title || 'Permission requested';
        setPendingPermissions((prev) => {
          if (prev.some((p) => p.key === key)) return prev;
          return [
            ...prev,
            {
              key,
              rawId: ev.raw_id,
              title,
              options: ev.options ?? [],
            },
          ];
        });
        if (!replaying) {
          onApprovalRequiredRef.current?.(title, key);
        }
        return;
      }

      if (ev.type === 'assistant_chunk') {
        if (matchedSentPromptRef.current) {
          liveReplyRef.current += ev.text ?? '';
        }
        return;
      }

      if (ev.type === 'error') {
        if (matchedSentPromptRef.current) {
          turnErrorRef.current = ev.text ?? 'AI returned an error';
        } else if (pendingPromptTextRef.current && !replaying) {
          setApplyError(ev.text ?? 'Failed to send review comments');
          pendingPromptTextRef.current = null;
          matchedSentPromptRef.current = false;
          pendingApplyIdsRef.current = [];
          setApplyingIds([]);
          turnStartRef.current = null;
        }
        return;
      }

      if (ev.type === 'turn_done') {
        setPendingPermissions([]);
        setActiveTool(null);
        setAgentStatus('ready');
        if (replaying) {
          snapshotThinking = false;
          turnStartRef.current = null;
          return;
        }

        if (matchedSentPromptRef.current) {
          const finalSec =
            turnStartRef.current !== null
              ? Math.max(1, Math.round((Date.now() - turnStartRef.current) / 1000))
              : null;
          const appliedIds = pendingApplyIdsRef.current;
          const summary = liveReplyRef.current.trim();
          const errMsg = turnErrorRef.current;

          pendingPromptTextRef.current = null;
          matchedSentPromptRef.current = false;
          pendingApplyIdsRef.current = [];
          liveReplyRef.current = '';
          turnErrorRef.current = null;
          turnStartRef.current = null;
          sawLiveThinkingRef.current = false;

          setApplyingIds([]);
          if (!errMsg || summary) {
            const appliedSet = new Set(appliedIds);
            setComments((prev) => prev.filter((c) => !appliedSet.has(c.id)));
          }
          if (errMsg && !summary) {
            setApplyError(errMsg);
          } else {
            setLastResult({
              count: appliedIds.length,
              durationSec: finalSec,
              summary,
              error: errMsg,
            });
            setResultExpanded(false);
          }

          void loadDiff({ silent: true });
          onTurnDoneRef.current?.(finalSec);
          return;
        }

        if (sawLiveThinkingRef.current) {
          sawLiveThinkingRef.current = false;
          turnStartRef.current = null;
          void loadDiff({ silent: true });
          onTurnDoneRef.current?.(null);
        }
      }
    };

    ws.onclose = () => {
      if (disposed) return;
      if (wsRef.current === ws) wsRef.current = null;
      setConnState('closed');
      if (pendingApplyIdsRef.current.length > 0 && !forceConnectRef.current) {
        pendingPromptTextRef.current = null;
        matchedSentPromptRef.current = false;
        pendingApplyIdsRef.current = [];
        liveReplyRef.current = '';
        turnErrorRef.current = null;
        turnStartRef.current = null;
        setApplyingIds([]);
        setActiveTool(null);
        setPendingPermissions([]);
        setApplyError('Agent stream closed before finishing the review changes.');
      }
      onSessionChangedRef.current?.();
    };

    return () => {
      disposed = true;
      wsRef.current = null;
      ws.close();
    };
  }, [session.id, session.status, acp, reconnectTick, loadDiff, scheduleSilentDiffRefresh]);

  const isBusy =
    sending ||
    applyingIds.length > 0 ||
    (acp && connState === 'open' && (agentStatus === 'thinking' || agentStatus === 'initializing'));

  useEffect(() => {
    onWorkingChangeRef.current?.(isBusy);
  }, [isBusy, session.id]);

  // Live timer & periodic silent diff refresh while AI is actively working
  useEffect(() => {
    if (!isBusy) return;
    if (turnStartRef.current === null) turnStartRef.current = Date.now();
    const tick = () => {
      if (turnStartRef.current !== null) {
        setElapsedSec(Math.max(0, Math.floor((Date.now() - turnStartRef.current) / 1000)));
      }
    };
    tick();
    const secId = window.setInterval(tick, 1000);
    const diffId = window.setInterval(() => {
      void loadDiff({ silent: true });
    }, 3000);
    return () => {
      window.clearInterval(secId);
      window.clearInterval(diffId);
    };
  }, [isBusy, loadDiff]);

  const canApply = !isBusy && (acp || (session.status === 'running' && connState === 'open'));
  const applyDisabledReason = isBusy
    ? 'Wait for the AI to finish the current turn'
    : !acp && !(session.status === 'running' && connState === 'open')
      ? 'Terminal session is not running'
      : undefined;

  function openComposer(target: CommentTarget) {
    setActiveComposer((prev) =>
      prev && commentAnchorKey(prev) === commentAnchorKey(target) ? null : target,
    );
  }

  function addCommentToQueue(target: CommentTarget, body: string): DiffComment {
    const created: DiffComment = {
      id: makeCommentId(),
      filePath: target.filePath,
      scope: target.scope,
      side: target.side,
      lineNumber: target.lineNumber,
      lineKind: target.lineKind,
      lineText: target.lineText,
      contextSnippet: target.contextSnippet,
      body,
      createdAt: Date.now(),
    };
    setComments((prev) => [...prev, created]);
    setActiveComposer(null);
    return created;
  }

  async function applyComments(targetComments: DiffComment[]) {
    if (targetComments.length === 0 || isBusy) return;

    const prompt = buildReviewPrompt(targetComments);
    const ids = targetComments.map((c) => c.id);

    setApplyError(null);
    setLastResult(null);

    if (!acp) {
      if (session.status === 'running' && wsRef.current?.readyState === WebSocket.OPEN) {
        wsRef.current.send(JSON.stringify({ type: 'input', data: `${prompt}\r` }));
        const idSet = new Set(ids);
        setComments((prev) => prev.filter((c) => !idSet.has(c.id)));
        setLastResult({
          count: ids.length,
          durationSec: null,
          summary: 'Sent review comments to the running terminal agent. Refreshing diff shortly…',
          error: null,
        });
        window.setTimeout(() => void loadDiff({ silent: true }), 3500);
        window.setTimeout(() => void loadDiff({ silent: true }), 8500);
      } else {
        setApplyError(
          'This terminal session is no longer running. Use an ACP thread or start a running session to apply review comments.',
        );
      }
      return;
    }

    pendingPromptTextRef.current = prompt.trim();
    matchedSentPromptRef.current = false;
    pendingApplyIdsRef.current = ids;
    liveReplyRef.current = '';
    turnErrorRef.current = null;
    turnStartRef.current = Date.now();
    setElapsedSec(0);
    setApplyingIds(ids);
    setActiveTool(null);
    setPendingPermissions([]);

    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: 'prompt', text: prompt }));
      setAgentStatus('thinking');
      return;
    }

    setSending(true);
    setAgentStatus('initializing');
    try {
      await api.resumeSession(session.id, prompt, defaultPermissionMode);
      forceConnectRef.current = true;
      setReconnectTick((t) => t + 1);
      onSessionChangedRef.current?.();
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Failed to send review comments to AI';
      pendingPromptTextRef.current = null;
      matchedSentPromptRef.current = false;
      pendingApplyIdsRef.current = [];
      turnStartRef.current = null;
      setApplyingIds([]);
      setAgentStatus(session.status);
      setApplyError(msg);
    } finally {
      setSending(false);
    }
  }

  function handleApplyFromComposer(target: CommentTarget, body: string) {
    const created = addCommentToQueue(target, body);
    void applyComments([created]);
  }

  function handleUpdateComment(id: string, body: string) {
    setComments((prev) => prev.map((c) => (c.id === id ? { ...c, body } : c)));
  }

  function handleDeleteComment(id: string) {
    setComments((prev) => prev.filter((c) => c.id !== id));
  }

  function handlePermission(permKey: string, rawId: unknown, optionId: string) {
    if (wsRef.current?.readyState !== WebSocket.OPEN) return;
    wsRef.current.send(
      JSON.stringify({ type: 'permission_response', raw_id: rawId, option_id: optionId }),
    );
    setPendingPermissions((prev) => prev.filter((p) => p.key !== permKey));
    onApprovalResolved?.();
  }

  function handleCancelAI() {
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: 'cancel' }));
    }
  }

  async function handleCheckMerge() {
    setBusy('check');
    setError(null);
    setMergeCheckNotice(null);
    try {
      const res = await api.checkSessionMerge(session.id);
      if (res.clean && !res.target_dirty) {
        setMergeCheckNotice({ ok: true, text: 'Clean merge — no conflicts detected.' });
      } else if (res.conflicts && res.conflicts.length > 0) {
        setMergeCheckNotice({ ok: false, text: `Conflicts: ${res.conflicts.join(', ')}` });
      } else if (res.target_dirty) {
        setMergeCheckNotice({ ok: false, text: 'Target repo has uncommitted changes.' });
      } else {
        setMergeCheckNotice({ ok: false, text: 'Merge may conflict.' });
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to check merge status');
    } finally {
      setBusy(null);
    }
  }

  async function handleRebase() {
    setBusy('rebase');
    setError(null);
    setMergeCheckNotice(null);
    try {
      await api.rebaseSession(session.id);
      setMergeCheckNotice({ ok: true, text: 'Rebased cleanly onto target branch.' });
      await loadDiff({ silent: true });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to rebase session');
    } finally {
      setBusy(null);
    }
  }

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

  async function handleVerify(overrideCmd?: string) {
    const cmdToRun = (overrideCmd ?? verifyCommand).trim();
    if (!cmdToRun) {
      setVerifyEditing(true);
      return;
    }
    setBusy('verify');
    setError(null);
    try {
      const res = await api.verifySession(session.id, overrideCmd);
      setVerifyResult(res);
      setVerifyExpanded(!res.ok);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to run verification');
    } finally {
      setBusy(null);
    }
  }

  async function handleSaveVerifyCommand(runAfter = false) {
    const trimmed = verifyDraft.trim();
    setBusy('verify');
    setError(null);
    try {
      const updated = await api.updateWorkspace(session.workspace_id, {
        verify_command: trimmed,
      });
      onWorkspaceUpdated?.(updated);
      setVerifyEditing(false);
      if (runAfter && trimmed) {
        const res = await api.verifySession(session.id, trimmed);
        setVerifyResult(res);
        setVerifyExpanded(!res.ok);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save verify command');
    } finally {
      setBusy(null);
    }
  }

  async function handleFixFailingVerify() {
    if (!verifyResult || verifyResult.ok) return;
    const outputSnippet = verifyResult.output.trim().slice(-8000);
    const prompt = [
      `The pre-merge verification command failed in this worktree.`,
      `Command: \`${verifyResult.command}\``,
      verifyResult.timed_out
        ? `Result: timed out`
        : `Exit code: ${verifyResult.exit_code}`,
      outputSnippet ? `\n\`\`\`\n${outputSnippet}\n\`\`\`` : '',
      `\nPlease fix the root cause and make sure the verification passes.`,
    ]
      .filter(Boolean)
      .join('\n');

    setError(null);
    try {
      if (wsRef.current?.readyState === WebSocket.OPEN) {
        if (acp) {
          wsRef.current.send(JSON.stringify({ type: 'prompt', text: prompt }));
        } else {
          wsRef.current.send(JSON.stringify({ type: 'input', data: `${prompt}\r` }));
        }
      } else {
        await api.resumeSession(session.id, prompt, defaultPermissionMode);
        onSessionChangedRef.current?.();
      }
      onBackToChat?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to send failing check to agent');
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
  const totals = files.reduce(
    (acc, f) => ({ a: acc.a + f.added, r: acc.r + f.removed }),
    { a: 0, r: 0 },
  );

  const applyingIdSet = useMemo(() => new Set(applyingIds), [applyingIds]);

  const commentsByAnchor = useMemo(() => {
    const map = new Map<string, DiffComment[]>();
    for (const c of comments) {
      const key = commentAnchorKey(c);
      const list = map.get(key);
      if (list) list.push(c);
      else map.set(key, [c]);
    }
    return map;
  }, [comments]);

  const commentsCountByFile = useMemo(() => {
    const map = new Map<string, number>();
    for (const c of comments) {
      map.set(c.filePath, (map.get(c.filePath) ?? 0) + 1);
    }
    return map;
  }, [comments]);

  // Identify any queued comments whose file is no longer in the diff or untracked list
  const orphanComments = useMemo(() => {
    const knownPaths = new Set([...files.map((f) => f.path), ...untracked]);
    return comments.filter((c) => !knownPaths.has(c.filePath));
  }, [comments, files, untracked]);

  const activeComposerKey = activeComposer ? commentAnchorKey(activeComposer) : null;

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
          {!data?.multi_repo && (
            <>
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
            </>
          )}
          <Button
            variant="ghost"
            size="icon-sm"
            title="Refresh"
            onClick={() => void loadDiff()}
            disabled={loading || busy !== null}
          >
            <RefreshCw className={cn('size-3.5', loading && 'animate-spin')} />
          </Button>
          {!data?.multi_repo && (
            <>
              <div className="flex items-center">
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void handleVerify()}
                  disabled={busy !== null}
                  title={
                    verifyCommand
                      ? `Run pre-merge verification: ${verifyCommand}`
                      : 'Configure and run a pre-merge verification command'
                  }
                  className={cn(verifyCommand && 'rounded-r-none border-r-0')}
                >
                  {busy === 'verify' ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : (
                    <ShieldCheck className="size-3.5" />
                  )}
                  Verify
                </Button>
                {verifyCommand && (
                  <Button
                    variant="outline"
                    size="icon-sm"
                    onClick={() => setVerifyEditing((v) => !v)}
                    disabled={busy !== null}
                    title="Edit verification command"
                    className="rounded-l-none"
                  >
                    <Settings2 className="size-3.5" />
                  </Button>
                )}
              </div>
              <Button
                variant="outline"
                size="sm"
                onClick={() => void handleCheckMerge()}
                disabled={busy !== null}
                title="Zero-touch conflict check (git merge-tree)"
              >
                {busy === 'check' ? <Loader2 className="size-3.5 animate-spin" /> : null}
                Check
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => void handleRebase()}
                disabled={busy !== null || isBusy}
                title="Rebase worktree branch onto target branch"
              >
                {busy === 'rebase' ? <Loader2 className="size-3.5 animate-spin" /> : null}
                Rebase
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => setConfirmDiscard(true)}
                disabled={busy !== null}
                className="hover:text-destructive"
              >
                {busy === 'discard' ? <Loader2 className="size-3.5 animate-spin" /> : <Trash2 className="size-3.5" />}
                Discard
              </Button>
              <Button
                size="sm"
                onClick={() => void handleMerge()}
                disabled={busy !== null || isBusy}
                title={
                  parentSession &&
                  parentSession.worktree_path !== session.worktree_path &&
                  (!workspacePath || parentSession.worktree_path !== workspacePath)
                    ? `Merge into parent branch ${parentSession.branch_name}`
                    : 'Merge into main repository'
                }
              >
                {busy === 'merge' ? <Loader2 className="size-3.5 animate-spin" /> : <GitMerge className="size-3.5" />}
                {parentSession &&
                parentSession.worktree_path !== session.worktree_path &&
                (!workspacePath || parentSession.worktree_path !== workspacePath)
                  ? 'Merge to parent'
                  : 'Merge'}
              </Button>
            </>
          )}
        </div>
      </div>
      {mergeCheckNotice && (
        <div
          className={cn(
            'flex items-center justify-between border-b border-border px-4 py-1.5 text-xs',
            mergeCheckNotice.ok ? 'bg-success/10 text-success' : 'bg-warning/10 text-warning',
          )}
        >
          <span>{mergeCheckNotice.text}</span>
          <button
            type="button"
            onClick={() => setMergeCheckNotice(null)}
            className="cursor-pointer opacity-70 hover:opacity-100"
          >
            Dismiss
          </button>
        </div>
      )}
      {verifyEditing && (
        <div className="flex flex-wrap items-center gap-2 border-b border-border bg-secondary/40 px-3 py-2 text-xs">
          <span className="font-medium text-foreground">Pre-merge check:</span>
          <Input
            value={verifyDraft}
            onChange={(e) => setVerifyDraft(e.target.value)}
            placeholder="e.g. go test ./... or npm run build"
            className="h-7 min-w-60 flex-1 font-mono text-xs"
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                void handleSaveVerifyCommand(true);
              } else if (e.key === 'Escape') {
                setVerifyEditing(false);
              }
            }}
          />
          <Button
            variant="outline"
            size="xs"
            disabled={busy !== null}
            onClick={() => void handleSaveVerifyCommand(false)}
          >
            Save
          </Button>
          <Button
            size="xs"
            disabled={busy !== null || !verifyDraft.trim()}
            onClick={() => void handleSaveVerifyCommand(true)}
          >
            Save & Run
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            title="Cancel"
            onClick={() => setVerifyEditing(false)}
          >
            <X className="size-3.5" />
          </Button>
        </div>
      )}
      {verifyResult && (
        <div
          className={cn(
            'border-b border-border text-xs',
            verifyResult.ok ? 'bg-success/10' : 'bg-destructive/10',
          )}
        >
          <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-1.5">
            <div
              className={cn(
                'flex items-center gap-2',
                verifyResult.ok ? 'text-success' : 'text-destructive',
              )}
            >
              {verifyResult.ok ? (
                <CheckCircle2 className="size-3.5 shrink-0" />
              ) : (
                <CircleAlert className="size-3.5 shrink-0" />
              )}
              <span>
                {verifyResult.ok
                  ? 'Pre-merge verification passed'
                  : verifyResult.timed_out
                    ? 'Pre-merge verification timed out'
                    : `Pre-merge verification failed (exit ${verifyResult.exit_code})`}
              </span>
              <code className="rounded bg-background/60 px-1.5 py-0.5 font-mono text-[11px] text-foreground">
                {verifyResult.command}
              </code>
              <span className="text-muted-foreground">
                {(verifyResult.duration_ms / 1000).toFixed(1)}s
              </span>
            </div>
            <div className="flex items-center gap-1.5">
              {verifyResult.output && (
                <button
                  type="button"
                  onClick={() => setVerifyExpanded((v) => !v)}
                  className="flex cursor-pointer items-center gap-1 text-muted-foreground hover:text-foreground"
                >
                  {verifyExpanded ? (
                    <>
                      <ChevronUp className="size-3.5" /> Hide output
                    </>
                  ) : (
                    <>
                      <ChevronDown className="size-3.5" /> Output
                    </>
                  )}
                </button>
              )}
              {!verifyResult.ok && (
                <Button
                  size="xs"
                  variant="destructive"
                  onClick={() => void handleFixFailingVerify()}
                  disabled={busy !== null}
                >
                  <Sparkles className="size-3" />
                  Fix Failing Check
                </Button>
              )}
              <button
                type="button"
                onClick={() => setVerifyResult(null)}
                className="cursor-pointer px-1 opacity-70 hover:opacity-100"
              >
                Dismiss
              </button>
            </div>
          </div>
          {verifyExpanded && verifyResult.output && (
            <pre className="max-h-56 overflow-auto border-t border-border/60 bg-background/80 px-4 py-2 font-mono text-[11px] leading-relaxed whitespace-pre-wrap text-foreground">
              {verifyResult.truncated ? '… (output truncated to tail)\n' : ''}
              {verifyResult.output}
            </pre>
          )}
        </div>
      )}

      {/* Queued review comments bar */}
      {comments.length > 0 && !isBusy && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-secondary/40 px-3 py-1.5 text-xs">
          <div className="flex items-center gap-2 text-muted-foreground">
            <MessageSquare className="size-3.5 text-info" />
            <span>
              <strong className="font-medium text-foreground">{comments.length}</strong>{' '}
              {comments.length === 1 ? 'review comment' : 'review comments'} ready to apply
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            <Button
              variant="ghost"
              size="xs"
              onClick={() => setComments([])}
              className="hover:text-destructive"
            >
              Clear all
            </Button>
            <Button
              size="xs"
              disabled={!canApply}
              title={applyDisabledReason || 'Send all review comments to AI without leaving this view'}
              onClick={() => void applyComments(comments)}
            >
              <Sparkles className="size-3" />
              Apply {comments.length === 1 ? 'comment' : `all ${comments.length} comments`} with AI
            </Button>
          </div>
        </div>
      )}

      {/* Live AI working banner */}
      {isBusy && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-info/25 bg-info/8 px-3 py-2 text-xs">
          <div className="flex min-w-0 items-center gap-2">
            <Loader2 className="size-3.5 shrink-0 animate-spin text-info" />
            <span className="font-medium text-foreground">
              {applyingIds.length > 0
                ? `AI applying ${applyingIds.length} ${applyingIds.length === 1 ? 'comment' : 'comments'}…`
                : agentStatus === 'initializing'
                  ? 'Resuming AI session…'
                  : 'AI working on changes…'}
            </span>
            <span className="font-mono text-[11px] text-muted-foreground">
              {formatDuration(elapsedSec)}
            </span>
            {activeTool && (
              <span className="hidden truncate rounded bg-background/70 px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground sm:inline-block">
                {activeTool.title}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {onBackToChat && (
              <Button variant="ghost" size="xs" onClick={onBackToChat}>
                View chat
              </Button>
            )}
            {acp && connState === 'open' && (
              <Button variant="outline" size="xs" onClick={handleCancelAI}>
                <Square className="size-2.5 fill-current" />
                Stop
              </Button>
            )}
          </div>
        </div>
      )}

      {/* Inline approval requests so user never has to switch tabs */}
      {pendingPermissions.map((perm) => (
        <div
          key={perm.key}
          className="flex flex-wrap items-center justify-between gap-2 border-b border-warning/30 bg-warning/8 px-3 py-2 text-xs"
        >
          <div className="flex min-w-0 items-center gap-2">
            <ShieldAlert className="size-4 shrink-0 text-warning" />
            <span className="font-medium text-warning">Approval required</span>
            <span className="truncate font-mono text-[11px] text-foreground/90" title={perm.title}>
              {perm.title}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {perm.options.map((opt) => (
              <Button
                key={opt.optionId}
                size="xs"
                variant={opt.kind?.includes('reject') ? 'outline' : 'default'}
                onClick={() => handlePermission(perm.key, perm.rawId, opt.optionId)}
              >
                {opt.name}
              </Button>
            ))}
            <Button
              size="xs"
              variant="ghost"
              onClick={() => handlePermission(perm.key, perm.rawId, '')}
            >
              Cancel
            </Button>
          </div>
        </div>
      ))}

      {/* Completion banner */}
      {lastResult && !isBusy && (
        <div className="border-b border-success/25 bg-success/8 px-3 py-2 text-xs">
          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              <CheckCircle2 className="size-3.5 shrink-0 text-success" />
              <span className="font-medium text-foreground">
                Applied {lastResult.count} {lastResult.count === 1 ? 'comment' : 'comments'}
                {lastResult.durationSec !== null && ` · ${formatDuration(lastResult.durationSec)}`}
              </span>
              {lastResult.summary && !resultExpanded && (
                <span className="hidden truncate text-muted-foreground md:inline">
                  — {lastResult.summary.replace(/\s+/g, ' ')}
                </span>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-1">
              {lastResult.summary && (
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => setResultExpanded((v) => !v)}
                >
                  {resultExpanded ? (
                    <>
                      Hide <ChevronUp className="size-3" />
                    </>
                  ) : (
                    <>
                      Details <ChevronDown className="size-3" />
                    </>
                  )}
                </Button>
              )}
              <Button
                variant="ghost"
                size="icon-xs"
                title="Dismiss"
                onClick={() => setLastResult(null)}
              >
                <X className="size-3.5" />
              </Button>
            </div>
          </div>
          {resultExpanded && lastResult.summary && (
            <div className="mt-2 max-h-48 overflow-y-auto rounded-md border border-border bg-card/80 px-3 py-2 text-xs">
              <MarkdownMessage text={lastResult.summary} basePaths={[session.worktree_path]} />
            </div>
          )}
        </div>
      )}

      {(error || applyError) && (
        <div className="flex items-center justify-between gap-2 border-b border-destructive/20 bg-destructive/10 px-4 py-2 text-xs text-destructive">
          <span className="inline-flex min-w-0 items-center gap-1.5">
            <CircleAlert className="size-3.5 shrink-0" />
            <span className="truncate">{applyError || error}</span>
          </span>
          <Button
            variant="ghost"
            size="icon-xs"
            title="Dismiss"
            onClick={() => {
              setError(null);
              setApplyError(null);
            }}
            className="text-destructive"
          >
            <X className="size-3.5" />
          </Button>
        </div>
      )}

      <div className="flex min-h-0 flex-1">
        {/* File list */}
        {(files.length > 0 || untracked.length > 0) && (
          <nav className="hidden w-56 shrink-0 overflow-y-auto border-r border-border p-1.5 md:block">
            {files.map((f) => {
              const count = commentsCountByFile.get(f.path) ?? 0;
              return (
                <a
                  key={f.path}
                  href={`#${fileId(f.path)}`}
                  title={f.path}
                  className="flex h-7 items-center gap-2 rounded-md px-2 text-xs text-muted-foreground hover:bg-accent/60 hover:text-foreground"
                >
                  <FileIcon name={f.path} className="size-3.5" />
                  <span className="truncate">{f.path.split('/').pop()}</span>
                  {count > 0 && (
                    <span
                      title={`${count} comment${count === 1 ? '' : 's'}`}
                      className="inline-flex shrink-0 items-center gap-0.5 rounded bg-info/15 px-1 py-px font-mono text-[10px] text-info"
                    >
                      <MessageSquare className="size-2.5" />
                      {count}
                    </span>
                  )}
                  <span className="ml-auto shrink-0 font-mono text-[10px]">
                    <span className="text-success">+{f.added}</span>{' '}
                    <span className="text-destructive">−{f.removed}</span>
                  </span>
                </a>
              );
            })}
            {untracked.map((p) => {
              const count = commentsCountByFile.get(p) ?? 0;
              return (
                <a
                  key={p}
                  href={`#${fileId(p)}`}
                  title={`${p} (untracked)`}
                  className="flex h-7 items-center gap-2 rounded-md px-2 text-xs text-muted-foreground hover:bg-accent/60 hover:text-foreground"
                >
                  <FileIcon name={p} className="size-3.5" />
                  <span className="truncate">{p.split('/').pop()}</span>
                  {count > 0 && (
                    <span className="inline-flex shrink-0 items-center gap-0.5 rounded bg-info/15 px-1 py-px font-mono text-[10px] text-info">
                      <MessageSquare className="size-2.5" />
                      {count}
                    </span>
                  )}
                  <span className="ml-auto shrink-0 text-[10px] text-success">new</span>
                </a>
              );
            })}
          </nav>
        )}

        {/* Diff body */}
        <div className="min-h-0 flex-1 overflow-auto">
          {loading && !data ? (
            <p className="p-4 text-xs text-muted-foreground">Loading diff…</p>
          ) : data?.is_git_repo === false ? (
            <p className="p-4 text-xs text-muted-foreground">
              This folder is not a Git repository. Git diff and merge are only available in Git workspaces.
            </p>
          ) : files.length === 0 && untracked.length === 0 ? (
            <p className="p-4 text-xs text-muted-foreground">
              No uncommitted changes in this worktree.
            </p>
          ) : (
            <div className="space-y-3 p-3">
              {/* Subtle hint when user has no comments yet */}
              {comments.length === 0 && !activeComposer && !isBusy && !lastResult && files.length > 0 && (
                <div className="flex items-center gap-2 rounded-md border border-border/70 bg-card/50 px-3 py-1.5 text-[11px] text-muted-foreground">
                  <MessageSquarePlus className="size-3.5 shrink-0 text-info" />
                  <span>
                    Hover any diff line and click <strong className="font-medium text-foreground">+</strong> (or a file header) to leave a comment for AI to apply directly here.
                  </span>
                </div>
              )}

              {/* Orphan comments whose files are no longer in the current diff */}
              {orphanComments.length > 0 && (
                <section className="overflow-hidden rounded-lg border border-border">
                  <header className="flex h-8 items-center gap-2 border-b border-border bg-card px-3 text-xs text-muted-foreground">
                    <MessageSquare className="size-3.5 text-info" />
                    <span className="font-medium text-foreground">Other review comments</span>
                  </header>
                  <div>
                    {orphanComments.map((c) => (
                      <InlineCommentCard
                        key={c.id}
                        comment={c}
                        showFilePath
                        isApplying={applyingIdSet.has(c.id)}
                        canApply={canApply}
                        applyDisabledReason={applyDisabledReason}
                        onUpdate={handleUpdateComment}
                        onDelete={handleDeleteComment}
                        onApplySingle={(cmt) => void applyComments([cmt])}
                      />
                    ))}
                  </div>
                </section>
              )}

              {files.map((f) => {
                const lang = getLang(f.path);
                const fileTarget: CommentTarget = { filePath: f.path, scope: 'file' };
                const fileAnchorKey = commentAnchorKey(fileTarget);
                const fileLevelComments = commentsByAnchor.get(fileAnchorKey) ?? [];
                const fileComposerOpen = activeComposerKey === fileAnchorKey;
                const fileCommentCount = commentsCountByFile.get(f.path) ?? 0;

                // Find line anchors actually present in this diff so any shifted/unanchored line comments still render at top of the file.
                const presentAnchors = new Set<string>([fileAnchorKey]);
                for (const l of f.lines) {
                  const t = lineAnchor(f.path, l);
                  if (t) presentAnchors.add(commentAnchorKey(t));
                }
                const unanchoredFileComments = comments.filter(
                  (c) => c.filePath === f.path && !presentAnchors.has(commentAnchorKey(c)),
                );

                return (
                  <section
                    key={f.path}
                    id={fileId(f.path)}
                    className="overflow-hidden rounded-lg border border-border"
                  >
                    <header className="sticky top-0 z-10 flex h-8 items-center gap-2 border-b border-border bg-card px-3 text-xs">
                      <FileIcon name={f.path} className="size-3.5" />
                      <span className="truncate font-mono">{f.path}</span>
                      <div className="ml-auto flex shrink-0 items-center gap-2">
                        <Button
                          variant="ghost"
                          size="xs"
                          title="Add file-level review comment for AI"
                          onClick={() => openComposer(fileTarget)}
                          className={cn(
                            'h-6 px-1.5 text-[11px]',
                            (fileComposerOpen || fileCommentCount > 0) && 'text-info',
                          )}
                        >
                          <MessageSquarePlus className="size-3" />
                          <span>Comment</span>
                          {fileCommentCount > 0 && (
                            <span className="rounded bg-info/15 px-1 font-mono text-[10px]">
                              {fileCommentCount}
                            </span>
                          )}
                        </Button>
                        <span className="font-mono text-[11px]">
                          <span className="text-success">+{f.added}</span>{' '}
                          <span className="text-destructive">−{f.removed}</span>
                        </span>
                      </div>
                    </header>

                    {/* File-level & unanchored comments */}
                    {[...fileLevelComments, ...unanchoredFileComments].map((c) => (
                      <InlineCommentCard
                        key={c.id}
                        comment={c}
                        isApplying={applyingIdSet.has(c.id)}
                        canApply={canApply}
                        applyDisabledReason={applyDisabledReason}
                        onUpdate={handleUpdateComment}
                        onDelete={handleDeleteComment}
                        onApplySingle={(cmt) => void applyComments([cmt])}
                      />
                    ))}

                    {fileComposerOpen && activeComposer && (
                      <InlineCommentComposer
                        target={activeComposer}
                        hasQueuedComments={comments.length > 0}
                        canApply={canApply}
                        applyDisabledReason={applyDisabledReason}
                        onCancel={() => setActiveComposer(null)}
                        onQueue={(body) => {
                          addCommentToQueue(activeComposer, body);
                        }}
                        onApplyNow={(body) => handleApplyFromComposer(activeComposer, body)}
                      />
                    )}

                    {viewMode === 'unified' ? (
                      <table className="w-full border-collapse font-mono text-xs leading-5">
                        <tbody>
                          {f.lines.map((l, i) => {
                            const baseTarget = lineAnchor(f.path, l);
                            const key = baseTarget ? commentAnchorKey(baseTarget) : null;
                            const rowComments = key ? (commentsByAnchor.get(key) ?? []) : [];
                            const isComposerOpen = key !== null && activeComposerKey === key;
                            const hasComment = rowComments.length > 0 || isComposerOpen;

                            return (
                              <Fragment key={i}>
                                <tr className={cn('group', rowClass[l.kind], l.kind !== 'hunk' && 'hover:bg-accent/25')}>
                                  <td className="w-7 select-none pl-1.5 text-center align-middle">
                                    {baseTarget && (
                                      <button
                                        type="button"
                                        title={`Comment on ${baseTarget.side === 'old' ? `−L${baseTarget.lineNumber}` : `L${baseTarget.lineNumber}`}`}
                                        onClick={() =>
                                          openComposer({
                                            ...baseTarget,
                                            contextSnippet: buildContextSnippet(f.lines, i),
                                          })
                                        }
                                        className={cn(
                                          'inline-flex size-4 cursor-pointer items-center justify-center rounded transition-opacity',
                                          hasComment
                                            ? 'bg-info/20 text-info opacity-100'
                                            : 'text-muted-foreground opacity-0 hover:bg-info/20 hover:text-info group-hover:opacity-100 focus-visible:opacity-100',
                                        )}
                                      >
                                        <MessageSquarePlus className="size-3" />
                                      </button>
                                    )}
                                  </td>
                                  <td className="w-10 select-none px-1.5 text-right text-[10px] text-muted-foreground/60">
                                    {l.oldNo ?? ''}
                                  </td>
                                  <td className="w-10 select-none border-r border-border px-1.5 text-right text-[10px] text-muted-foreground/60">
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
                                {rowComments.map((c) => (
                                  <tr key={c.id}>
                                    <td colSpan={5} className="p-0">
                                      <InlineCommentCard
                                        comment={c}
                                        isApplying={applyingIdSet.has(c.id)}
                                        canApply={canApply}
                                        applyDisabledReason={applyDisabledReason}
                                        onUpdate={handleUpdateComment}
                                        onDelete={handleDeleteComment}
                                        onApplySingle={(cmt) => void applyComments([cmt])}
                                      />
                                    </td>
                                  </tr>
                                ))}
                                {isComposerOpen && activeComposer && (
                                  <tr>
                                    <td colSpan={5} className="p-0">
                                      <InlineCommentComposer
                                        target={activeComposer}
                                        hasQueuedComments={comments.length > 0}
                                        canApply={canApply}
                                        applyDisabledReason={applyDisabledReason}
                                        onCancel={() => setActiveComposer(null)}
                                        onQueue={(body) => {
                                          addCommentToQueue(activeComposer, body);
                                        }}
                                        onApplyNow={(body) =>
                                          handleApplyFromComposer(activeComposer, body)
                                        }
                                      />
                                    </td>
                                  </tr>
                                )}
                              </Fragment>
                            );
                          })}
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

                            const leftTarget =
                              row.left && row.left.kind === 'del'
                                ? lineAnchor(f.path, row.left)
                                : null;
                            const rightTarget = row.right ? lineAnchor(f.path, row.right) : null;
                            const leftKey = leftTarget ? commentAnchorKey(leftTarget) : null;
                            const rightKey = rightTarget ? commentAnchorKey(rightTarget) : null;

                            const rowComments = [
                              ...(leftKey ? (commentsByAnchor.get(leftKey) ?? []) : []),
                              ...(rightKey && rightKey !== leftKey
                                ? (commentsByAnchor.get(rightKey) ?? [])
                                : []),
                            ];
                            const leftComposerOpen =
                              leftKey !== null && activeComposerKey === leftKey;
                            const rightComposerOpen =
                              rightKey !== null &&
                              rightKey !== leftKey &&
                              activeComposerKey === rightKey;

                            return (
                              <Fragment key={i}>
                                <tr className="group">
                                  <td
                                    className={cn(
                                      'w-14 select-none px-1.5 text-right text-[10px] text-muted-foreground/60',
                                      row.left && rowClass[row.left.kind],
                                    )}
                                  >
                                    <div className="flex items-center justify-between gap-1">
                                      {leftTarget ? (
                                        <button
                                          type="button"
                                          title={`Comment on −L${leftTarget.lineNumber}`}
                                          onClick={() =>
                                            openComposer({
                                              ...leftTarget,
                                              contextSnippet:
                                                row.leftIdx !== undefined
                                                  ? buildContextSnippet(f.lines, row.leftIdx)
                                                  : undefined,
                                            })
                                          }
                                          className={cn(
                                            'inline-flex size-4 cursor-pointer items-center justify-center rounded transition-opacity',
                                            leftComposerOpen ||
                                              (leftKey && (commentsByAnchor.get(leftKey)?.length ?? 0) > 0)
                                              ? 'bg-info/20 text-info opacity-100'
                                              : 'text-muted-foreground opacity-0 hover:bg-info/20 hover:text-info group-hover:opacity-100 focus-visible:opacity-100',
                                          )}
                                        >
                                          <MessageSquarePlus className="size-3" />
                                        </button>
                                      ) : (
                                        <span className="size-4" />
                                      )}
                                      <span>{row.left?.oldNo ?? ''}</span>
                                    </div>
                                  </td>
                                  <td
                                    className={cn(
                                      'overflow-hidden whitespace-pre border-r border-border px-2',
                                      row.left ? rowClass[row.left.kind] : 'bg-muted/20',
                                    )}
                                  >
                                    {row.left?.text ? highlightLine(row.left.text, lang) : ' '}
                                  </td>
                                  <td
                                    className={cn(
                                      'w-14 select-none px-1.5 text-right text-[10px] text-muted-foreground/60',
                                      row.right && rowClass[row.right.kind],
                                    )}
                                  >
                                    <div className="flex items-center justify-between gap-1">
                                      {rightTarget ? (
                                        <button
                                          type="button"
                                          title={`Comment on L${rightTarget.lineNumber}`}
                                          onClick={() =>
                                            openComposer({
                                              ...rightTarget,
                                              contextSnippet:
                                                row.rightIdx !== undefined
                                                  ? buildContextSnippet(f.lines, row.rightIdx)
                                                  : undefined,
                                            })
                                          }
                                          className={cn(
                                            'inline-flex size-4 cursor-pointer items-center justify-center rounded transition-opacity',
                                            rightComposerOpen ||
                                              (rightKey && (commentsByAnchor.get(rightKey)?.length ?? 0) > 0)
                                              ? 'bg-info/20 text-info opacity-100'
                                              : 'text-muted-foreground opacity-0 hover:bg-info/20 hover:text-info group-hover:opacity-100 focus-visible:opacity-100',
                                          )}
                                        >
                                          <MessageSquarePlus className="size-3" />
                                        </button>
                                      ) : (
                                        <span className="size-4" />
                                      )}
                                      <span>{row.right?.newNo ?? ''}</span>
                                    </div>
                                  </td>
                                  <td
                                    className={cn(
                                      'overflow-hidden whitespace-pre px-2',
                                      row.right ? rowClass[row.right.kind] : 'bg-muted/20',
                                    )}
                                  >
                                    {row.right?.text ? highlightLine(row.right.text, lang) : ' '}
                                  </td>
                                </tr>
                                {rowComments.map((c) => (
                                  <tr key={c.id}>
                                    <td colSpan={4} className="p-0">
                                      <InlineCommentCard
                                        comment={c}
                                        isApplying={applyingIdSet.has(c.id)}
                                        canApply={canApply}
                                        applyDisabledReason={applyDisabledReason}
                                        onUpdate={handleUpdateComment}
                                        onDelete={handleDeleteComment}
                                        onApplySingle={(cmt) => void applyComments([cmt])}
                                      />
                                    </td>
                                  </tr>
                                ))}
                                {(leftComposerOpen || rightComposerOpen) && activeComposer && (
                                  <tr>
                                    <td colSpan={4} className="p-0">
                                      <InlineCommentComposer
                                        target={activeComposer}
                                        hasQueuedComments={comments.length > 0}
                                        canApply={canApply}
                                        applyDisabledReason={applyDisabledReason}
                                        onCancel={() => setActiveComposer(null)}
                                        onQueue={(body) => {
                                          addCommentToQueue(activeComposer, body);
                                        }}
                                        onApplyNow={(body) =>
                                          handleApplyFromComposer(activeComposer, body)
                                        }
                                      />
                                    </td>
                                  </tr>
                                )}
                              </Fragment>
                            );
                          })}
                        </tbody>
                      </table>
                    )}
                  </section>
                );
              })}

              {/* Untracked files (also commentable) */}
              {untracked.map((p) => {
                const fileTarget: CommentTarget = { filePath: p, scope: 'file' };
                const key = commentAnchorKey(fileTarget);
                const fileComments = commentsByAnchor.get(key) ?? [];
                const isComposerOpen = activeComposerKey === key;

                return (
                  <section
                    key={p}
                    id={fileId(p)}
                    className="overflow-hidden rounded-lg border border-border"
                  >
                    <header className="flex h-8 items-center gap-2 border-b border-border bg-card px-3 text-xs">
                      <FileIcon name={p} className="size-3.5" />
                      <span className="truncate font-mono">{p}</span>
                      <span className="rounded bg-success/15 px-1.5 py-px text-[10px] font-medium text-success">
                        untracked
                      </span>
                      <div className="ml-auto flex shrink-0 items-center gap-1">
                        <Button
                          variant="ghost"
                          size="xs"
                          title="Add file-level review comment for AI"
                          onClick={() => openComposer(fileTarget)}
                          className={cn(
                            'h-6 px-1.5 text-[11px]',
                            (isComposerOpen || fileComments.length > 0) && 'text-info',
                          )}
                        >
                          <MessageSquarePlus className="size-3" />
                          <span>Comment</span>
                        </Button>
                      </div>
                    </header>
                    {fileComments.map((c) => (
                      <InlineCommentCard
                        key={c.id}
                        comment={c}
                        isApplying={applyingIdSet.has(c.id)}
                        canApply={canApply}
                        applyDisabledReason={applyDisabledReason}
                        onUpdate={handleUpdateComment}
                        onDelete={handleDeleteComment}
                        onApplySingle={(cmt) => void applyComments([cmt])}
                      />
                    ))}
                    {isComposerOpen && activeComposer && (
                      <InlineCommentComposer
                        target={activeComposer}
                        hasQueuedComments={comments.length > 0}
                        canApply={canApply}
                        applyDisabledReason={applyDisabledReason}
                        onCancel={() => setActiveComposer(null)}
                        onQueue={(body) => {
                          addCommentToQueue(activeComposer, body);
                        }}
                        onApplyNow={(body) => handleApplyFromComposer(activeComposer, body)}
                      />
                    )}
                    <p className="px-3 py-2 text-[11px] text-muted-foreground">
                      New untracked file. It will be staged and committed on merge.
                    </p>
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
