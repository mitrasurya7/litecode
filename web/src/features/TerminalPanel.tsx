import { useCallback, useEffect, useRef } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import { useSessionStream } from '../hooks/useSessionStream';
import type { Session } from '../types/api';

interface TerminalPanelProps {
  session: Session;
  active?: boolean;
  onStreamClosed: () => void;
}

export function TerminalPanel({ session, active = true, onStreamClosed }: TerminalPanelProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);

  const handleData = useCallback((data: string) => {
    termRef.current?.write(data);
  }, []);

  const { state, sendInput, sendResize } = useSessionStream({
    sessionId: session.status === 'running' ? session.id : null,
    onData: handleData,
    onClose: onStreamClosed,
  });

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const term = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: '"JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace',
      theme: {
        background: '#0a0a0a',
        foreground: '#fafafa',
        cursor: '#fafafa',
        selectionBackground: '#404040',
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    fit.fit();

    termRef.current = term;
    fitRef.current = fit;

    const inputDisposable = term.onData((data) => {
      sendInput(data);
    });

    const observer = new ResizeObserver(() => {
      if (el.clientWidth === 0 || el.clientHeight === 0) return;
      fit.fit();
      sendResize(term.rows, term.cols);
    });
    observer.observe(el);

    if (session.status !== 'running') {
      term.writeln(`\x1b[90mSession status: ${session.status}\x1b[0m`);
      term.writeln(`\x1b[90mWorktree: ${session.worktree_path}\x1b[0m`);
      term.writeln(`\x1b[90mCommand:  ${session.agent_command}\x1b[0m`);
    }

    return () => {
      observer.disconnect();
      inputDisposable.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
  }, [session.id, session.status, session.worktree_path, session.agent_command, sendInput, sendResize]);

  useEffect(() => {
    if (!active || state !== 'open' || !termRef.current || !fitRef.current) return;
    const el = containerRef.current;
    if (!el || el.clientWidth === 0 || el.clientHeight === 0) return;
    fitRef.current.fit();
    sendResize(termRef.current.rows, termRef.current.cols);
    termRef.current.focus();
  }, [active, state, sendResize]);

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-[#0a0a0a]">
      <div ref={containerRef} className="min-h-0 flex-1 px-3 pt-2" />
      <div className="flex h-7 shrink-0 items-center justify-between gap-3 border-t border-border px-3 text-[11px] text-muted-foreground">
        <span className="truncate font-mono" title={session.worktree_path}>
          {session.agent_command} · {session.worktree_path}
        </span>
        <span className="inline-flex shrink-0 items-center gap-1.5">
          <span className={`size-1.5 rounded-full ${state === 'open' ? 'bg-success' : 'bg-muted-foreground/50'}`} />
          {state}
        </span>
      </div>
    </div>
  );
}
