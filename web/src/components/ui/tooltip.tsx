import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { cn } from '../../lib/utils';

interface TooltipProps {
  content: ReactNode;
  children: ReactNode;
  side?: 'top' | 'bottom';
  delayMs?: number;
  className?: string;
}

/** Lightweight shadcn-styled tooltip rendered in a portal so scroll containers never clip it. */
export function Tooltip({
  content,
  children,
  side = 'top',
  delayMs = 250,
  className,
}: TooltipProps) {
  const id = useId();
  const triggerRef = useRef<HTMLDivElement | null>(null);
  const timerRef = useRef<number | null>(null);
  const [coords, setCoords] = useState<{ left: number; top: number; placement: 'top' | 'bottom' } | null>(null);

  const clearTimer = () => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  useEffect(() => clearTimer, []);

  function open() {
    if (!content) return;
    clearTimer();
    timerRef.current = window.setTimeout(() => {
      const el = triggerRef.current;
      if (!el) return;
      const rect = el.getBoundingClientRect();
      const placement = side === 'top' && rect.top < 72 ? 'bottom' : side;
      const left = Math.max(12, Math.min(window.innerWidth - 12, rect.left + Math.min(rect.width / 2, 240)));
      const top = placement === 'top' ? rect.top - 6 : rect.bottom + 6;
      setCoords({ left, top, placement });
    }, delayMs);
  }

  function close() {
    clearTimer();
    setCoords(null);
  }

  return (
    <div
      ref={triggerRef}
      onMouseEnter={open}
      onMouseLeave={close}
      onFocus={open}
      onBlur={close}
      aria-describedby={coords ? id : undefined}
      className="min-w-0"
    >
      {children}
      {coords &&
        createPortal(
          <div
            id={id}
            role="tooltip"
            style={{
              left: coords.left,
              top: coords.top,
              transform: coords.placement === 'top' ? 'translate(-50%, -100%)' : 'translate(-50%, 0)',
            }}
            className={cn(
              'pointer-events-none fixed z-[100] max-w-[min(560px,calc(100vw-24px))] rounded-md border border-border/80 bg-popover px-2.5 py-1.5 font-mono text-[11px] leading-relaxed text-popover-foreground shadow-lg break-words',
              className,
            )}
          >
            {content}
          </div>,
          document.body,
        )}
    </div>
  );
}
