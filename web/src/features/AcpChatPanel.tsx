import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { MentionText } from '../components/MentionText';
import {
  ArrowLeftRight,
  Brain,
  Check,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  Clock,
  Copy,
  Eye,
  FilePenLine,
  Hammer,
  Image as ImageIcon,
  Loader2,
  MessageSquareDashed,
  Pencil,
  Play,
  RotateCcw,
  Quote,
  ShieldAlert,
  ShieldCheck,
  Square,
  Terminal,
  Volume2,
  Wrench,
  X,
  Zap,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { api, wsUrl } from '../api';
import {
  Composer,
  formatPromptWithAttachments,
  parseAttachmentIndex,
  parseDelegatedModel,
  parseDelegatedSubagent,
} from '../components/Composer';
import { MarkdownMessage } from '../components/MarkdownMessage';
import {
  buildLaunchModels,
  detectProviderIdFromCommand,
  formatModelHandoffLabel,
  ModelPickerPopover,
  ProviderMark,
  resolveLaunchCommand,
} from '../components/ModelPickerPopover';
import { PermissionPickerPopover } from '../components/PermissionPickerPopover';
import { QuestionCard, parseQuestions } from '../components/QuestionCard';
import {
  SpawnProposalCard,
  hashSpawnProposal,
  parseSpawnProposals,
} from '../components/SpawnProposalCard';
import { Button } from '../components/ui/button';
import { Tooltip } from '../components/ui/tooltip';
import { normalizeBrowserUrl, type ViewportMode } from './BrowserPanel';

export type BrowserPanelAction =
  | { action: 'open' | 'close' }
  | { action: 'navigate'; url: string }
  | { action: 'reload' | 'back' | 'forward' }
  | { action: 'viewport'; viewport: ViewportMode };
import { cn } from '../lib/utils';
import { useVoiceOutput } from '../hooks/useVoiceOutput';
import { BtwSidechat, type BtwTurn } from './BtwSidechat';
import { ChatSelectionComment, parseQuotedUserMessage } from './ChatSelectionComment';
import type { ACPEvent, ACPOption, ACPPermissionOption, BtwMessage, CreateSubagentRequest, PermissionMode, ProviderInfo, Session, Skill, UploadedAttachment, VoiceLanguage } from '../types/api';

interface QueuedMessage {
  id: string;
  text: string;
  rawPrompt: string;
  attachments: UploadedAttachment[];
}

interface SessionQueueState {
  messages: QueuedMessage[];
  paused: boolean;
}

// Keep waiting queues alive across session and tab switches.
const sessionQueues = new Map<string, SessionQueueState>();

function persistSessionQueue(sessionId: string, messages: QueuedMessage[], paused: boolean) {
  if (messages.length === 0 && !paused) {
    sessionQueues.delete(sessionId);
    return;
  }
  sessionQueues.set(sessionId, { messages, paused });
}

interface AcpChatPanelProps {
  session: Session;
  acpModels?: ACPOption[];
  codexModels?: ACPOption[];
  providerModels?: Record<string, ACPOption[]>;
  providers?: ProviderInfo[];
  skills?: Skill[];
  onOpenSkills?: () => void;
  onOpenProviderSetup?: () => void;
  workspacePath?: string;
  subRepos?: string[];
  defaultPermissionMode?: PermissionMode;
  onModelChange?: (modelId: string) => void;
  onPermissionModeChange?: (mode: PermissionMode) => void;
  onSessionUpdated?: (session: Session) => void;
  onRefreshModels?: () => void;
  onSpawnProposedSubagents?: (requests: CreateSubagentRequest[]) => Promise<void>;
  subagents?: Session[];
  onOpenSubagent?: (sessionId: string) => void;
  onOpenFile?: (path: string) => void;
  onBrowserCommand?: (cmd: BrowserPanelAction) => void;
  onWorkingChange?: (working: boolean) => void;
  onTurnDone?: (durationSec: number | null) => void;
  onApprovalRequired?: (title: string, requestKey: string) => void;
  onApprovalResolved?: () => void;
  onStreamClosed: () => void;
  jumpToTurn?: { turn: number; nonce: number } | null;
  voiceEnabled?: boolean;
  voiceLanguage?: VoiceLanguage;
  voiceOutputEnabled?: boolean;
  voiceOutputAutoRead?: boolean;
  voiceOutputRate?: number;
}

type ChatItem =
  | { kind: 'user'; key: string; text: string }
  | { kind: 'worktime'; key: string; seconds: number }
  | { kind: 'assistant'; key: string; text: string }
  | { kind: 'thought'; key: string; text: string }
  | { kind: 'tool'; key: string; id: string; title: string; status: string }
  | {
      kind: 'permission';
      key: string;
      rawId: unknown;
      title: string;
      options: ACPPermissionOption[];
      resolved?: string;
    }
  | {
      kind: 'handoff';
      key: string;
      fromMark: string;
      fromLabel: string;
      toMark: string;
      toLabel: string;
    }
  | { kind: 'error'; key: string; text: string };

function applyEvent(items: ChatItem[], ev: ACPEvent, seq: number): ChatItem[] {
  const key = `${ev.type}-${seq}`;
  switch (ev.type) {
    case 'user':
      return [...items, { kind: 'user', key, text: ev.text ?? '' }];
    case 'assistant_chunk': {
      const last = items[items.length - 1];
      if (last && last.kind === 'assistant') {
        const next = items.slice(0, -1);
        next.push({ ...last, text: last.text + (ev.text ?? '') });
        return next;
      }
      return [...items, { kind: 'assistant', key, text: ev.text ?? '' }];
    }
    case 'thought_chunk': {
      const last = items[items.length - 1];
      if (last && last.kind === 'thought') {
        const next = items.slice(0, -1);
        next.push({ ...last, text: last.text + (ev.text ?? '') });
        return next;
      }
      return [...items, { kind: 'thought', key, text: ev.text ?? '' }];
    }
    case 'tool_call': {
      const id = ev.id ?? key;
      const idx = items.findIndex((it) => it.kind === 'tool' && it.id === id);
      if (idx >= 0) {
        const existing = items[idx] as Extract<ChatItem, { kind: 'tool' }>;
        const copy = items.slice();
        copy[idx] = {
          ...existing,
          title: ev.title || existing.title,
          status: ev.status || existing.status,
        };
        return copy;
      }
      return [
        ...items,
        {
          kind: 'tool',
          key,
          id,
          title: ev.title || 'Tool call',
          status: ev.status || 'in_progress',
        },
      ];
    }
    case 'permission_request':
      return [
        ...items,
        {
          kind: 'permission',
          key,
          rawId: ev.raw_id,
          title: ev.title || 'Permission requested',
          options: ev.options ?? [],
          resolved:
            ev.status === 'auto_approved'
              ? `${ev.text || 'Allowed'} (auto)`
              : ev.status === 'resolved'
                ? ev.text || 'Resolved'
                : undefined,
        },
      ];
    case 'handoff': {
      const nextItem: ChatItem = {
        kind: 'handoff',
        key,
        fromMark: ev.from_mark ?? '',
        fromLabel: ev.from_label ?? '',
        toMark: ev.to_mark ?? '',
        toLabel: ev.to_label ?? '',
      };
      const last = items[items.length - 1];
      if (last && last.kind === 'handoff') {
        return [...items.slice(0, -1), nextItem];
      }
      return [...items, nextItem];
    }
    case 'error':
      return [...items, { kind: 'error', key, text: ev.text ?? 'Unknown error' }];
    default:
      return items;
  }
}

function settleTools(items: ChatItem[], nextStatus: string): ChatItem[] {
  let changed = false;
  const out = items.map((it) => {
    if (it.kind === 'tool' && (it.status === 'in_progress' || it.status === 'pending')) {
      changed = true;
      return { ...it, status: nextStatus };
    }
    return it;
  });
  return changed ? out : items;
}

function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return rem === 0 ? `${m}m` : `${m}m ${rem}s`;
}

interface TurnEntry {
  key: string;
  prompt: string;
  reply: string;
}

function parseUserMessage(raw: string): { text: string; images: { name: string; url: string }[] } {
  const images: { name: string; url: string }[] = [];
  const re = /\[Attached image "([^"]+)":\s*([^\]]+)\]/g;
  const text = raw
    .replace(re, (_match, name: string, rawPath: string) => {
      const filename = rawPath.trim().split(/[\\/]/).pop() ?? '';
      if (filename) {
        images.push({ name, url: `/api/attachments/${encodeURIComponent(filename)}` });
      }
      return '';
    })
    .replace(/\n{3,}/g, '\n\n')
    .trim();
  return { text, images };
}

function renderUserTextWithImageRefs(
  text: string,
  images: { name: string; url: string }[],
  onOpenImage: (img: { name: string; url: string }) => void,
) {
  if (images.length === 0) return text;
  const byIndex = new Map<number, { name: string; url: string }>();
  for (const img of images) {
    const idx = parseAttachmentIndex(img.name);
    if (idx !== null && !byIndex.has(idx)) byIndex.set(idx, img);
  }
  if (byIndex.size === 0) return text;

  const parts: ReactNode[] = [];
  const re = /\bimage(\d+)\b/g;
  let lastIdx = 0;
  for (const m of text.matchAll(re)) {
    const start = m.index ?? 0;
    const img = byIndex.get(Number(m[1]));
    if (!img) continue;
    if (start > lastIdx) parts.push(text.slice(lastIdx, start));
    parts.push(
      <button
        key={`img-ref-${start}`}
        type="button"
        title={`View ${img.name}`}
        onClick={() => onOpenImage(img)}
        className="mx-0.5 inline-flex cursor-pointer items-center gap-1 rounded bg-background/60 px-1.5 py-px align-baseline text-[13px] font-medium leading-snug text-info underline decoration-info/50 underline-offset-2 transition-colors hover:bg-background/80 hover:text-info/80 hover:decoration-info"
      >
        <ImageIcon className="size-3.5 shrink-0" aria-hidden="true" />
        <span>{m[0]}</span>
      </button>,
    );
    lastIdx = start + m[0].length;
  }
  if (lastIdx === 0) return text;
  if (lastIdx < text.length) parts.push(text.slice(lastIdx));
  return parts;
}

function extractTurns(items: ChatItem[]): TurnEntry[] {
  const turns: TurnEntry[] = [];
  for (const it of items) {
    if (it.kind === 'user') {
      const rawText = parseUserMessage(it.text).text;
      const quoted = parseQuotedUserMessage(rawText);
      turns.push({ key: it.key, prompt: quoted ? quoted.body : rawText, reply: '' });
    } else if (it.kind === 'assistant' && turns.length > 0 && !turns[turns.length - 1].reply) {
      turns[turns.length - 1].reply = it.text.replace(/\s+/g, ' ').trim();
    }
  }
  return turns;
}

function insertWorktimeAfterLastUser(items: ChatItem[], key: string, seconds: number): ChatItem[] {
  let lastUserIdx = -1;
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].kind === 'user') {
      lastUserIdx = i;
      break;
    }
  }
  if (lastUserIdx < 0) {
    return items;
  }
  const next = items.slice();
  if (next[lastUserIdx + 1]?.kind === 'worktime') {
    next[lastUserIdx + 1] = { kind: 'worktime', key, seconds };
    return next;
  }
  next.splice(lastUserIdx + 1, 0, { kind: 'worktime', key, seconds });
  return next;
}

export function AcpChatPanel({
  session,
  acpModels = [],
  codexModels = [],
  providerModels = {},
  providers = [],
  skills = [],
  onOpenSkills,
  onOpenProviderSetup,
  workspacePath,
  subRepos,
  defaultPermissionMode = 'approval-required',
  onModelChange,
  onPermissionModeChange,
  onSessionUpdated,
  onRefreshModels,
  onSpawnProposedSubagents,
  subagents = [],
  onOpenSubagent,
  onOpenFile,
  onBrowserCommand,
  onWorkingChange,
  onTurnDone,
  onApprovalRequired,
  onApprovalResolved,
  onStreamClosed,
  jumpToTurn,
  voiceEnabled = false,
  voiceLanguage = 'auto',
  voiceOutputEnabled = false,
  voiceOutputAutoRead = false,
  voiceOutputRate = 1,
}: AcpChatPanelProps) {
  const voiceOutput = useVoiceOutput({
    enabled: voiceOutputEnabled,
    language: voiceLanguage,
    rate: voiceOutputRate,
  });
  const [autoReadNonce, setAutoReadNonce] = useState(0);
  const [items, setItems] = useState<ChatItem[]>([]);
  const [spawnStates, setSpawnStates] = useState<Record<string, import('../types/api').SpawnProposalState>>({});
  const [models, setModels] = useState<ACPOption[]>([]);
  const [currentModel, setCurrentModel] = useState<string>(session.model_id ?? '');
  const [modes, setModes] = useState<ACPOption[]>([]);
  const [currentMode, setCurrentMode] = useState<string>('');
  const [permissionMode, setPermissionMode] = useState<PermissionMode>(defaultPermissionMode);
  const [agentStatus, setAgentStatus] = useState<string>(
    session.status === 'running' ? 'initializing' : session.status,
  );
  const [connState, setConnState] = useState<'connecting' | 'open' | 'closed'>('connecting');
  const [resuming, setResuming] = useState(false);
  const [switchingProvider, setSwitchingProvider] = useState(false);
  const [resumeTick, setResumeTick] = useState(0);
  const [prompt, setPrompt] = useState('');
  const [composerFocusNonce, setComposerFocusNonce] = useState(0);
  const [attachments, setAttachments] = useState<UploadedAttachment[]>([]);
  const [queuedMessages, setQueuedMessages] = useState<QueuedMessage[]>(
    () => sessionQueues.get(session.id)?.messages ?? [],
  );
  const [interrupting, setInterrupting] = useState(false);
  const [queuePaused, setQueuePaused] = useState<boolean>(
    () => sessionQueues.get(session.id)?.paused ?? false,
  );
  const [elapsedSec, setElapsedSec] = useState(0);
  const [hoveredTurn, setHoveredTurn] = useState<{ idx: number; top: number } | null>(null);
  const [activeTurnKey, setActiveTurnKey] = useState<string | null>(null);
  const [highlightedTurnKey, setHighlightedTurnKey] = useState<string | null>(null);
  const [lightboxImage, setLightboxImage] = useState<{ name: string; url: string } | null>(null);
  const [lightboxZoomed, setLightboxZoomed] = useState(false);
  const [btwOpen, setBtwOpen] = useState(false);
  const [btwMessages, setBtwMessages] = useState<BtwTurn[]>([]);
  const [btwLoading, setBtwLoading] = useState(false);
  const btwAbortRef = useRef<AbortController | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const railWrapRef = useRef<HTMLDivElement | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const turnRefs = useRef<Map<string, HTMLDivElement>>(new Map());
  const bottomRef = useRef<HTMLDivElement | null>(null);
  const seqRef = useRef(0);
  const lastServerSeqRef = useRef(0);
  const [visibleBlocks, setVisibleBlocks] = useState(80);
  const turnStartRef = useRef<number | null>(null);
  const lastSessionIdRef = useRef<string | null>(null);
  const forceConnectRef = useRef(false);
  const queuedMessagesRef = useRef<QueuedMessage[]>([]);
  queuedMessagesRef.current = queuedMessages;
  const queuePausedRef = useRef(queuePaused);
  queuePausedRef.current = queuePaused;

  function updateQueue(sessionId: string, messages: QueuedMessage[], paused = queuePausedRef.current) {
    persistSessionQueue(sessionId, messages, paused);
    if (lastSessionIdRef.current !== sessionId) return;
    queuedMessagesRef.current = messages;
    queuePausedRef.current = paused;
    setQueuedMessages(messages);
    setQueuePaused(paused);
  }
  const agentStatusRef = useRef(agentStatus);
  agentStatusRef.current = agentStatus;
  const manualStopRef = useRef(false);
  const switchingProviderRef = useRef(false);
  const interruptTimerRef = useRef<number | null>(null);
  const readyDispatchTimerRef = useRef<number | null>(null);
  const onStreamClosedRef = useRef(onStreamClosed);
  onStreamClosedRef.current = onStreamClosed;
  const onRefreshModelsRef = useRef(onRefreshModels);
  onRefreshModelsRef.current = onRefreshModels;
  const onWorkingChangeRef = useRef(onWorkingChange);
  onWorkingChangeRef.current = onWorkingChange;
  const onTurnDoneRef = useRef(onTurnDone);
  onTurnDoneRef.current = onTurnDone;
  const onApprovalRequiredRef = useRef(onApprovalRequired);
  onApprovalRequiredRef.current = onApprovalRequired;
  const onApprovalResolvedRef = useRef(onApprovalResolved);
  onApprovalResolvedRef.current = onApprovalResolved;

  useEffect(() => {
    setPermissionMode(defaultPermissionMode);
  }, [defaultPermissionMode]);

  useEffect(() => {
    const sessionChanged = lastSessionIdRef.current !== session.id;
    if (sessionChanged) {
      lastSessionIdRef.current = session.id;
      forceConnectRef.current = false;
      manualStopRef.current = false;
      if (interruptTimerRef.current !== null) {
        window.clearTimeout(interruptTimerRef.current);
        interruptTimerRef.current = null;
      }
      if (readyDispatchTimerRef.current !== null) {
        window.clearTimeout(readyDispatchTimerRef.current);
        readyDispatchTimerRef.current = null;
      }
      const savedQueue = sessionQueues.get(session.id);
      queuedMessagesRef.current = savedQueue?.messages ?? [];
      queuePausedRef.current = savedQueue?.paused ?? false;
      setQueuedMessages(savedQueue?.messages ?? []);
      setInterrupting(false);
      setQueuePaused(savedQueue?.paused ?? false);
      setItems([]);
      setModels([]);
      setCurrentModel(session.model_id ?? '');
      setModes([]);
      setCurrentMode('');
      seqRef.current = 0;
      lastServerSeqRef.current = 0;
      setVisibleBlocks(80);
      turnStartRef.current = null;
      btwAbortRef.current?.abort();
      btwAbortRef.current = null;
      setBtwOpen(false);
      setBtwMessages([]);
      setBtwLoading(false);
      setSpawnStates({});
    }

    let cancelled = false;

    if (sessionChanged) {
      api
        .getSpawnProposalStates(session.id)
        .then((states) => {
          if (!cancelled && states) setSpawnStates(states);
        })
        .catch(() => {
          // ignore if spawn proposal states cannot be fetched
        });
    }

    const loadPersistedHistory = async () => {
      try {
        const events = await api.getSessionEvents(session.id);
        if (cancelled) return;
        let next: ChatItem[] = [];
        for (const ev of events) {
          next = applyEvent(next, ev, ++seqRef.current);
        }
        setItems(settleTools(next, 'completed'));
      } catch {
        // leave empty if history cannot be fetched
      }
    };

    if (session.status !== 'running' && !forceConnectRef.current) {
      setAgentStatus(session.status);
      setConnState('closed');
      if (sessionChanged) void loadPersistedHistory();
      return () => {
        cancelled = true;
      };
    }
    forceConnectRef.current = false;

    const sinceSeq = !sessionChanged && lastServerSeqRef.current > 0 ? lastServerSeqRef.current : 0;
    const url = wsUrl(`/api/sessions/${encodeURIComponent(session.id)}/stream${sinceSeq > 0 ? `?since_seq=${sinceSeq}` : ''}`);
    setConnState('connecting');

    let opened = false;
    let replaying = true;
    let replayItems: ChatItem[] = [];
    const ws = new WebSocket(url);
    wsRef.current = ws;

    ws.onopen = () => {
      opened = true;
      setConnState('open');
    };
    const scheduleReadyDispatch = () => {
      if (
        manualStopRef.current ||
        queuePausedRef.current ||
        queuedMessagesRef.current.length === 0
      ) {
        return;
      }
      if (readyDispatchTimerRef.current !== null) {
        window.clearTimeout(readyDispatchTimerRef.current);
      }
      readyDispatchTimerRef.current = window.setTimeout(() => {
        readyDispatchTimerRef.current = null;
        if (
          agentStatusRef.current === 'ready' &&
          !manualStopRef.current &&
          !queuePausedRef.current &&
          queuedMessagesRef.current.length > 0 &&
          wsRef.current?.readyState === WebSocket.OPEN
        ) {
          const [next, ...rest] = queuedMessagesRef.current;
          updateQueue(session.id, rest, false);
          wsRef.current.send(JSON.stringify({ type: 'prompt', text: next.text }));
        }
      }, 150);
    };

    ws.onmessage = (e) => {
      if (typeof e.data !== 'string') return;
      let ev: ACPEvent;
      try {
        ev = JSON.parse(e.data) as ACPEvent;
      } catch {
        return;
      }
      if (ev.type === 'snapshot_done') {
        replaying = false;
        if (sinceSeq > 0) {
          if (replayItems.length > 0) {
            setItems((prev) => {
              const merged = [...prev, ...replayItems];
              return agentStatusRef.current === 'thinking'
                ? merged
                : settleTools(merged, 'completed');
            });
          }
        } else {
          const committed =
            agentStatusRef.current === 'thinking'
              ? replayItems
              : settleTools(replayItems, 'completed');
          setItems(committed);
        }
        replayItems = [];
        if (agentStatusRef.current === 'thinking' && turnStartRef.current === null) {
          turnStartRef.current = Date.now();
          setElapsedSec(0);
        } else if (agentStatusRef.current === 'ready') {
          scheduleReadyDispatch();
        }
        return;
      }
      if (ev.type === 'status' && ev.status) {
        if (!replaying && ev.status === 'thinking') {
          if (readyDispatchTimerRef.current !== null) {
            window.clearTimeout(readyDispatchTimerRef.current);
            readyDispatchTimerRef.current = null;
          }
          if (turnStartRef.current === null) {
            turnStartRef.current = Date.now();
            setElapsedSec(0);
          }
        }
        agentStatusRef.current = ev.status;
        setAgentStatus(ev.status);
        if (!replaying && ev.status === 'ready') {
          scheduleReadyDispatch();
        }
        return;
      }
      if (ev.type === 'meta') {
        if (ev.models && ev.models.length > 0) {
          setModels(ev.models);
          if (!replaying) onRefreshModelsRef.current?.();
        }
        if (ev.current_model) setCurrentModel(ev.current_model);
        if (ev.modes && ev.modes.length > 0) setModes(ev.modes);
        if (ev.current_mode) setCurrentMode(ev.current_mode);
        if (ev.current_permission_mode) setPermissionMode(ev.current_permission_mode);
        return;
      }
      if (ev.type === 'turn_done') {
        if (replaying) {
          turnStartRef.current = null;
          agentStatusRef.current = 'ready';
          setAgentStatus('ready');
          replayItems = settleTools(replayItems, 'completed');
          return;
        }
        if (interruptTimerRef.current !== null) {
          window.clearTimeout(interruptTimerRef.current);
          interruptTimerRef.current = null;
        }
        setInterrupting(false);
        const finalSec =
          turnStartRef.current !== null
            ? Math.max(1, Math.round((Date.now() - turnStartRef.current) / 1000))
            : null;
        turnStartRef.current = null;
        agentStatusRef.current = 'ready';
        setAgentStatus('ready');
        const wtKey = `worktime-${++seqRef.current}`;
        setItems((prev) => {
          const settled = settleTools(prev, 'completed');
          return finalSec !== null ? insertWorktimeAfterLastUser(settled, wtKey, finalSec) : settled;
        });
        onTurnDoneRef.current?.(finalSec);
        setAutoReadNonce((n) => n + 1);

        if (manualStopRef.current) {
          manualStopRef.current = false;
          if (queuedMessagesRef.current.length > 0) {
            updateQueue(session.id, queuedMessagesRef.current, true);
          }
        } else if (queuedMessagesRef.current.length > 0 && ws.readyState === WebSocket.OPEN) {
          const [next, ...rest] = queuedMessagesRef.current;
          updateQueue(session.id, rest, false);
          ws.send(JSON.stringify({ type: 'prompt', text: next.text }));
        }
        return;
      }
      if (typeof ev.seq === 'number' && ev.seq > 0) {
        if (ev.seq <= lastServerSeqRef.current) return;
        lastServerSeqRef.current = ev.seq;
      }
      const seq = ++seqRef.current;
      if (
        !replaying &&
        ev.type === 'permission_request' &&
        ev.status !== 'auto_approved' &&
        ev.status !== 'resolved'
      ) {
        const reqKey = JSON.stringify(ev.raw_id ?? `${ev.title ?? ''}-${seq}`);
        onApprovalRequiredRef.current?.(ev.title || 'Approval required', reqKey);
      }
      if (replaying) {
        replayItems = applyEvent(replayItems, ev, seq);
      } else {
        setItems((prev) => applyEvent(prev, ev, seq));
      }
    };
    ws.onclose = () => {
      if (wsRef.current === ws) wsRef.current = null;
      if (interruptTimerRef.current !== null) {
        window.clearTimeout(interruptTimerRef.current);
        interruptTimerRef.current = null;
      }
      if (readyDispatchTimerRef.current !== null) {
        window.clearTimeout(readyDispatchTimerRef.current);
        readyDispatchTimerRef.current = null;
      }
      setInterrupting(false);
      if (switchingProviderRef.current) return;
      setConnState('closed');
      if (!opened) {
        // Live stream not available (e.g. server restarted) — show persisted history.
        void loadPersistedHistory();
      }
      onStreamClosedRef.current();
    };

    return () => {
      cancelled = true;
      if (interruptTimerRef.current !== null) {
        window.clearTimeout(interruptTimerRef.current);
        interruptTimerRef.current = null;
      }
      if (readyDispatchTimerRef.current !== null) {
        window.clearTimeout(readyDispatchTimerRef.current);
        readyDispatchTimerRef.current = null;
      }
      wsRef.current = null;
      ws.close();
    };
  }, [session.id, session.status, resumeTick]);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [items, agentStatus]);

  useEffect(() => {
    if (!autoReadNonce || !voiceOutputEnabled || !voiceOutputAutoRead) return;
    for (let i = items.length - 1; i >= 0; i--) {
      const it = items[i];
      if (it.kind === 'assistant' && it.text.trim()) {
        voiceOutput.speak(it.key, it.text);
        break;
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoReadNonce]);

  async function sendText(
    text: string,
    rawPrompt = text,
    prevAttachments: UploadedAttachment[] = [],
    clearComposer = true,
  ) {
    if (!text || resuming) return;
    voiceOutput.stop();
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: 'prompt', text }));
      if (clearComposer) {
        setPrompt('');
        setAttachments([]);
      }
      return;
    }

    // Session was paused/closed or server restarted — resume seamlessly on the same thread.
    setResuming(true);
    setAgentStatus('initializing');
    if (clearComposer) {
      setPrompt('');
      setAttachments([]);
    }
    try {
      await api.resumeSession(
        session.id,
        text,
        permissionMode,
        currentModel || session.model_id || undefined,
        currentMode || undefined,
      );
      forceConnectRef.current = true;
      setResumeTick((t) => t + 1);
      onStreamClosedRef.current();
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Failed to resume session';
      const seq = ++seqRef.current;
      setItems((prev) => [...prev, { kind: 'error', key: `resume-err-${seq}`, text: msg }]);
      setAgentStatus(session.status);
      if (clearComposer) {
        setPrompt(rawPrompt);
        setAttachments(prevAttachments);
      }
    } finally {
      setResuming(false);
    }
  }

  function submitDirectPrompt(text: string, mode: 'default' | 'immediate' | 'btw' = 'default') {
    const clean = text.trim();
    if (!clean || resuming) return;
    if (mode === 'btw') {
      void askBtw(clean);
      return;
    }
    if (isBusy && connState === 'open') {
      const nextItem: QueuedMessage = {
        id: `q-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
        text: clean,
        rawPrompt: clean,
        attachments: [],
      };
      if (mode === 'immediate') {
        const updated = [nextItem, ...queuedMessagesRef.current];
        updateQueue(session.id, updated, false);
        runQueuedImmediately(nextItem.id);
        return;
      }
      const updated = [...queuedMessagesRef.current, nextItem];
      updateQueue(session.id, updated, false);
      manualStopRef.current = false;
      return;
    }
    void sendText(clean, clean, [], false);
  }

  function handleQuoteToComposer(quotedBlock: string) {
    setPrompt((prev) => {
      if (!prev.trim()) return quotedBlock;
      const sep = prev.endsWith('\n') ? '\n' : '\n\n';
      return `${prev}${sep}${quotedBlock}`;
    });
    setComposerFocusNonce((n) => n + 1);
  }

  function jumpToQuotedText(quote: string, userBlockKey: string) {
    const normalize = (s: string) => s.replace(/\s+/g, ' ').trim().toLowerCase();
    const needle = normalize(quote);
    if (!needle) return;
    const shortNeedle = needle.length > 48 ? needle.slice(0, 48).trim() : needle;
    const firstLine = normalize(quote.split('\n').find((l) => l.trim().length > 0) ?? '');

    const matchesText = (raw: string) => {
      const hay = normalize(raw);
      return (
        hay.includes(needle) ||
        (shortNeedle.length >= 6 && hay.includes(shortNeedle)) ||
        (firstLine.length >= 6 && hay.includes(firstLine))
      );
    };

    const flashEl = (target: HTMLElement) => {
      target.scrollIntoView({ behavior: 'smooth', block: 'center' });
      const prevOutline = target.style.outline;
      const prevBg = target.style.backgroundColor;
      const prevRadius = target.style.borderRadius;
      const prevTransition = target.style.transition;
      target.style.transition = 'background-color 250ms ease, outline-color 250ms ease';
      target.style.outline = '1px solid rgba(56, 189, 248, 0.7)';
      target.style.backgroundColor = 'rgba(56, 189, 248, 0.14)';
      target.style.borderRadius = target.style.borderRadius || '6px';
      window.setTimeout(() => {
        target.style.outline = prevOutline;
        target.style.backgroundColor = prevBg;
        target.style.borderRadius = prevRadius;
        target.style.transition = prevTransition;
      }, 1800);
    };

    const userIdx = blocks.findIndex((b) => b.key === userBlockKey);
    const searchStart = userIdx >= 0 ? userIdx - 1 : blocks.length - 1;
    let matchIdx = -1;
    for (let i = searchStart; i >= 0; i--) {
      const b = blocks[i];
      if (b.kind !== 'assistant' && b.kind !== 'user' && b.kind !== 'error') continue;
      if (matchesText(b.text)) {
        matchIdx = i;
        break;
      }
    }

    const highlightTarget = (blockKey: string) => {
      const root = scrollRef.current;
      if (!root) return;
      const escaped = typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
        ? CSS.escape(blockKey)
        : blockKey.replace(/["\\]/g, '\\$&');
      const blockEl = root.querySelector<HTMLElement>(`[data-block-key="${escaped}"]`);
      if (!blockEl) return;

      // Prefer the deepest semantic element containing the quoted text so we jump to the exact line/paragraph.
      const candidates = blockEl.querySelectorAll<HTMLElement>('p, li, pre, code, blockquote, h1, h2, h3, h4, td, tr, div');
      let target: HTMLElement = blockEl;
      for (const el of candidates) {
        if (matchesText(el.textContent ?? '')) {
          target = el;
        }
      }
      flashEl(target);
    };

    if (matchIdx >= 0) {
      const matchKey = blocks[matchIdx].key;
      if (matchIdx < hiddenBlockCount) {
        setVisibleBlocks((prev) => Math.max(prev, blocks.length - matchIdx + 5));
        window.requestAnimationFrame(() => {
          window.requestAnimationFrame(() => highlightTarget(matchKey));
        });
      } else {
        highlightTarget(matchKey);
      }
      return;
    }

    // Fallback: scan rendered selectable DOM nodes (handles stripped Markdown formatting).
    const root = scrollRef.current;
    if (!root) return;
    const nodes = root.querySelectorAll<HTMLElement>(
      '[data-chat-selectable="assistant"] p, [data-chat-selectable="assistant"] li, [data-chat-selectable="assistant"] pre, [data-chat-selectable="assistant"] blockquote, [data-chat-selectable="user"]',
    );
    for (let i = nodes.length - 1; i >= 0; i--) {
      if (matchesText(nodes[i].textContent ?? '')) {
        flashEl(nodes[i]);
        break;
      }
    }
  }

  async function askBtw(question: string) {
    const clean = question.trim();
    if (!clean) {
      setBtwOpen(true);
      return;
    }
    btwAbortRef.current?.abort();
    const ctrl = new AbortController();
    btwAbortRef.current = ctrl;

    const history: BtwMessage[] = btwMessages
      .filter((m) => !m.error && m.text.trim() !== '')
      .map((m) => ({ role: m.role, text: m.text }));

    const userId = `btw-u-${Date.now().toString(36)}`;
    const assistantId = `btw-a-${Date.now().toString(36)}`;
    setBtwOpen(true);
    setBtwLoading(true);
    setBtwMessages((prev) => [
      ...prev,
      { id: userId, role: 'user', text: clean },
      { id: assistantId, role: 'assistant', text: '', streaming: true },
    ]);

    try {
      const answer = await api.askBtwStream(
        session.id,
        clean,
        history,
        currentModel || undefined,
        (chunk) => {
          setBtwMessages((prev) =>
            prev.map((m) => (m.id === assistantId ? { ...m, text: m.text + chunk } : m)),
          );
        },
        ctrl.signal,
      );
      setBtwMessages((prev) =>
        prev.map((m) =>
          m.id === assistantId
            ? { ...m, text: m.text || answer || '(No response)', streaming: false }
            : m,
        ),
      );
    } catch (err) {
      if (ctrl.signal.aborted) {
        setBtwMessages((prev) =>
          prev.map((m) =>
            m.id === assistantId
              ? { ...m, text: m.text || 'Cancelled.', streaming: false }
              : m,
          ),
        );
      } else {
        const msg = err instanceof Error ? err.message : 'Sidechat request failed';
        setBtwMessages((prev) =>
          prev.map((m) =>
            m.id === assistantId ? { ...m, text: msg, streaming: false, error: true } : m,
          ),
        );
      }
    } finally {
      if (btwAbortRef.current === ctrl) btwAbortRef.current = null;
      setBtwLoading(false);
    }
  }

  function tryHandleBtwCommand(raw: string): boolean {
    const match = /^\s*\/btw(?:\s+([\s\S]*))?$/i.exec(raw);
    if (!match) return false;
    const question = (match[1] ?? '').trim();
    setPrompt('');
    setAttachments([]);
    void askBtw(question);
    return true;
  }

  function tryHandleBrowserCommand(raw: string): boolean {
    if (!onBrowserCommand) return false;
    const match = /^\s*\/browser(?:\s+([\s\S]*))?$/i.exec(raw);
    if (!match) return false;
    const arg = (match[1] ?? '').trim();
    const clear = () => {
      setPrompt('');
      setAttachments([]);
    };

    if (!arg) {
      onBrowserCommand({ action: 'open' });
      clear();
      return true;
    }

    const lower = arg.toLowerCase();
    if (lower === 'reload' || lower === 'refresh') {
      onBrowserCommand({ action: 'reload' });
      clear();
      return true;
    }
    if (lower === 'back' || lower === 'forward') {
      onBrowserCommand({ action: lower });
      clear();
      return true;
    }
    if (lower === 'close' || lower === 'hide') {
      onBrowserCommand({ action: 'close' });
      clear();
      return true;
    }
    if (lower === 'desktop' || lower === 'tablet' || lower === 'mobile') {
      onBrowserCommand({ action: 'viewport', viewport: lower });
      clear();
      return true;
    }

    const looksLikeUrl =
      !/\s/.test(arg) &&
      (/^[a-zA-Z][a-zA-Z\d+\-.]*:\/\//.test(arg) ||
        /^:?\d{2,5}(\/.*)?$/.test(arg) ||
        /^(localhost|127\.0\.0\.1|\[::1\]|0\.0\.0\.0)(:\d+)?(\/.*)?$/i.test(arg) ||
        /\.[a-z]{2,}(:\d+)?(\/.*)?$/i.test(arg));

    if (looksLikeUrl && normalizeBrowserUrl(arg)) {
      onBrowserCommand({ action: 'navigate', url: arg });
      clear();
      return true;
    }

    return false;
  }

  async function tryHandleModelMention(
    rawPrompt: string,
    prevAttachments: UploadedAttachment[],
  ): Promise<boolean> {
    const subMatch = parseDelegatedSubagent(rawPrompt, subagents);
    if (subMatch) {
      const { subagent: target, rest } = subMatch;
      if (!rest && prevAttachments.length === 0) {
        setPrompt('');
        onOpenSubagent?.(target.id);
        return true;
      }
      const fullTask = formatPromptWithAttachments(rest, prevAttachments);
      setPrompt('');
      setAttachments([]);
      try {
        await api.sendSessionPrompt(target.id, fullTask);
        onOpenSubagent?.(target.id);
      } catch (err) {
        const msg = err instanceof Error ? err.message : 'Failed to send prompt to sub-agent';
        const seq = ++seqRef.current;
        setItems((prev) => [...prev, { kind: 'error', key: `delegate-err-${seq}`, text: msg }]);
      }
      return true;
    }

    const delegated = parseDelegatedModel(rawPrompt, pickerModels);
    if (!delegated) return false;
    const { model: target, rest } = delegated;

    if (!rest && prevAttachments.length === 0) {
      setPrompt('');
      await handleModelChange(target.id);
      return true;
    }

    if (!onSpawnProposedSubagents) return false;

    const fullTask = formatPromptWithAttachments(rest, prevAttachments);
    const title = (rest.split('\n')[0] || target.name).slice(0, 64);
    setPrompt('');
    setAttachments([]);
    try {
      await onSpawnProposedSubagents([
        {
          title,
          role: target.name,
          repo_subpath: session.repo_subpath || undefined,
          agent_command: resolveLaunchCommand(target, permissionMode !== 'full-access'),
          prompt: fullTask,
          model_id: target.isModel ? (target.rawModelId ?? target.id) : undefined,
          permission_mode: permissionMode,
          inherit_context: true,
        },
      ]);
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Failed to delegate to model';
      const seq = ++seqRef.current;
      setItems((prev) => [...prev, { kind: 'error', key: `delegate-err-${seq}`, text: msg }]);
    }
    return true;
  }

  async function sendPrompt() {
    const rawPrompt = prompt;
    if (tryHandleBtwCommand(rawPrompt)) return;
    if (tryHandleBrowserCommand(rawPrompt)) return;
    const prevAttachments = attachments;
    if (await tryHandleModelMention(rawPrompt, prevAttachments)) return;
    const text = formatPromptWithAttachments(rawPrompt, prevAttachments);
    if (!text || resuming) return;

    if (isBusy && connState === 'open') {
      const nextItem: QueuedMessage = {
        id: `q-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
        text,
        rawPrompt,
        attachments: prevAttachments,
      };
      const updated = [...queuedMessagesRef.current, nextItem];
      updateQueue(session.id, updated, false);
      manualStopRef.current = false;
      setPrompt('');
      setAttachments([]);
      return;
    }

    await sendText(text, rawPrompt, prevAttachments);
  }

  function runQueuedImmediately(id: string) {
    const list = queuedMessagesRef.current;
    const target = list.find((q) => q.id === id);
    if (!target) return;

    const reordered = [target, ...list.filter((q) => q.id !== id)];
    updateQueue(session.id, reordered, false);
    manualStopRef.current = false;

    if (isBusy && wsRef.current?.readyState === WebSocket.OPEN) {
      setInterrupting(true);
      wsRef.current.send(JSON.stringify({ type: 'cancel' }));
      if (interruptTimerRef.current !== null) {
        window.clearTimeout(interruptTimerRef.current);
      }
      interruptTimerRef.current = window.setTimeout(() => {
        interruptTimerRef.current = null;
        if (
          queuedMessagesRef.current[0]?.id === id &&
          wsRef.current?.readyState === WebSocket.OPEN
        ) {
          const [next, ...rest] = queuedMessagesRef.current;
          updateQueue(session.id, rest, false);
          setInterrupting(false);
          wsRef.current.send(JSON.stringify({ type: 'prompt', text: next.text }));
        } else {
          setInterrupting(false);
        }
      }, 3000);
      return;
    }

    const rest = reordered.slice(1);
    updateQueue(session.id, rest, false);
    void sendText(target.text, target.rawPrompt, target.attachments);
  }

  function sendPromptImmediate() {
    const rawPrompt = prompt;
    if (tryHandleBtwCommand(rawPrompt)) return;
    if (tryHandleBrowserCommand(rawPrompt)) return;
    const prevAttachments = attachments;
    const text = formatPromptWithAttachments(rawPrompt, prevAttachments);
    if (!text || resuming) return;

    if (isBusy && connState === 'open') {
      const nextItem: QueuedMessage = {
        id: `q-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
        text,
        rawPrompt,
        attachments: prevAttachments,
      };
      const updated = [nextItem, ...queuedMessagesRef.current];
      updateQueue(session.id, updated, false);
      setPrompt('');
      setAttachments([]);
      runQueuedImmediately(nextItem.id);
      return;
    }

    void sendText(text, rawPrompt, prevAttachments);
  }

  function editQueuedMessage(id: string) {
    const target = queuedMessagesRef.current.find((q) => q.id === id);
    if (!target) return;
    const rest = queuedMessagesRef.current.filter((q) => q.id !== id);
    updateQueue(session.id, rest, rest.length === 0 ? false : queuePausedRef.current);
    if (rest.length === 0) {
      setInterrupting(false);
    }
    setPrompt(target.rawPrompt);
    setAttachments(target.attachments);
  }

  function removeQueuedMessage(id: string) {
    const rest = queuedMessagesRef.current.filter((q) => q.id !== id);
    updateQueue(session.id, rest, rest.length === 0 ? false : queuePausedRef.current);
    if (rest.length === 0) {
      setInterrupting(false);
    }
  }

  function clearQueuedMessages() {
    updateQueue(session.id, [], false);
    setInterrupting(false);
  }

  function handlePermission(itemKey: string, rawId: unknown, optionId: string, label: string) {
    if (wsRef.current?.readyState !== WebSocket.OPEN) return;
    wsRef.current.send(
      JSON.stringify({ type: 'permission_response', raw_id: rawId, option_id: optionId }),
    );
    const rejected = !optionId || /deny|reject|cancel/i.test(label);
    setItems((prev) => {
      const target = prev.find((it) => it.kind === 'permission' && it.key === itemKey);
      const targetTitle = target?.kind === 'permission' ? target.title : '';
      return prev.map((it) => {
        if (it.kind === 'permission' && it.key === itemKey) return { ...it, resolved: label };
        if (rejected && targetTitle && it.kind === 'tool' && it.title === targetTitle && it.status === 'in_progress') {
          return { ...it, status: 'failed' };
        }
        return it;
      });
    });
    onApprovalResolvedRef.current?.();
  }

  function handleCancel() {
    if (wsRef.current?.readyState !== WebSocket.OPEN) return;
    manualStopRef.current = true;
    setInterrupting(false);
    if (interruptTimerRef.current !== null) {
      window.clearTimeout(interruptTimerRef.current);
      interruptTimerRef.current = null;
    }
    wsRef.current.send(JSON.stringify({ type: 'cancel' }));
  }

  const currentProviderId = detectProviderIdFromCommand(session.agent_command);
  const effectiveAcpModels = currentProviderId === 'agy' && models.length > 0 ? models : acpModels;
  const effectiveCodexModels = currentProviderId === 'codex' && models.length > 0 ? models : codexModels;
  const effectiveProviderModels = useMemo(() => {
    if (
      models.length > 0 &&
      currentProviderId !== 'agy' &&
      currentProviderId !== 'codex' &&
      currentProviderId !== 'terminal'
    ) {
      const existing = providerModels[currentProviderId] ?? [];
      if (existing.length === 0) {
        return { ...providerModels, [currentProviderId]: models };
      }
      const seen = new Set(existing.map((m) => m.id));
      const extras = models.filter((m) => !seen.has(m.id));
      return extras.length > 0
        ? { ...providerModels, [currentProviderId]: [...existing, ...extras] }
        : providerModels;
    }
    return providerModels;
  }, [providerModels, currentProviderId, models]);

  const pickerModels = useMemo(
    () =>
      buildLaunchModels(
        effectiveAcpModels,
        providers,
        effectiveCodexModels,
        effectiveProviderModels,
        { includeTerminal: false },
      ),
    [effectiveAcpModels, providers, effectiveCodexModels, effectiveProviderModels],
  );

  const selectedPickerModel = useMemo(() => {
    if (currentModel) {
      const byCurrentProvider = pickerModels.find(
        (m) =>
          m.providerId === currentProviderId &&
          (m.rawModelId === currentModel || m.id === currentModel),
      );
      if (byCurrentProvider) return byCurrentProvider;
      const byAny = pickerModels.find(
        (m) => m.id === currentModel || m.rawModelId === currentModel,
      );
      if (byAny) return byAny;
    }
    return (
      pickerModels.find((m) => m.providerId === currentProviderId && m.installed !== false) ??
      pickerModels.find((m) => m.installed !== false) ??
      pickerModels[0]
    );
  }, [pickerModels, currentModel, currentProviderId]);

  async function handleModelChange(pickerModelId: string) {
    const target = pickerModels.find((m) => m.id === pickerModelId);
    if (!target || target.installed === false) return;

    const targetProviderId = target.providerId || 'agy';
    const rawModelId = target.isModel ? (target.rawModelId ?? target.id) : '';

    if (targetProviderId === currentProviderId) {
      if (rawModelId) {
        setCurrentModel(rawModelId);
        onModelChange?.(target.id);
        onSessionUpdated?.({ ...session, model_id: rawModelId });
        if (wsRef.current?.readyState === WebSocket.OPEN) {
          wsRef.current.send(JSON.stringify({ type: 'set_model', model_id: rawModelId }));
        } else {
          void api
            .updateSessionModel(session.id, rawModelId)
            .then((updated) => onSessionUpdated?.(updated))
            .catch(() => {});
        }
      }
      return;
    }

    if (switchingProvider || resuming) return;
    const nextCommand = resolveLaunchCommand(target, permissionMode !== 'full-access');
    const fromMark = selectedPickerModel?.mark ?? '';
    const fromLabel = formatModelHandoffLabel(
      selectedPickerModel?.name || currentModel || currentProviderId,
    );
    const toMark = target.mark ?? '';
    const toLabel = formatModelHandoffLabel(target.name);

    switchingProviderRef.current = true;
    setSwitchingProvider(true);
    setResuming(true);
    setAgentStatus('initializing');
    setInterrupting(false);
    if (wsRef.current) {
      try {
        wsRef.current.close();
      } catch {
        // ignore close errors
      }
      wsRef.current = null;
    }
    try {
      const updated = await api.resumeSession(
        session.id,
        undefined,
        permissionMode,
        rawModelId || undefined,
        targetProviderId === 'agy' ? currentMode || undefined : undefined,
        {
          agentCommand: nextCommand,
          fromMark,
          fromLabel,
          toMark,
          toLabel,
        },
      );
      setModels([]);
      setModes([]);
      setCurrentModel(rawModelId);
      setCurrentMode('');
      onModelChange?.(target.id);
      onSessionUpdated?.(updated);
      forceConnectRef.current = true;
      setResumeTick((t) => t + 1);
      onRefreshModels?.();
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Failed to switch AI provider';
      const seq = ++seqRef.current;
      setItems((prev) => [...prev, { kind: 'error', key: `switch-err-${seq}`, text: msg }]);
      setAgentStatus(session.status);
    } finally {
      switchingProviderRef.current = false;
      setSwitchingProvider(false);
      setResuming(false);
    }
  }

  function handleModeChange(modeId: string) {
    setCurrentMode(modeId);
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: 'set_mode', mode_id: modeId }));
    }
  }

  function handlePermissionModeChange(mode: PermissionMode) {
    setPermissionMode(mode);
    onPermissionModeChange?.(mode);
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: 'set_permission_mode', permission_mode: mode }));
    }
  }

  const isBusy = agentStatus === 'thinking' || agentStatus === 'initializing';
  const isWorking = isBusy && connState === 'open';
  const lastUserKey = (() => {
    for (let i = items.length - 1; i >= 0; i--) {
      if (items[i].kind === 'user') return items[i].key;
    }
    return null;
  })();

  const lastUserText = (() => {
    for (let i = items.length - 1; i >= 0; i--) {
      const it = items[i];
      if (it.kind === 'user') return it.text;
    }
    return '';
  })();

  useEffect(() => {
    onWorkingChangeRef.current?.(isWorking);
  }, [isWorking, session.id]);

  useEffect(() => {
    if (!isWorking || agentStatus !== 'thinking') return;
    if (turnStartRef.current === null) turnStartRef.current = Date.now();
    const update = () => {
      if (turnStartRef.current !== null) {
        setElapsedSec(Math.max(0, Math.floor((Date.now() - turnStartRef.current) / 1000)));
      }
    };
    update();
    const id = window.setInterval(update, 1000);
    return () => window.clearInterval(id);
  }, [isWorking, agentStatus]);

  const pendingApprovalTitles = new Set(
    items
      .filter((it): it is Extract<ChatItem, { kind: 'permission' }> => it.kind === 'permission' && !it.resolved)
      .map((it) => it.title),
  );
  useEffect(() => {
    if (!lightboxImage) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setLightboxImage(null);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [lightboxImage]);

  const blocks = groupActivity(items);
  const hiddenBlockCount = Math.max(0, blocks.length - visibleBlocks);
  const renderedBlocks = hiddenBlockCount > 0 ? blocks.slice(hiddenBlockCount) : blocks;
  const turns = extractTurns(items);
  const lastBlock = blocks[blocks.length - 1];

  useEffect(() => {
    if (!jumpToTurn) return;
    const target = turns[jumpToTurn.turn - 1];
    if (!target) return;
    turnRefs.current.get(target.key)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    setActiveTurnKey(target.key);
    setHighlightedTurnKey(target.key);
    const timer = window.setTimeout(() => {
      setHighlightedTurnKey((prev) => (prev === target.key ? null : prev));
    }, 1200);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jumpToTurn?.nonce]);

  function updateActiveTurn() {
    const container = scrollRef.current;
    if (!container || turns.length === 0) return;
    const top = container.getBoundingClientRect().top + 80;
    let current = turns[0].key;
    for (const t of turns) {
      const el = turnRefs.current.get(t.key);
      if (el && el.getBoundingClientRect().top <= top) {
        current = t.key;
      }
    }
    setActiveTurnKey(current);
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div ref={railWrapRef} className="relative min-h-0 flex-1">
        {turns.length > 0 && (
          <>
            <nav
              aria-label="Conversation outline"
              onMouseLeave={() => setHoveredTurn(null)}
              onScroll={() => setHoveredTurn(null)}
              className="absolute left-2.5 top-1/2 z-20 hidden max-h-[70%] -translate-y-1/2 flex-col gap-0.5 overflow-y-auto py-2 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden md:flex"
            >
              {turns.map((turn, idx) => {
                const hoveredIdx = hoveredTurn?.idx ?? null;
                const isActive = turn.key === (activeTurnKey ?? lastUserKey);
                const dist = hoveredIdx !== null ? Math.abs(idx - hoveredIdx) : 99;
                const barClass =
                  dist === 0
                    ? 'w-4 bg-foreground'
                    : dist === 1
                      ? 'w-3 bg-muted-foreground/75'
                      : dist === 2
                        ? 'w-2.5 bg-muted-foreground/55'
                        : isActive
                          ? 'w-2.5 bg-foreground/80'
                          : 'w-2 bg-muted-foreground/40';
                return (
                  <button
                    key={turn.key}
                    type="button"
                    aria-label={`Jump to prompt: ${turn.prompt.slice(0, 60)}`}
                    onMouseEnter={(e) => {
                      const wrapTop = railWrapRef.current?.getBoundingClientRect().top ?? 0;
                      const rect = e.currentTarget.getBoundingClientRect();
                      setHoveredTurn({ idx, top: rect.top - wrapTop + rect.height / 2 });
                    }}
                    onClick={() => {
                      turnRefs.current.get(turn.key)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
                      setActiveTurnKey(turn.key);
                    }}
                    className="flex h-2.5 w-6 shrink-0 cursor-pointer items-center"
                  >
                    <span className={cn('h-[2px] rounded-full transition-all duration-150', barClass)} />
                  </button>
                );
              })}
            </nav>
            {hoveredTurn && turns[hoveredTurn.idx] && (
              <div
                style={{ top: hoveredTurn.top }}
                className="pointer-events-none absolute left-10 z-30 hidden w-[280px] -translate-y-1/2 rounded-xl border border-border bg-popover p-3 text-left shadow-xl md:block"
              >
                <div className="line-clamp-1 text-[12.5px] font-semibold text-foreground">
                  {turns[hoveredTurn.idx].prompt || 'Image attachment'}
                </div>
                {turns[hoveredTurn.idx].reply && (
                  <p className="mt-1 line-clamp-3 text-[11.5px] leading-snug text-muted-foreground">
                    {turns[hoveredTurn.idx].reply}
                  </p>
                )}
              </div>
            )}
          </>
        )}
        <div
          ref={scrollRef}
          onScroll={updateActiveTurn}
          className="h-full overflow-y-auto px-4 py-6"
        >
        <div className="mx-auto flex max-w-[768px] flex-col gap-5">
          {items.length === 0 && (
            <p className="py-16 text-center text-[13px] text-muted-foreground">
              {agentStatus === 'initializing'
                ? `Starting ${selectedPickerModel?.group || 'AI'} session…`
                : connState === 'open'
                  ? 'Connected. Send a message to start.'
                  : `Session ended (${session.status}).`}
            </p>
          )}

          {hiddenBlockCount > 0 && (
            <button
              type="button"
              onClick={() => setVisibleBlocks((n) => n + 80)}
              className="mx-auto rounded-full border border-border bg-card px-3 py-1 text-[11.5px] font-medium text-muted-foreground transition hover:border-foreground/30 hover:text-foreground"
            >
              Load earlier messages ({hiddenBlockCount} hidden)
            </button>
          )}

          {renderedBlocks.map((block) => {
            if (block.kind === 'activity') {
              const isLive =
                isWorking &&
                connState === 'open' &&
                block.seconds === null &&
                block.key === lastBlock?.key;
              return (
                <ActivityGroup
                  key={block.key}
                  seconds={block.seconds}
                  items={block.items}
                  isLive={isLive}
                  elapsedSec={elapsedSec}
                  isBusy={isBusy && connState === 'open'}
                  pendingApprovalTitles={pendingApprovalTitles}
                />
              );
            }
            const item = block;
            if (item.kind === 'user') {
              const { text: userText, images: userImages } = parseUserMessage(item.text);
              const quotedUser = userText ? parseQuotedUserMessage(userText) : null;
              const showLiveWorktime =
                isWorking &&
                agentStatus === 'thinking' &&
                item.key === lastUserKey &&
                !(lastBlock?.kind === 'activity' && lastBlock.seconds === null);
              return (
                <div
                  key={item.key}
                  data-block-key={item.key}
                  ref={(el) => {
                    if (el) turnRefs.current.set(item.key, el);
                    else turnRefs.current.delete(item.key);
                  }}
                  className={cn(
                    'flex scroll-mt-4 flex-col gap-3 rounded-lg transition-shadow duration-300',
                    highlightedTurnKey === item.key && 'ring-1 ring-primary/50 bg-primary/5',
                  )}
                >
                  <div className="group flex flex-col items-end gap-1.5">
                    {userImages.length > 0 && (
                      <div className="flex max-w-[85%] flex-wrap justify-end gap-2">
                        {userImages.map((img, i) => (
                          <button
                            key={`${img.url}-${i}`}
                            type="button"
                            onClick={() => {
                              setLightboxZoomed(false);
                              setLightboxImage(img);
                            }}
                            title={`Zoom ${img.name}`}
                            className="cursor-zoom-in overflow-hidden rounded-xl border border-border bg-secondary/40 transition-opacity hover:opacity-90"
                          >
                            <img
                              src={img.url}
                              alt={img.name}
                              loading="lazy"
                              className="max-h-56 max-w-xs object-cover"
                            />
                          </button>
                        ))}
                      </div>
                    )}
                    {userText && (
                      <div
                        data-chat-selectable="user"
                        className="min-w-0 max-w-[85%] wrap-anywhere rounded-2xl rounded-br-md border border-border bg-secondary px-4 py-2.5 text-sm leading-relaxed"
                      >
                        {quotedUser ? (
                          <>
                            <button
                              type="button"
                              onClick={() => jumpToQuotedText(quotedUser.quote, item.key)}
                              title="Jump to quoted text"
                              className="mb-2 block w-full cursor-pointer rounded-r-md border-l-2 border-info/70 bg-background/55 px-2.5 py-1.5 text-left text-xs text-muted-foreground transition hover:border-info hover:bg-background/85 hover:text-foreground"
                            >
                              <div className="mb-0.5 flex items-center gap-1 text-[10px] font-medium uppercase tracking-wide text-info/90">
                                <Quote className="size-2.5" />
                                <span>Quoted</span>
                              </div>
                              <p className="max-h-32 overflow-y-auto whitespace-pre-wrap leading-snug">
                                {quotedUser.quote}
                              </p>
                            </button>
                            <div className="whitespace-pre-wrap">
                              {renderUserTextWithImageRefs(quotedUser.body, userImages, (img) => {
                                setLightboxZoomed(false);
                                setLightboxImage(img);
                              })}
                            </div>
                          </>
                        ) : (
                          userImages.length > 0 ? (
                            <div className="whitespace-pre-wrap">
                              {renderUserTextWithImageRefs(userText, userImages, (img) => {
                                setLightboxZoomed(false);
                                setLightboxImage(img);
                              })}
                            </div>
                          ) : (
                            <MentionText text={userText} models={pickerModels} />
                          )
                        )}
                      </div>
                    )}
                    <CopyButton text={userText || item.text} />
                  </div>
                  {showLiveWorktime && (
                    <div className="flex items-center gap-2 border-b border-border/70 pb-2 text-xs text-muted-foreground">
                      <Loader2 className="size-3 animate-spin" />
                      <span>Working for {formatDuration(elapsedSec)}</span>
                    </div>
                  )}
                </div>
              );
            }
            if (item.kind === 'assistant') {
              const isLastAssistant =
                !isBusy && lastBlock?.kind === 'assistant' && lastBlock.key === item.key;
              const { cleanText, tasks: spawnTasks } = parseSpawnProposals(item.text, subRepos);
              const questions = isLastAssistant && spawnTasks.length === 0 ? parseQuestions(cleanText) : [];
              return (
                <div key={item.key} data-block-key={item.key} className="group flex flex-col gap-1">
                  {cleanText && (
                    <div data-chat-selectable="assistant">
                      <MarkdownMessage
                        text={cleanText}
                        basePaths={[session.worktree_path, workspacePath ?? ''].filter(Boolean)}
                        onOpenFile={onOpenFile}
                      />
                    </div>
                  )}
                  {spawnTasks.length > 0 && onSpawnProposedSubagents && (() => {
                    const proposalKey = hashSpawnProposal(spawnTasks);
                    return (
                      <SpawnProposalCard
                        key={`${session.id}-${item.key}-spawn`}
                        tasks={spawnTasks}
                        existingSubagents={subagents}
                        onOpenSubagent={onOpenSubagent}
                        initialState={spawnStates[proposalKey]}
                        onStateChange={(state) => {
                          setSpawnStates((prev) => ({ ...prev, [proposalKey]: state }));
                          void api
                            .setSpawnProposalState(session.id, proposalKey, state)
                            .catch(() => {});
                        }}
                        onApprove={onSpawnProposedSubagents}
                      />
                    );
                  })()}
                  {questions.length > 0 && (
                    <QuestionCard
                      key={`${item.key}-q`}
                      questions={questions}
                      disabled={resuming}
                      onSubmit={(answer) => void sendText(answer)}
                    />
                  )}
                  <div className="flex items-center gap-0.5">
                    <CopyButton text={item.text} />
                    {voiceOutput.supported && cleanText && (
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title={voiceOutput.speakingId === item.key ? 'Stop reading' : 'Read aloud'}
                        aria-label={voiceOutput.speakingId === item.key ? 'Stop reading' : 'Read aloud'}
                        className={cn(
                          voiceOutput.speakingId === item.key
                            ? 'text-primary opacity-100'
                            : 'opacity-0 group-hover:opacity-100',
                        )}
                        onClick={() => voiceOutput.speak(item.key, cleanText)}
                      >
                        {voiceOutput.speakingId === item.key ? (
                          <Square className="size-3 fill-current" />
                        ) : (
                          <Volume2 className="size-3" />
                        )}
                      </Button>
                    )}
                  </div>
                </div>
              );
            }
            if (item.kind === 'permission') {
              return (
                <div key={item.key} className="rounded-lg border border-warning/30 bg-warning/5 p-3.5 text-xs">
                  <div className="flex items-center gap-2 font-medium text-warning">
                    <ShieldAlert className="size-4" />
                    Approval required
                  </div>
                  <p className="mt-1.5 font-mono text-[11.5px] text-foreground/90">{item.title}</p>
                  {item.resolved ? (
                    <p className="mt-2 text-[11px] text-muted-foreground">Selected: {item.resolved}</p>
                  ) : (
                    <div className="mt-3 flex flex-wrap gap-1.5">
                      {item.options.map((opt) => (
                        <Button
                          key={opt.optionId}
                          size="sm"
                          variant={opt.kind?.includes('reject') ? 'outline' : 'default'}
                          onClick={() => handlePermission(item.key, item.rawId, opt.optionId, opt.name)}
                        >
                          {opt.name}
                        </Button>
                      ))}
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => handlePermission(item.key, item.rawId, '', 'Cancelled')}
                      >
                        Cancel
                      </Button>
                    </div>
                  )}
                </div>
              );
            }
            if (item.kind === 'handoff') {
              return (
                <div
                  key={item.key}
                  className="flex flex-wrap items-center gap-2 py-1 text-xs text-muted-foreground"
                >
                  <ArrowLeftRight className="size-3.5 shrink-0 text-muted-foreground/80" />
                  <span>Context handoff</span>
                  <span className="inline-flex items-center gap-1.5 font-medium text-foreground/85">
                    <ProviderMark mark={item.fromMark || undefined} className="size-3.5" />
                    <span>{item.fromLabel}</span>
                  </span>
                  <span aria-hidden="true" className="text-muted-foreground/70">
                    →
                  </span>
                  <span className="inline-flex items-center gap-1.5 font-medium text-foreground/85">
                    <ProviderMark mark={item.toMark || undefined} className="size-3.5" />
                    <span>{item.toLabel}</span>
                  </span>
                </div>
              );
            }
            if (item.kind === 'error') {
              return (
                <div
                  key={item.key}
                  className="flex items-start gap-2 rounded-lg border border-destructive/25 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                >
                  <CircleAlert className="mt-px size-3.5 shrink-0" />
                  <span className="min-w-0 flex-1 whitespace-pre-wrap">{item.text}</span>
                  {lastUserText && !isBusy && (
                    <button
                      type="button"
                      onClick={() => submitDirectPrompt(lastUserText)}
                      className="inline-flex shrink-0 items-center gap-1 rounded border border-destructive/30 px-1.5 py-0.5 font-medium hover:bg-destructive/15"
                    >
                      <RotateCcw className="size-3" /> Retry
                    </button>
                  )}
                </div>
              );
            }
            return null;
          })}

          {agentStatus === 'thinking' && !lastUserKey && (
            <div className="flex items-center gap-2 border-b border-border/70 pb-2 text-xs text-muted-foreground">
              <Loader2 className="size-3.5 animate-spin" />
              <span>Working for {formatDuration(elapsedSec)}</span>
            </div>
          )}

          <div ref={bottomRef} />
        </div>
        </div>
        <ChatSelectionComment
          containerRef={scrollRef}
          sessionId={session.id}
          isBusy={isBusy && connState === 'open'}
          disabled={resuming || connState === 'connecting'}
          onSend={(text) => submitDirectPrompt(text, 'default')}
          onSendImmediate={(text) => submitDirectPrompt(text, 'immediate')}
          onAskBtw={(text) => submitDirectPrompt(text, 'btw')}
          onQuoteToComposer={handleQuoteToComposer}
        />
      </div>

      <div className="px-4 pb-3">
        <div className="mx-auto max-w-[768px]">
          {queuedMessages.length > 0 && (
            <div className="mb-2 overflow-hidden rounded-xl border border-info/25 bg-card/95 shadow-xs">
              <div className="flex items-center justify-between gap-2 border-b border-border/70 bg-info/8 px-3 py-1.5 text-[11px]">
                <span className="inline-flex min-w-0 items-center gap-1.5 font-medium text-foreground">
                  {interrupting ? (
                    <>
                      <Loader2 className="size-3 shrink-0 animate-spin text-warning" />
                      <span className="truncate text-warning">
                        Interrupting current task to run immediately…
                      </span>
                    </>
                  ) : queuePaused ? (
                    <>
                      <Clock className="size-3 shrink-0 text-muted-foreground" />
                      <span className="truncate text-muted-foreground">
                        Waiting queue paused ({queuedMessages.length})
                      </span>
                    </>
                  ) : (
                    <>
                      <Clock className="size-3 shrink-0 animate-pulse text-info" />
                      <span className="truncate text-info">
                        Waiting for current process ({queuedMessages.length})
                      </span>
                    </>
                  )}
                </span>
                <div className="flex shrink-0 items-center gap-1.5">
                  {queuePaused && !isBusy && (
                    <Button
                      variant="outline"
                      size="xs"
                      onClick={() => runQueuedImmediately(queuedMessages[0].id)}
                      className="h-5 px-2 text-[10.5px]"
                    >
                      <Play className="size-2.5 fill-current" />
                      Run next
                    </Button>
                  )}
                  {queuedMessages.length > 1 && (
                    <button
                      type="button"
                      onClick={clearQueuedMessages}
                      className="cursor-pointer text-[10.5px] text-muted-foreground hover:text-destructive"
                    >
                      Clear all
                    </button>
                  )}
                </div>
              </div>
              <ul className="max-h-36 divide-y divide-border/50 overflow-y-auto">
                {queuedMessages.map((q, idx) => (
                  <li key={q.id} className="flex items-center gap-2 px-3 py-2 text-xs">
                    <span className="shrink-0 rounded bg-info/12 px-1.5 py-px font-mono text-[10px] font-medium text-info">
                      #{idx + 1}
                    </span>
                    <div className="min-w-0 flex-1">
                      <p className="line-clamp-2 whitespace-pre-wrap text-foreground">
                        {q.rawPrompt || (q.attachments.length > 0 ? `${q.attachments.length} image attachment(s)` : q.text)}
                      </p>
                      {q.rawPrompt && q.attachments.length > 0 && (
                        <span className="text-[10.5px] text-muted-foreground">
                          +{q.attachments.length} {q.attachments.length === 1 ? 'image' : 'images'}
                        </span>
                      )}
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <Button
                        variant="outline"
                        size="xs"
                        disabled={interrupting}
                        onClick={() => runQueuedImmediately(q.id)}
                        title={
                          isBusy
                            ? 'Interrupt current task and run this immediately'
                            : 'Send this message now'
                        }
                        className="h-6 px-2 text-[11px]"
                      >
                        <Zap className="size-3 text-warning" />
                        {isBusy ? 'Immediately' : 'Send now'}
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title="Edit in input"
                        onClick={() => editQueuedMessage(q.id)}
                      >
                        <Pencil className="size-3" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title="Remove from waiting queue"
                        onClick={() => removeQueuedMessage(q.id)}
                        className="hover:text-destructive"
                      >
                        <X className="size-3" />
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {btwOpen && (
            <BtwSidechat
              messages={btwMessages}
              loading={btwLoading}
              workspacePath={workspacePath}
              onAsk={(q) => void askBtw(q)}
              onStop={() => {
                btwAbortRef.current?.abort();
                setBtwLoading(false);
              }}
              onClear={() => setBtwMessages([])}
              onClose={() => {
                btwAbortRef.current?.abort();
                setBtwLoading(false);
                setBtwOpen(false);
                setBtwMessages([]);
              }}
              onOpenFile={onOpenFile}
            />
          )}
          <Composer
            value={prompt}
            onChange={setPrompt}
            onSubmit={() => void sendPrompt()}
            onSubmitImmediate={sendPromptImmediate}
            sessionId={session.id}
            skills={skills}
            models={pickerModels}
            subagents={subagents}
            delegatesSubagent={Boolean(onSpawnProposedSubagents)}
            onOpenSkills={onOpenSkills}
            attachments={attachments}
            onAttachmentsChange={setAttachments}
            voiceEnabled={voiceEnabled}
            voiceLanguage={voiceLanguage}
            focusNonce={composerFocusNonce}
            disabled={resuming || connState === 'connecting'}
            submitting={resuming}
            canSubmit={prompt.trim() !== '' || attachments.length > 0}
            busy={isBusy && connState === 'open'}
            onStop={handleCancel}
            placeholder={
              isBusy && connState === 'open'
                ? 'Type next message (queued while waiting, or Ctrl/⌘+Enter to run immediately)…'
                : connState === 'open'
                  ? 'Send a follow-up…'
                  : 'Send a follow-up to continue this thread…'
            }
            toolbar={
              pickerModels.length > 0 ? (
                <ModelPickerPopover
                  models={pickerModels}
                  selectedModelId={selectedPickerModel?.id ?? ''}
                  onSelectModel={(id) => void handleModelChange(id)}
                  rightLabel="Mode"
                  rightOptions={currentProviderId === 'agy' ? modes : []}
                  selectedRightId={currentMode}
                  onSelectRight={handleModeChange}
                  permissionMode={permissionMode}
                  onPermissionModeChange={handlePermissionModeChange}
                  onOpenProviderSetup={onOpenProviderSetup}
                  disabled={switchingProvider || resuming}
                />
              ) : undefined
            }
            toolbarRight={
              <div className="flex flex-wrap items-center gap-1">
                <Button
                  variant="ghost"
                  size="xs"
                  title="Toggle ephemeral /btw sidechat"
                  aria-pressed={btwOpen}
                  onClick={() => setBtwOpen((v) => !v)}
                  className={cn(
                    'font-mono text-[11px]',
                    btwOpen ? 'bg-info/15 text-info' : 'text-muted-foreground hover:text-foreground',
                  )}
                >
                  <MessageSquareDashed className="size-3.5" />
                  /btw
                </Button>
                <PermissionPickerPopover
                  value={permissionMode}
                  onChange={handlePermissionModeChange}
                />
              </div>
            }
          />
          <div className="mt-1.5 flex items-center justify-between gap-3 px-1 text-[11px] text-muted-foreground">
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <span
                className={cn(
                  'size-1.5 shrink-0 rounded-full',
                  interrupting
                    ? 'animate-pulse bg-warning'
                    : isBusy
                      ? 'animate-pulse bg-info'
                      : connState === 'open'
                        ? 'bg-success'
                        : 'bg-muted-foreground/50',
                )}
              />
              <span className={cn('capitalize', isBusy && 'font-medium text-info', interrupting && 'text-warning')}>
                {interrupting ? 'Interrupting…' : agentStatus}
              </span>
              {queuedMessages.length > 0 && (
                <>
                  <span className="text-muted-foreground/50">·</span>
                  <span className="text-info">{queuedMessages.length} waiting</span>
                </>
              )}
              <span className="text-muted-foreground/50">·</span>
              <span className="truncate font-mono">{session.agent_command}</span>
            </span>
            <span className="hidden shrink-0 sm:inline">
              {isBusy && connState === 'open'
                ? 'Enter to queue · Ctrl/⌘+Enter immediately'
                : 'Enter to send · Shift+Enter for newline'}
            </span>
          </div>
        </div>
      </div>
      {lightboxImage && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={lightboxImage.name}
          onClick={() => setLightboxImage(null)}
          className="fixed inset-0 z-50 flex flex-col bg-black/85 backdrop-blur-xs"
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="flex h-12 shrink-0 items-center justify-between gap-3 px-4 text-xs text-white/85"
          >
            <span className="truncate font-mono">{lightboxImage.name}</span>
            <div className="flex items-center gap-1">
              <button
                type="button"
                onClick={() => setLightboxZoomed((v) => !v)}
                title={lightboxZoomed ? 'Fit to screen' : 'Zoom in'}
                className="flex size-8 cursor-pointer items-center justify-center rounded-md text-white/80 transition-colors hover:bg-white/10 hover:text-white"
              >
                {lightboxZoomed ? <ZoomOut className="size-4" /> : <ZoomIn className="size-4" />}
              </button>
              <button
                type="button"
                onClick={() => setLightboxImage(null)}
                title="Close (Esc)"
                className="flex size-8 cursor-pointer items-center justify-center rounded-md text-white/80 transition-colors hover:bg-white/10 hover:text-white"
              >
                <X className="size-4" />
              </button>
            </div>
          </div>
          <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto p-4">
            <img
              src={lightboxImage.url}
              alt={lightboxImage.name}
              onClick={(e) => {
                e.stopPropagation();
                setLightboxZoomed((v) => !v);
              }}
              className={cn(
                'rounded-lg shadow-2xl transition-transform',
                lightboxZoomed
                  ? 'max-w-none cursor-zoom-out'
                  : 'max-h-[85vh] max-w-[92vw] cursor-zoom-in object-contain',
              )}
            />
          </div>
        </div>
      )}
    </div>
  );
}

type ThoughtItem = Extract<ChatItem, { kind: 'thought' }>;
type ToolItem = Extract<ChatItem, { kind: 'tool' }>;
type WorktimeItem = Extract<ChatItem, { kind: 'worktime' }>;
type PermissionItem = Extract<ChatItem, { kind: 'permission' }>;
type ActivityEntry = ThoughtItem | ToolItem | PermissionItem;
type Block =
  | Exclude<ChatItem, ThoughtItem | ToolItem | WorktimeItem>
  | { kind: 'activity'; key: string; seconds: number | null; items: ActivityEntry[] };

/** Collapses worktime, thoughts, tool calls, and resolved permissions into one compact collapsible activity group. */
function groupActivity(items: ChatItem[]): Block[] {
  const out: Block[] = [];
  for (const it of items) {
    if (it.kind === 'worktime') {
      out.push({ kind: 'activity', key: it.key, seconds: it.seconds, items: [] });
      continue;
    }
    const isResolvedPermission = it.kind === 'permission' && Boolean(it.resolved);
    if (it.kind === 'thought' || it.kind === 'tool' || isResolvedPermission) {
      const last = out[out.length - 1];
      if (last?.kind === 'activity') last.items.push(it);
      else out.push({ kind: 'activity', key: `activity-${it.key}`, seconds: null, items: [it] });
      continue;
    }
    out.push(it);
  }
  return out;
}

type ToolCategory = 'command' | 'read' | 'edit' | 'other';

function classifyTool(title: string): ToolCategory {
  const t = title.trim().toLowerCase();
  if (/^(read|view|open|inspect|get_file|read_file)\b/.test(t)) return 'read';
  if (/^(edit|write|create|patch|replace|delete|update|modify|edit_file|write_file)\b/.test(t)) return 'edit';
  if (/^(run|ran|bash|shell|exec|command|terminal|grep|find|ls|cat|git|go |npm |pnpm |yarn |node |python |curl )/.test(t)) {
    return 'command';
  }
  return 'other';
}

function summarizeActivity(items: ActivityEntry[]): string {
  let commands = 0;
  let edits = 0;
  let others = 0;
  let thoughts = 0;

  for (const it of items) {
    if (it.kind === 'thought') {
      thoughts++;
      continue;
    }
    if (it.kind === 'permission') {
      continue;
    }
    const cat = classifyTool(it.title);
    if (cat === 'command') commands++;
    else if (cat === 'edit') edits++;
    else others++;
  }

  const parts: string[] = [];
  if (commands > 0) parts.push(`Ran ${commands} ${commands === 1 ? 'command' : 'commands'}`);
  if (edits > 0) parts.push(`changed ${edits} ${edits === 1 ? 'file' : 'files'}`);
  if (others > 0) parts.push(`performed ${others} other ${others === 1 ? 'action' : 'actions'}`);

  if (parts.length === 0) {
    if (thoughts === 0) return 'No tool activity';
    return thoughts === 1 ? 'Thought for 1 step' : `Thought for ${thoughts} steps`;
  }
  if (parts.length === 1) return parts[0].charAt(0).toUpperCase() + parts[0].slice(1);
  if (parts.length === 2) return `${parts[0]} and ${parts[1]}`;
  return `${parts.slice(0, -1).join(', ')}, and ${parts[parts.length - 1]}`;
}

function ActivityRowIcon({ item, status, spinning }: { item: ActivityEntry; status?: string; spinning: boolean }) {
  if (status === 'failed') return <X className="size-3.5 shrink-0 text-destructive" />;
  if (status === 'waiting') return <ShieldAlert className="size-3.5 shrink-0 text-warning" />;
  if (spinning && (status === 'in_progress' || status === 'pending')) {
    return <Loader2 className="size-3.5 shrink-0 animate-spin text-info" />;
  }
  if (item.kind === 'thought') return <Brain className="size-3.5 shrink-0 text-muted-foreground/75" />;
  if (item.kind === 'permission') return <ShieldCheck className="size-3.5 shrink-0 text-muted-foreground/75" />;
  const cat = classifyTool(item.title);
  if (cat === 'command') return <Terminal className="size-3.5 shrink-0 text-muted-foreground/75" />;
  if (cat === 'read') return <Eye className="size-3.5 shrink-0 text-muted-foreground/75" />;
  if (cat === 'edit') return <FilePenLine className="size-3.5 shrink-0 text-muted-foreground/75" />;
  return <Wrench className="size-3.5 shrink-0 text-muted-foreground/75" />;
}

function ActivityGroup({
  seconds,
  items,
  isLive,
  elapsedSec,
  isBusy,
  pendingApprovalTitles,
}: {
  seconds: number | null;
  items: ActivityEntry[];
  isLive: boolean;
  elapsedSec: number;
  isBusy: boolean;
  pendingApprovalTitles: Set<string>;
}) {
  const [open, setOpen] = useState(isLive);

  useEffect(() => {
    if (isLive) setOpen(true);
    else if (seconds !== null) setOpen(false);
  }, [isLive, seconds]);

  const label = isLive
    ? `Working for ${formatDuration(elapsedSec)}`
    : seconds !== null
      ? `Worked for ${formatDuration(seconds)}`
      : summarizeActivity(items);
  const summary = summarizeActivity(items);
  const hasDetails = items.length > 0;

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center border-b border-border/70 pb-2">
        <button
          type="button"
          onClick={() => hasDetails && setOpen((v) => !v)}
          className={cn(
            'inline-flex items-center gap-1.5 rounded-md px-1.5 py-0.5 text-xs text-muted-foreground transition-colors',
            hasDetails && 'cursor-pointer hover:bg-accent/60 hover:text-foreground',
          )}
        >
          {isLive && <Loader2 className="size-3 animate-spin" />}
          <span>{label}</span>
          {hasDetails &&
            (open ? (
              <ChevronDown className="size-3.5 opacity-80" />
            ) : (
              <ChevronRight className="size-3.5 opacity-80" />
            ))}
        </button>
      </div>

      {open && hasDetails && (
        <div className="flex flex-col gap-1.5 pl-1">
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <Hammer className="size-3.5 shrink-0 opacity-75" />
            <span>{summary}</span>
          </div>
          <div className="max-h-[260px] space-y-1 overflow-y-auto pr-2">
            {items.map((it) => {
              if (it.kind === 'thought') {
                const oneLine = it.text.replace(/\s+/g, ' ').trim();
                return (
                  <details key={it.key} className="group/thought text-xs">
                    <summary className="flex cursor-pointer list-none items-center gap-2 rounded px-1 py-0.5 text-muted-foreground hover:bg-accent/40 hover:text-foreground">
                      <ActivityRowIcon item={it} spinning={false} />
                      <span className="min-w-0 flex-1 truncate">{oneLine || 'Thinking…'}</span>
                    </summary>
                    <div className="mt-1 ml-6 whitespace-pre-wrap border-l border-border pl-3 text-[11.5px] leading-relaxed text-muted-foreground">
                      {it.text}
                    </div>
                  </details>
                );
              }
              if (it.kind === 'permission') {
                return (
                  <Tooltip key={it.key} content={it.title}>
                    <div className="flex items-center gap-2 rounded px-1 py-0.5 text-xs text-muted-foreground">
                      <ActivityRowIcon item={it} spinning={false} />
                      <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground/65">
                        {it.title}
                      </span>
                      <span className="shrink-0 text-[10.5px] text-muted-foreground/75">
                        {it.resolved}
                      </span>
                    </div>
                  </Tooltip>
                );
              }

              const awaiting =
                (it.status === 'in_progress' || it.status === 'pending') &&
                pendingApprovalTitles.has(it.title);
              const displayStatus = awaiting
                ? 'waiting'
                : !isBusy && (it.status === 'in_progress' || it.status === 'pending')
                  ? 'completed'
                  : it.status;

              return (
                <Tooltip key={it.key} content={it.title}>
                  <div className="flex items-center gap-2 rounded px-1 py-0.5 text-xs text-muted-foreground">
                    <ActivityRowIcon item={it} status={displayStatus} spinning={isBusy} />
                    <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground/75">
                      {it.title}
                    </span>
                    {awaiting && (
                      <span className="shrink-0 text-[10.5px] font-medium text-warning">
                        Awaiting approval
                      </span>
                    )}
                  </div>
                </Tooltip>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <Button
      variant="ghost"
      size="icon-xs"
      title="Copy"
      className="opacity-0 group-hover:opacity-100"
      onClick={() => {
        void navigator.clipboard?.writeText(text).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1200);
        });
      }}
    >
      {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
    </Button>
  );
}
