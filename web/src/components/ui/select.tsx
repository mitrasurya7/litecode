import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown } from 'lucide-react';
import { cn } from '../../lib/utils';

export interface SelectOption {
  value: string;
  label: string;
  hint?: string;
  icon?: ReactNode;
  disabled?: boolean;
}

export interface SelectProps {
  value: string;
  onValueChange: (value: string) => void;
  options: SelectOption[];
  placeholder?: string;
  label?: string;
  ariaLabel?: string;
  leading?: ReactNode;
  side?: 'top' | 'bottom';
  align?: 'left' | 'right';
  size?: 'default' | 'sm' | 'xs';
  className?: string;
  wrapperClassName?: string;
  contentClassName?: string;
  disabled?: boolean;
}

const triggerSizes = {
  default: 'h-8 gap-2 px-2.5 text-xs',
  sm: 'h-7 gap-1.5 px-2.5 text-xs',
  xs: 'h-6 gap-1.5 px-2 text-[11px]',
} as const;

interface MenuPos {
  top?: number;
  bottom?: number;
  left?: number;
  right?: number;
  minWidth: number;
  maxHeight: number;
}

export function Select({
  value,
  onValueChange,
  options,
  placeholder = 'Select…',
  label,
  ariaLabel,
  leading,
  side = 'bottom',
  align = 'right',
  size = 'sm',
  className,
  wrapperClassName,
  contentClassName,
  disabled = false,
}: SelectProps) {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<MenuPos | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const contentRef = useRef<HTMLDivElement | null>(null);
  const selected = options.find((o) => o.value === value);

  useLayoutEffect(() => {
    if (!open || !triggerRef.current) return;
    const updatePosition = () => {
      const el = triggerRef.current;
      if (!el) return;
      const rect = el.getBoundingClientRect();
      const gap = 6;
      const margin = 12;
      const spaceBelow = window.innerHeight - rect.bottom - gap - margin;
      const spaceAbove = rect.top - gap - margin;
      const preferTop = side === 'top' ? spaceAbove >= 140 || spaceAbove > spaceBelow : spaceBelow < 180 && spaceAbove > spaceBelow;

      const next: MenuPos = {
        minWidth: Math.max(rect.width, 160),
        maxHeight: Math.max(120, Math.min(280, preferTop ? spaceAbove : spaceBelow)),
      };
      if (preferTop) {
        next.bottom = window.innerHeight - rect.top + gap;
      } else {
        next.top = rect.bottom + gap;
      }
      if (align === 'right') {
        next.right = Math.max(margin, window.innerWidth - rect.right);
      } else {
        next.left = Math.max(margin, rect.left);
      }
      setPos(next);
    };

    const onScroll = (e: Event) => {
      if (e.target === contentRef.current) return;
      updatePosition();
    };
    updatePosition();
    window.addEventListener('resize', updatePosition);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      window.removeEventListener('resize', updatePosition);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [open, side, align]);

  useEffect(() => {
    if (!open) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (triggerRef.current?.contains(target) || contentRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopImmediatePropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

  function selectOption(opt: SelectOption) {
    if (opt.disabled) return;
    if (opt.value !== value) onValueChange(opt.value);
    setOpen(false);
    triggerRef.current?.focus();
  }

  function handleTriggerKeyDown(e: React.KeyboardEvent<HTMLButtonElement>) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) {
        setOpen(true);
        return;
      }
      const enabled = options.filter((o) => !o.disabled);
      if (enabled.length === 0) return;
      const curIdx = enabled.findIndex((o) => o.value === value);
      const delta = e.key === 'ArrowDown' ? 1 : -1;
      const next = enabled[(curIdx + delta + enabled.length) % enabled.length];
      if (next) onValueChange(next.value);
    }
  }

  return (
    <div className={cn('relative inline-flex shrink-0', wrapperClassName)}>
      <button
        ref={triggerRef}
        type="button"
        role="combobox"
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-label={ariaLabel}
        disabled={disabled}
        onClick={() => setOpen((v) => !v)}
        onKeyDown={handleTriggerKeyDown}
        className={cn(
          'inline-flex shrink-0 cursor-pointer items-center justify-between whitespace-nowrap rounded-md border border-input bg-background/80 font-medium text-foreground shadow-xs transition-colors outline-none hover:bg-accent hover:text-accent-foreground focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40 disabled:pointer-events-none disabled:opacity-50',
          triggerSizes[size],
          className,
        )}
      >
        <span className="flex min-w-0 items-center gap-1.5">
          {leading ?? selected?.icon}
          <span className="truncate">{selected?.label ?? placeholder}</span>
        </span>
        <ChevronDown
          className={cn(
            'size-3.5 shrink-0 text-muted-foreground transition-transform duration-150',
            size === 'xs' && 'size-3',
            open && 'rotate-180',
          )}
        />
      </button>

      {open &&
        pos &&
        createPortal(
          <div
            ref={contentRef}
            role="listbox"
            aria-label={ariaLabel ?? label}
            style={{
              top: pos.top,
              bottom: pos.bottom,
              left: pos.left,
              right: pos.right,
              minWidth: pos.minWidth,
              maxHeight: pos.maxHeight,
            }}
            className={cn(
              'fixed z-[60] overflow-y-auto rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg',
              contentClassName,
            )}
          >
            {label && (
              <div className="px-2 py-1 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
                {label}
              </div>
            )}
            {options.map((opt) => {
              const isSelected = opt.value === value;
              return (
                <button
                  key={opt.value}
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  disabled={opt.disabled}
                  onClick={() => selectOption(opt)}
                  className={cn(
                    'flex h-7 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs transition-colors outline-none focus-visible:bg-accent focus-visible:text-accent-foreground disabled:pointer-events-none disabled:opacity-50',
                    isSelected
                      ? 'bg-accent text-accent-foreground'
                      : 'text-popover-foreground hover:bg-accent/60',
                  )}
                >
                  {opt.icon}
                  <span className="truncate">{opt.label}</span>
                  <span className="ml-auto flex shrink-0 items-center gap-1.5">
                    {opt.hint && (
                      <span className="text-[10px] text-muted-foreground">{opt.hint}</span>
                    )}
                    <Check
                      className={cn('size-3.5 shrink-0', isSelected ? 'opacity-100' : 'opacity-0')}
                    />
                  </span>
                </button>
              );
            })}
          </div>,
          document.body,
        )}
    </div>
  );
}
