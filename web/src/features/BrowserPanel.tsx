import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import {
  ArrowLeft,
  ArrowRight,
  ExternalLink,
  Globe,
  Info,
  Maximize2,
  Minimize2,
  Monitor,
  Radio,
  RotateCw,
  Smartphone,
  Square,
  Tablet,
  X,
} from 'lucide-react';
import { api } from '../api';
import { Button } from '../components/ui/button';
import { cn } from '../lib/utils';

export type ViewportMode = 'desktop' | 'tablet' | 'mobile';
type BrowserMode = 'preview' | 'live';

export type BrowserCommand =
  | { id: number; action: 'navigate'; url: string }
  | { id: number; action: 'reload' | 'back' | 'forward' }
  | { id: number; action: 'viewport'; viewport: ViewportMode };

type CursorAction = 'move' | 'click' | 'fill' | 'scroll';

interface AgentCursorState {
  x: number;
  y: number;
  vw: number;
  vh: number;
  action: CursorAction;
  label?: string;
  clickKey: number;
  visible: boolean;
}

const STORAGE_KEY = 'litecode:browser';
const DEFAULT_PRESETS = [
  'http://localhost:3000',
  'http://localhost:5173',
  'http://localhost:4321',
  'http://localhost:8000',
  'http://localhost:8080',
];
const MAX_RECENTS = 6;

const VIEWPORT_WIDTH: Record<ViewportMode, string | null> = {
  desktop: null,
  tablet: '768px',
  mobile: '390px',
};

interface StoredBrowserState {
  lastUrl?: string;
  recents?: string[];
}

function loadBrowserState(): StoredBrowserState {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as StoredBrowserState;
    return {
      lastUrl: typeof parsed.lastUrl === 'string' ? parsed.lastUrl : '',
      recents: Array.isArray(parsed.recents)
        ? parsed.recents.filter((u): u is string => typeof u === 'string').slice(0, MAX_RECENTS)
        : [],
    };
  } catch {
    return {};
  }
}

function saveBrowserState(state: StoredBrowserState) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(state));
  } catch {
    // ignore storage errors
  }
}

export function normalizeBrowserUrl(raw: string): string {
  const input = raw.trim();
  if (!input) return '';

  let candidate: string;
  if (/^[a-zA-Z][a-zA-Z\d+\-.]*:\/\//.test(input)) {
    candidate = input;
  } else if (/^\d{2,5}(\/.*)?$/.test(input)) {
    candidate = `http://localhost:${input}`;
  } else if (/^:\d{2,5}(\/.*)?$/.test(input)) {
    candidate = `http://localhost${input}`;
  } else if (/^(localhost|127\.0\.0\.1|\[::1\]|0\.0\.0\.0)(:\d+)?(\/.*)?$/i.test(input)) {
    candidate = `http://${input}`;
  } else {
    candidate = `https://${input}`;
  }

  try {
    const parsed = new URL(candidate);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return '';
    }
    return parsed.toString();
  } catch {
    return '';
  }
}

function isLocalUrl(url: string): boolean {
  try {
    const { hostname } = new URL(url);
    return hostname === 'localhost' || hostname === '127.0.0.1' || hostname === '[::1]' || hostname === '0.0.0.0';
  } catch {
    return false;
  }
}

interface BrowserPanelProps {
  expanded?: boolean;
  command?: BrowserCommand | null;
  onToggleExpand?: () => void;
  onClose: () => void;
}

export function BrowserPanel({ expanded = false, command, onToggleExpand, onClose }: BrowserPanelProps) {
  const initial = useRef<StoredBrowserState | null>(null);
  if (initial.current === null) {
    initial.current = loadBrowserState();
  }

  const startUrl = initial.current.lastUrl ? normalizeBrowserUrl(initial.current.lastUrl) : '';
  const [history, setHistory] = useState<string[]>(() => (startUrl ? [startUrl] : []));
  const [historyIndex, setHistoryIndex] = useState<number>(() => (startUrl ? 0 : -1));
  const [inputValue, setInputValue] = useState<string>(startUrl);
  const [recents, setRecents] = useState<string[]>(() => initial.current?.recents ?? []);
  const [reloadKey, setReloadKey] = useState(0);
  const [viewport, setViewport] = useState<ViewportMode>('desktop');
  const [urlError, setUrlError] = useState<string | null>(null);
  const [loading, setLoading] = useState(Boolean(startUrl));
  const [mode, setMode] = useState<BrowserMode>('preview');
  const [liveRunning, setLiveRunning] = useState(false);
  const [liveStarting, setLiveStarting] = useState(false);
  const [liveError, setLiveError] = useState<string | null>(null);
  const [liveFrame, setLiveFrame] = useState<string | null>(null);
  const [liveUrl, setLiveUrl] = useState<string>('');
  const [agentCursor, setAgentCursor] = useState<AgentCursorState | null>(null);
  const liveWsRef = useRef<WebSocket | null>(null);
  const lastCommandIdRef = useRef(0);

  const currentUrl = historyIndex >= 0 ? (history[historyIndex] ?? '') : '';
  const canBack = historyIndex > 0;
  const canForward = historyIndex >= 0 && historyIndex < history.length - 1;

  useEffect(() => {
    saveBrowserState({ lastUrl: currentUrl, recents });
  }, [currentUrl, recents]);

  useEffect(() => {
    if (mode !== 'live') return;
    let cancelled = false;
    api
      .getLiveBrowserStatus()
      .then((st) => {
        if (cancelled) return;
        setLiveRunning(st.running);
        if (st.current_url) {
          setLiveUrl(st.current_url);
          setInputValue(st.current_url);
        }
        setLiveError(st.error ?? null);
      })
      .catch((err) => {
        if (!cancelled) setLiveError(err instanceof Error ? err.message : String(err));
      });
    return () => {
      cancelled = true;
    };
  }, [mode]);

  useEffect(() => {
    if (mode !== 'live' || !liveRunning) {
      liveWsRef.current = null;
      return;
    }
    const ws = new WebSocket(api.liveBrowserStreamUrl());
    liveWsRef.current = ws;
    ws.onopen = () => {
      const dims = viewport === 'mobile' ? { width: 390, height: 800 } : viewport === 'tablet' ? { width: 768, height: 800 } : { width: 1280, height: 800 };
      ws.send(JSON.stringify({ type: 'viewport', ...dims }));
    };
    ws.onmessage = (event) => {
      try {
        const msg = JSON.parse(event.data) as {
          type: 'frame' | 'url' | 'error' | 'stopped' | 'cursor';
          data?: string;
          url?: string;
          message?: string;
          x?: number;
          y?: number;
          vw?: number;
          vh?: number;
          action?: CursorAction;
          label?: string;
        };
        if (msg.type === 'frame' && msg.data) {
          setLiveFrame(`data:image/jpeg;base64,${msg.data}`);
          setLiveError(null);
          if (msg.url) setLiveUrl(msg.url);
        } else if (msg.type === 'url' && msg.url) {
          setLiveUrl(msg.url);
          setInputValue(msg.url);
        } else if (msg.type === 'cursor' && typeof msg.x === 'number' && typeof msg.y === 'number') {
          const action: CursorAction = msg.action ?? 'move';
          setAgentCursor((prev) => ({
            x: msg.x!,
            y: msg.y!,
            vw: msg.vw && msg.vw > 0 ? msg.vw : (prev?.vw ?? 1280),
            vh: msg.vh && msg.vh > 0 ? msg.vh : (prev?.vh ?? 800),
            action,
            label: msg.label || prev?.label,
            clickKey: action === 'click' || action === 'scroll' ? (prev?.clickKey ?? 0) + 1 : (prev?.clickKey ?? 0),
            visible: true,
          }));
        } else if (msg.type === 'error' && msg.message) {
          setLiveError(msg.message);
        } else if (msg.type === 'stopped') {
          setLiveRunning(false);
          setAgentCursor(null);
        }
      } catch {
        // Ignore malformed frame messages.
      }
    };
    ws.onerror = () => {
      setLiveError('Lost connection to live browser stream.');
    };
    return () => {
      if (liveWsRef.current === ws) {
        liveWsRef.current = null;
      }
      ws.close();
    };
  }, [mode, liveRunning]);

  useEffect(() => {
    const ws = liveWsRef.current;
    if (mode !== 'live' || !liveRunning || !ws || ws.readyState !== WebSocket.OPEN) return;
    const dims = viewport === 'mobile' ? { width: 390, height: 800 } : viewport === 'tablet' ? { width: 768, height: 800 } : { width: 1280, height: 800 };
    ws.send(JSON.stringify({ type: 'viewport', ...dims }));
  }, [mode, liveRunning, viewport]);

  function sendLiveInput(payload: Record<string, unknown>) {
    const ws = liveWsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(payload));
    }
  }

  function mapLiveCoords(e: React.MouseEvent<HTMLImageElement>) {
    const img = e.currentTarget;
    const rect = img.getBoundingClientRect();
    const w = img.naturalWidth || 1280;
    const h = img.naturalHeight || 800;
    const x = Math.max(0, Math.min(w, ((e.clientX - rect.left) / (rect.width || 1)) * w));
    const y = Math.max(0, Math.min(h, ((e.clientY - rect.top) / (rect.height || 1)) * h));
    return { x, y };
  }

  async function handleStartLive(targetUrl?: string) {
    setLiveStarting(true);
    setLiveError(null);
    try {
      const st = await api.startLiveBrowser(targetUrl ?? (inputValue.trim() || currentUrl || undefined));
      setLiveRunning(st.running);
      if (st.current_url) {
        setLiveUrl(st.current_url);
        setInputValue(st.current_url);
      }
    } catch (err) {
      setLiveError(err instanceof Error ? err.message : String(err));
    } finally {
      setLiveStarting(false);
    }
  }

  async function handleStopLive() {
    try {
      await api.stopLiveBrowser();
    } finally {
      setLiveRunning(false);
      setLiveFrame(null);
      setLiveError(null);
    }
  }

  const navigate = useCallback(
    (raw: string) => {
      const normalized = normalizeBrowserUrl(raw);
      if (!normalized) {
        setUrlError('Enter a valid http:// or https:// URL (or a port like 3000).');
        return;
      }
      setUrlError(null);
      setInputValue(normalized);
      setLoading(true);
      const sliced = history.slice(0, historyIndex + 1);
      if (sliced[sliced.length - 1] === normalized) {
        setReloadKey((k) => k + 1);
      } else {
        setHistory([...sliced, normalized]);
        setHistoryIndex(sliced.length);
      }
      setRecents((prev) => [normalized, ...prev.filter((u) => u !== normalized)].slice(0, MAX_RECENTS));
    },
    [history, historyIndex],
  );

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (mode === 'live') {
      const raw = inputValue.trim();
      if (!raw) return;
      const normalized = normalizeBrowserUrl(raw);
      if (!normalized) {
        setUrlError('Enter a valid http:// or https:// URL (or a port like 3000).');
        return;
      }
      setUrlError(null);
      if (!liveRunning) {
        void handleStartLive(normalized);
      } else {
        void api.navigateLiveBrowser(normalized).catch((err) => {
          setLiveError(err instanceof Error ? err.message : String(err));
        });
      }
      return;
    }
    if (!inputValue.trim()) {
      setHistory([]);
      setHistoryIndex(-1);
      setUrlError(null);
      return;
    }
    navigate(inputValue);
  }

  function handleBack() {
    if (!canBack) return;
    const nextIdx = historyIndex - 1;
    setHistoryIndex(nextIdx);
    setInputValue(history[nextIdx]);
    setUrlError(null);
    setLoading(true);
  }

  function handleForward() {
    if (!canForward) return;
    const nextIdx = historyIndex + 1;
    setHistoryIndex(nextIdx);
    setInputValue(history[nextIdx]);
    setUrlError(null);
    setLoading(true);
  }

  function handleReload() {
    if (!currentUrl) return;
    setLoading(true);
    setReloadKey((k) => k + 1);
  }

  useEffect(() => {
    if (!command || command.id <= lastCommandIdRef.current) return;
    lastCommandIdRef.current = command.id;
    switch (command.action) {
      case 'navigate':
        if (mode === 'live') {
          const normalized = normalizeBrowserUrl(command.url);
          if (!normalized) {
            setUrlError('Enter a valid http:// or https:// URL (or a port like 3000).');
            break;
          }
          setUrlError(null);
          setInputValue(normalized);
          if (!liveRunning) {
            void handleStartLive(normalized);
          } else {
            void api.navigateLiveBrowser(normalized).catch((err) => {
              setLiveError(err instanceof Error ? err.message : String(err));
            });
          }
          break;
        }
        navigate(command.url);
        break;
      case 'reload':
        if (mode === 'live') {
          if (liveRunning && liveUrl) {
            void api.navigateLiveBrowser(liveUrl).catch((err) => {
              setLiveError(err instanceof Error ? err.message : String(err));
            });
          }
          break;
        }
        handleReload();
        break;
      case 'back':
        handleBack();
        break;
      case 'forward':
        handleForward();
        break;
      case 'viewport':
        setViewport(command.viewport);
        break;
    }
  });

  const frameWidth = VIEWPORT_WIDTH[viewport];
  const showExternalHint = Boolean(currentUrl) && !isLocalUrl(currentUrl);

  return (
    <section className="flex h-full min-h-0 flex-1 flex-col bg-background" aria-label="Built-in browser">
      {/* Toolbar */}
      <div className="flex h-11 shrink-0 items-center gap-1 border-b border-border bg-sidebar px-2">
        <div className="flex items-center gap-0.5">
          <Button variant="ghost" size="icon-xs" title="Back" disabled={!canBack} onClick={handleBack}>
            <ArrowLeft className="size-3.5" />
          </Button>
          <Button variant="ghost" size="icon-xs" title="Forward" disabled={!canForward} onClick={handleForward}>
            <ArrowRight className="size-3.5" />
          </Button>
          <Button variant="ghost" size="icon-xs" title="Reload" disabled={!currentUrl} onClick={handleReload}>
            <RotateCw className={cn('size-3.5', loading && currentUrl && 'animate-spin')} />
          </Button>
        </div>

        <form onSubmit={handleSubmit} className="flex min-w-0 flex-1 items-center">
          <div className="flex h-7 w-full items-center gap-1.5 rounded-md border border-input bg-background px-2 focus-within:ring-1 focus-within:ring-ring">
            <Globe className="size-3.5 shrink-0 text-muted-foreground" />
            <input
              type="text"
              value={inputValue}
              onChange={(e) => {
                setInputValue(e.target.value);
                if (urlError) setUrlError(null);
              }}
              placeholder="localhost:3000 or https://..."
              aria-label="Browser URL"
              className="min-w-0 flex-1 bg-transparent font-mono text-[11.5px] text-foreground placeholder:text-muted-foreground/70 outline-none"
            />
          </div>
        </form>

        <div className="flex shrink-0 items-center gap-0.5 rounded-md border border-border bg-background p-0.5">
          <button
            type="button"
            onClick={() => setMode('preview')}
            aria-pressed={mode === 'preview'}
            className={cn(
              'cursor-pointer rounded px-1.5 py-0.5 text-[10.5px] font-medium transition-colors',
              mode === 'preview'
                ? 'bg-accent text-foreground'
                : 'text-muted-foreground hover:text-foreground',
            )}
          >
            Preview
          </button>
          <button
            type="button"
            onClick={() => setMode('live')}
            aria-pressed={mode === 'live'}
            title="View-only live screencast from headless Chromium"
            className={cn(
              'flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10.5px] font-medium transition-colors',
              mode === 'live'
                ? 'bg-accent text-foreground'
                : 'text-muted-foreground hover:text-foreground',
            )}
          >
            <Radio className={cn('size-2.5', liveRunning && 'text-emerald-500')} />
            Live
          </button>
        </div>

        <div className="flex shrink-0 items-center gap-0.5">
          <Button
            variant="ghost"
            size="icon-xs"
            title="Desktop viewport"
            aria-pressed={viewport === 'desktop'}
            onClick={() => setViewport('desktop')}
            className={cn(viewport === 'desktop' && 'bg-accent text-foreground')}
          >
            <Monitor className="size-3.5" />
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            title="Tablet viewport (768px)"
            aria-pressed={viewport === 'tablet'}
            onClick={() => setViewport('tablet')}
            className={cn(viewport === 'tablet' && 'bg-accent text-foreground')}
          >
            <Tablet className="size-3.5" />
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            title="Mobile viewport (390px)"
            aria-pressed={viewport === 'mobile'}
            onClick={() => setViewport('mobile')}
            className={cn(viewport === 'mobile' && 'bg-accent text-foreground')}
          >
            <Smartphone className="size-3.5" />
          </Button>

          {currentUrl && (
            <a
              href={currentUrl}
              target="_blank"
              rel="noopener noreferrer"
              title="Open in external browser"
              className="inline-flex size-6 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
            >
              <ExternalLink className="size-3.5" />
            </a>
          )}

          {onToggleExpand && (
            <Button
              variant="ghost"
              size="icon-xs"
              title={expanded ? 'Exit full width' : 'Expand browser'}
              onClick={onToggleExpand}
            >
              {expanded ? <Minimize2 className="size-3.5" /> : <Maximize2 className="size-3.5" />}
            </Button>
          )}
          <Button variant="ghost" size="icon-xs" title="Close browser" onClick={onClose}>
            <X className="size-3.5" />
          </Button>
        </div>
      </div>

      {urlError && (
        <div className="shrink-0 border-b border-destructive/20 bg-destructive/10 px-3 py-1.5 text-[11px] text-destructive">
          {urlError}
        </div>
      )}

      {mode === 'live' ? (
        <div className="flex min-h-0 flex-1 flex-col bg-neutral-950">
          <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border bg-muted/40 px-3 py-1.5 text-[11px] text-muted-foreground">
            <span className="flex min-w-0 items-center gap-1.5 truncate">
              <Radio className={cn('size-3 shrink-0', liveRunning ? 'text-emerald-500' : 'text-muted-foreground')} />
              {liveRunning
                ? `Live (interactive)${liveUrl ? ` — ${liveUrl}` : ''}`
                : 'Live headless Chromium stopped'}
            </span>
            <div className="flex shrink-0 items-center gap-1.5">
              {liveRunning ? (
                <Button variant="outline" size="xs" onClick={() => void handleStopLive()}>
                  <Square className="size-2.5" />
                  Stop
                </Button>
              ) : (
                <Button
                  variant="default"
                  size="xs"
                  disabled={liveStarting}
                  onClick={() => void handleStartLive()}
                >
                  {liveStarting ? 'Starting...' : 'Start Live'}
                </Button>
              )}
            </div>
          </div>

          {liveError && (
            <div className="shrink-0 border-b border-destructive/20 bg-destructive/10 px-3 py-1.5 text-[11px] text-destructive">
              {liveError}
            </div>
          )}

          {liveRunning ? (
            liveFrame ? (
              <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto p-2">
                <div className="relative inline-block max-h-full max-w-full overflow-hidden rounded border border-border/60 bg-white shadow-md">
                  <img
                    src={liveFrame}
                    alt="Live headless browser stream"
                    tabIndex={0}
                    draggable={false}
                    onMouseDown={(e) => {
                      e.currentTarget.focus();
                      const { x, y } = mapLiveCoords(e);
                      sendLiveInput({ type: 'mouse', event_type: 'mousePressed', x, y, button: e.button === 2 ? 'right' : 'left', click_count: 1 });
                    }}
                    onMouseUp={(e) => {
                      const { x, y } = mapLiveCoords(e);
                      sendLiveInput({ type: 'mouse', event_type: 'mouseReleased', x, y, button: e.button === 2 ? 'right' : 'left', click_count: 1 });
                    }}
                    onWheel={(e) => {
                      const { x, y } = mapLiveCoords(e);
                      sendLiveInput({ type: 'wheel', x, y, delta_x: e.deltaX, delta_y: e.deltaY });
                    }}
                    onKeyDown={(e) => {
                      if (e.metaKey || e.ctrlKey || e.altKey) return;
                      if (e.key.length === 1) {
                        e.preventDefault();
                        sendLiveInput({ type: 'text', text: e.key });
                      } else if (['Enter', 'Backspace', 'Tab', 'Escape', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Delete'].includes(e.key)) {
                        e.preventDefault();
                        sendLiveInput({ type: 'key', key: e.key });
                      }
                    }}
                    className="block max-h-full max-w-full cursor-pointer object-contain outline-none focus:ring-2 focus:ring-primary/50"
                  />
                  {agentCursor && (
                    <div
                      aria-hidden="true"
                      className={cn(
                        'pointer-events-none absolute z-10 transition-[left,top,opacity] duration-75 ease-out',
                        agentCursor.visible ? 'opacity-100' : 'opacity-0',
                      )}
                      style={{
                        left: `${Math.max(0, Math.min(100, (agentCursor.x / agentCursor.vw) * 100))}%`,
                        top: `${Math.max(0, Math.min(100, (agentCursor.y / agentCursor.vh) * 100))}%`,
                      }}
                    >
                      {(agentCursor.action === 'click' || agentCursor.action === 'scroll') && (
                        <span
                          key={agentCursor.clickKey}
                          className={cn(
                            'absolute -left-3 -top-3 size-6 animate-ping rounded-full',
                            agentCursor.action === 'click' ? 'bg-sky-500/60' : 'bg-emerald-500/50',
                          )}
                        />
                      )}
                      <svg
                        width="20"
                        height="20"
                        viewBox="0 0 24 24"
                        fill="none"
                        className="-translate-x-[2px] -translate-y-[2px] drop-shadow-[0_1px_2px_rgba(0,0,0,0.65)]"
                      >
                        <path
                          d="M4 3L20 11L12.5 13L10.5 20.5L4 3Z"
                          fill={agentCursor.action === 'fill' ? '#10b981' : '#0ea5e9'}
                          stroke="#ffffff"
                          strokeWidth="1.75"
                          strokeLinejoin="round"
                        />
                      </svg>
                      {agentCursor.label && (
                        <span
                          className={cn(
                            'absolute left-4 top-4 max-w-[180px] truncate rounded px-1.5 py-0.5 text-[10px] font-medium text-white shadow-md',
                            agentCursor.action === 'fill'
                              ? 'bg-emerald-600/95'
                              : agentCursor.action === 'scroll'
                                ? 'bg-teal-600/95'
                                : 'bg-sky-600/95',
                          )}
                        >
                          {agentCursor.label}
                        </span>
                      )}
                    </div>
                  )}
                </div>
              </div>
            ) : (
              <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-xs text-muted-foreground">
                <Radio className="size-5 animate-pulse text-emerald-500" />
                <p>Waiting for frames from headless Chromium...</p>
                <p className="max-w-sm text-[11px]">
                  Navigate via the URL bar above, or start a <span className="font-medium text-foreground">new chat session</span> so the agent connects to this live browser automatically.
                </p>
              </div>
            )
          ) : (
            <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
              <div className="flex size-11 items-center justify-center rounded-xl border border-border bg-card text-muted-foreground">
                <Radio className="size-5" />
              </div>
              <div className="space-y-1">
                <h2 className="text-sm font-medium text-foreground">Live Browser</h2>
                <p className="max-w-sm text-xs text-muted-foreground">
                  Runs one headless Chromium instance inside LiteCode and streams it here via CDP.
                  Start a new chat session after launching so Playwright/Chrome DevTools MCP attaches to it.
                </p>
              </div>
              <Button size="sm" disabled={liveStarting} onClick={() => void handleStartLive()}>
                {liveStarting ? 'Starting Chromium...' : 'Start Live View'}
              </Button>
            </div>
          )}
        </div>
      ) : (
        <>
          {showExternalHint && (
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border bg-muted/40 px-3 py-1 text-[11px] text-muted-foreground">
              <span className="flex min-w-0 items-center gap-1.5 truncate">
                <Info className="size-3 shrink-0" />
                Some external sites block embedding (X-Frame-Options / CSP).
              </span>
              <a
                href={currentUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="shrink-0 font-medium text-foreground underline underline-offset-2 hover:opacity-80"
              >
                Open externally
              </a>
            </div>
          )}

          {/* Viewport */}
          {currentUrl ? (
            <div
              className={cn(
                'flex min-h-0 flex-1 flex-col overflow-auto',
                frameWidth ? 'items-center bg-muted/40 p-4' : 'bg-white',
              )}
            >
              <iframe
                key={`${currentUrl}-${reloadKey}`}
                src={currentUrl}
                title="LiteCode Built-in Browser"
                onLoad={() => setLoading(false)}
                sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-modals allow-downloads"
                referrerPolicy="no-referrer-when-downgrade"
                className={cn(
                  'h-full min-h-[320px] border-0 bg-white',
                  frameWidth ? 'shrink-0 rounded-lg border border-border shadow-md' : 'w-full flex-1',
                )}
                style={frameWidth ? { width: frameWidth, maxWidth: '100%' } : undefined}
              />
            </div>
          ) : (
            <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-6 overflow-y-auto px-6 py-10 text-center">
              <div className="space-y-1.5">
                <div className="mx-auto flex size-11 items-center justify-center rounded-xl border border-border bg-card text-muted-foreground">
                  <Globe className="size-5" />
                </div>
                <h2 className="text-sm font-medium text-foreground">Built-in Browser</h2>
                <p className="max-w-xs text-xs text-muted-foreground">
                  Preview local dev servers or docs right beside your session. Type a port like{' '}
                  <code className="font-mono text-foreground">3000</code> or any URL above.
                </p>
              </div>

              <div className="w-full max-w-sm space-y-3">
                <div className="space-y-1.5">
                  <p className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
                    Quick localhost
                  </p>
                  <div className="flex flex-wrap justify-center gap-1.5">
                    {DEFAULT_PRESETS.map((preset) => (
                      <button
                        key={preset}
                        type="button"
                        onClick={() => navigate(preset)}
                        className="cursor-pointer rounded-md border border-border bg-card px-2.5 py-1 font-mono text-[11px] text-foreground transition-colors hover:bg-accent"
                      >
                        {preset.replace(/^http:\/\//, '')}
                      </button>
                    ))}
                  </div>
                </div>

                {recents.length > 0 && (
                  <div className="space-y-1.5 pt-2">
                    <p className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
                      Recent
                    </p>
                    <div className="flex flex-col gap-1">
                      {recents.map((url) => (
                        <button
                          key={url}
                          type="button"
                          onClick={() => navigate(url)}
                          className="flex cursor-pointer items-center gap-2 truncate rounded-md border border-transparent px-2.5 py-1.5 text-left font-mono text-[11.5px] text-muted-foreground transition-colors hover:border-border hover:bg-card hover:text-foreground"
                        >
                          <Globe className="size-3 shrink-0" />
                          <span className="truncate">{url}</span>
                        </button>
                      ))}
                    </div>
                  </div>
                )}
              </div>
            </div>
          )}
        </>
      )}
    </section>
  );
}
