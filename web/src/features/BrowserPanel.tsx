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
  RotateCw,
  Smartphone,
  Tablet,
  X,
} from 'lucide-react';
import { Button } from '../components/ui/button';
import { cn } from '../lib/utils';

type ViewportMode = 'desktop' | 'tablet' | 'mobile';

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
  onToggleExpand?: () => void;
  onClose: () => void;
}

export function BrowserPanel({ expanded = false, onToggleExpand, onClose }: BrowserPanelProps) {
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

  const currentUrl = historyIndex >= 0 ? (history[historyIndex] ?? '') : '';
  const canBack = historyIndex > 0;
  const canForward = historyIndex >= 0 && historyIndex < history.length - 1;

  useEffect(() => {
    saveBrowserState({ lastUrl: currentUrl, recents });
  }, [currentUrl, recents]);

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
    </section>
  );
}
