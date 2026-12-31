import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { cn } from '../../lib/utils';

interface TooltipProps {
  content: ReactNode;
  children: ReactNode;
  side?: 'top' | 'bottom';
  delayMs?: number;
  className?: string;
  triggerClassName?: string;
}

/** Lightweight shadcn-styled tooltip rendered in a portal so scroll containers never clip it. */
export function Tooltip({
  content,
  children,
  side = 'top',
  delayMs = 250,
  className,
  triggerClassName,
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
      className={cn('min-w-0', triggerClassName)}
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

/**
 * Intercepts native HTML `title` tooltips across the app and renders them
 * using the shadcn-styled portal tooltip so no browser-default black/white boxes appear.
 */
export function GlobalTooltipHost({ delayMs = 250 }: { delayMs?: number }) {
  const [state, setState] = useState<{
    text: string;
    left: number;
    top: number;
    placement: 'top' | 'bottom';
  } | null>(null);
  const timerRef = useRef<number | null>(null);
  const activeElRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    const clearTimer = () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
    };

    const restoreTitle = (el: HTMLElement | null) => {
      if (!el) return;
      const saved = el.getAttribute('data-lc-title');
      if (saved !== null) {
        el.removeAttribute('data-lc-title');
        if (!el.hasAttribute('title')) {
          el.setAttribute('title', saved);
        }
      }
    };

    const hide = () => {
      clearTimer();
      restoreTitle(activeElRef.current);
      activeElRef.current = null;
      setState(null);
    };

    const findTooltipTarget = (node: EventTarget | null): HTMLElement | null => {
      if (!(node instanceof Element)) return null;
      const match = node.closest<HTMLElement>('[title], [data-lc-title]');
      if (!match || match.tagName === 'IFRAME') return null;
      return match;
    };

    const showFor = (el: HTMLElement) => {
      const text = el.getAttribute('title') ?? el.getAttribute('data-lc-title') ?? '';
      if (!text.trim()) return;
      if (activeElRef.current && activeElRef.current !== el) {
        restoreTitle(activeElRef.current);
      }
      if (el.hasAttribute('title')) {
        el.setAttribute('data-lc-title', text);
        el.removeAttribute('title');
      }
      activeElRef.current = el;
      clearTimer();
      timerRef.current = window.setTimeout(() => {
        if (!el.isConnected) {
          hide();
          return;
        }
        const rect = el.getBoundingClientRect();
        const placement: 'top' | 'bottom' = rect.top < 72 ? 'bottom' : 'top';
        const left = Math.max(
          12,
          Math.min(window.innerWidth - 12, rect.left + Math.min(rect.width / 2, 240)),
        );
        const top = placement === 'top' ? rect.top - 6 : rect.bottom + 6;
        setState({ text, left, top, placement });
      }, delayMs);
    };

    const onMouseOver = (e: MouseEvent) => {
      const target = findTooltipTarget(e.target);
      if (!target) return;
      if (target === activeElRef.current) return;
      showFor(target);
    };

    const onMouseOut = (e: MouseEvent) => {
      const active = activeElRef.current;
      if (!active) return;
      const related = e.relatedTarget instanceof Node ? e.relatedTarget : null;
      if (related && active.contains(related)) return;
      hide();
    };

    const onFocusIn = (e: FocusEvent) => {
      const target = findTooltipTarget(e.target);
      if (target) showFor(target);
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') hide();
    };

    document.addEventListener('mouseover', onMouseOver, true);
    document.addEventListener('mouseout', onMouseOut, true);
    document.addEventListener('focusin', onFocusIn, true);
    document.addEventListener('focusout', hide, true);
    document.addEventListener('pointerdown', hide, true);
    document.addEventListener('scroll', hide, true);
    document.addEventListener('keydown', onKeyDown, true);

    return () => {
      hide();
      document.removeEventListener('mouseover', onMouseOver, true);
      document.removeEventListener('mouseout', onMouseOut, true);
      document.removeEventListener('focusin', onFocusIn, true);
      document.removeEventListener('focusout', hide, true);
      document.removeEventListener('pointerdown', hide, true);
      document.removeEventListener('scroll', hide, true);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [delayMs]);

  if (!state) return null;
  return createPortal(
    <div
      role="tooltip"
      style={{
        left: state.left,
        top: state.top,
        transform: state.placement === 'top' ? 'translate(-50%, -100%)' : 'translate(-50%, 0)',
      }}
      className="pointer-events-none fixed z-[100] max-w-[min(560px,calc(100vw-24px))] rounded-md border border-border/80 bg-popover px-2.5 py-1.5 font-mono text-[11px] leading-relaxed text-popover-foreground shadow-lg break-words"
    >
      {state.text}
    </div>,
    document.body,
  );
}
