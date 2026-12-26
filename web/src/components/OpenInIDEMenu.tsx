import { useEffect, useState } from 'react';
import { Check, ChevronDown, Loader2 } from 'lucide-react';
import { api } from '../api';
import { cn, usePopover } from '../lib/utils';
import type { IDEInfo } from '../types/api';
import { IDEIcon } from './IDEIcon';
import { Button } from './ui/button';

const PREF_KEY = 'litecode:preferred-ide';

interface OpenInIDEMenuProps {
  /** Absolute directory or file path inside a registered workspace or session worktree. */
  path: string;
  onError?: (msg: string) => void;
  /** Responsive visibility class for the button label (defaults to `hidden sm:inline`). */
  labelClassName?: string;
}

export function OpenInIDEMenu({ path, onError, labelClassName }: OpenInIDEMenuProps) {
  const { open, setOpen, ref } = usePopover();
  const [ides, setIdes] = useState<IDEInfo[]>([]);
  const [preferredId, setPreferredId] = useState<string>(() => {
    try {
      return localStorage.getItem(PREF_KEY) ?? '';
    } catch {
      return '';
    }
  });
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let cancelled = false;
    void api
      .listIDEs()
      .then((res) => {
        if (!cancelled) setIdes(res.ides ?? []);
      })
      .catch(() => {
        // leave empty if backend unavailable
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const ideItems = ides.filter((i) => i.kind !== 'terminal');
  const terminalItems = ides.filter((i) => i.kind === 'terminal');
  const primary =
    ides.find((i) => i.id === preferredId) ?? ideItems[0] ?? terminalItems[0] ?? null;

  async function launch(ide: IDEInfo) {
    setBusy(true);
    setOpen(false);
    setPreferredId(ide.id);
    try {
      localStorage.setItem(PREF_KEY, ide.id);
    } catch {
      // ignore storage errors
    }
    try {
      await api.openInIDE(ide.id, path);
    } catch (err) {
      onError?.(err instanceof Error ? err.message : `Failed to open in ${ide.name}`);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div ref={ref} className="relative flex shrink-0 items-center">
      <div className="flex overflow-hidden rounded-md border border-input shadow-xs">
        <Button
          variant="ghost"
          size="sm"
          disabled={busy || !primary}
          title={primary ? `Open in ${primary.name}` : 'No IDE CLI detected on PATH'}
          aria-label={primary ? `Open in ${primary.name}` : 'No IDE CLI detected on PATH'}
          onClick={() => primary && void launch(primary)}
          className="h-7 rounded-none border-0 px-2 text-foreground"
        >
          {busy ? (
            <Loader2 className="size-3.5 animate-spin" />
          ) : primary ? (
            <IDEIcon id={primary.id} />
          ) : null}
          <span className={cn(primary && (labelClassName ?? 'hidden sm:inline'))}>
            {primary ? 'Open' : 'No IDE'}
          </span>
        </Button>
        {ides.length > 0 && (
          <Button
            variant="ghost"
            size="icon-sm"
            disabled={busy}
            title="Choose IDE"
            onClick={() => setOpen((v) => !v)}
            className="h-7 w-6 rounded-none border-0 border-l border-input"
          >
            <ChevronDown className="size-3 text-muted-foreground" />
          </Button>
        )}
      </div>

      {open && (
        <div className="absolute right-0 top-full z-50 mt-1 w-52 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg">
          {ideItems.length > 0 && (
            <>
              <div className="px-2 py-1 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
                Open in
              </div>
              {ideItems.map((ide) => {
                const active = ide.id === primary?.id;
                return (
                  <button
                    key={ide.id}
                    type="button"
                    onClick={() => void launch(ide)}
                    className={cn(
                      'flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs',
                      active ? 'bg-accent text-accent-foreground' : 'hover:bg-accent/60',
                    )}
                  >
                    <IDEIcon id={ide.id} />
                    <span className="truncate">{ide.name}</span>
                    {active && <Check className="ml-auto size-3.5 shrink-0" />}
                  </button>
                );
              })}
            </>
          )}
          {terminalItems.length > 0 && (
            <>
              <div
                className={cn(
                  'px-2 py-1 text-[10px] font-medium uppercase tracking-wide text-muted-foreground',
                  ideItems.length > 0 && 'mt-1 border-t border-border pt-1.5',
                )}
              >
                Terminals
              </div>
              {terminalItems.map((ide) => {
                const active = ide.id === primary?.id;
                return (
                  <button
                    key={ide.id}
                    type="button"
                    onClick={() => void launch(ide)}
                    className={cn(
                      'flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs',
                      active ? 'bg-accent text-accent-foreground' : 'hover:bg-accent/60',
                    )}
                  >
                    <IDEIcon id={ide.id} />
                    <span className="truncate">{ide.name}</span>
                    {active && <Check className="ml-auto size-3.5 shrink-0" />}
                  </button>
                );
              })}
            </>
          )}
        </div>
      )}
    </div>
  );
}
