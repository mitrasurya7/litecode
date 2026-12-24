import { Lock, PencilLine, ShieldCheck, ShieldOff, type LucideIcon } from 'lucide-react';
import { cn, usePopover } from '../lib/utils';
import type { PermissionMode } from '../types/api';
import { Button } from './ui/button';

export interface PermissionOptionMeta {
  id: PermissionMode;
  label: string;
  description: string;
  Icon: LucideIcon;
}

export const PERMISSION_OPTIONS: PermissionOptionMeta[] = [
  {
    id: 'approval-required',
    label: 'Approval required',
    description: 'Ask before editing files or running actions.',
    Icon: Lock,
  },
  {
    id: 'auto-accept-edits',
    label: 'Auto-accept edits',
    description: 'Auto-approve edits, ask before other actions.',
    Icon: PencilLine,
  },
  {
    id: 'auto',
    label: 'Auto',
    description: 'Auto-approve edits and safe actions.',
    Icon: ShieldCheck,
  },
  {
    id: 'full-access',
    label: 'Full access',
    description: 'Auto-approve all actions without asking.',
    Icon: ShieldOff,
  },
];

interface PermissionPickerPopoverProps {
  value: PermissionMode;
  onChange: (mode: PermissionMode) => void;
  align?: 'left' | 'right';
}

export function PermissionPickerPopover({
  value,
  onChange,
  align = 'right',
}: PermissionPickerPopoverProps) {
  const { open, setOpen, ref } = usePopover();
  const active = PERMISSION_OPTIONS.find((o) => o.id === value) ?? PERMISSION_OPTIONS[0];
  const ActiveIcon = active.Icon;

  return (
    <div ref={ref} className="relative">
      <Button
        variant="ghost"
        size="xs"
        onClick={() => setOpen((v) => !v)}
        title={`Permissions: ${active.label}`}
        aria-haspopup="dialog"
        aria-expanded={open}
        className={cn(value === 'full-access' && 'text-warning hover:text-warning')}
      >
        <ActiveIcon className="size-3.5" />
        <span>{active.label}</span>
      </Button>

      {open && (
        <div
          role="dialog"
          aria-label="Permissions"
          className={cn(
            'absolute bottom-full z-50 mb-2 w-[264px] rounded-xl border border-border bg-popover p-3 shadow-xl',
            align === 'right' ? 'right-0' : 'left-0',
          )}
        >
          <div className="mb-2 text-[11px] font-medium text-muted-foreground">Permissions</div>
          <div
            role="radiogroup"
            aria-label="Permission mode"
            className="grid grid-cols-4 rounded-lg border border-border/70 bg-muted/50 p-0.5"
          >
            {PERMISSION_OPTIONS.map((opt) => {
              const Icon = opt.Icon;
              const selected = opt.id === value;
              return (
                <button
                  key={opt.id}
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  aria-label={opt.label}
                  title={opt.label}
                  onClick={() => onChange(opt.id)}
                  className={cn(
                    'flex h-7 items-center justify-center rounded-md transition-colors',
                    selected
                      ? 'bg-accent text-foreground shadow-xs'
                      : 'text-muted-foreground hover:text-foreground',
                  )}
                >
                  <Icon className="size-3.5" />
                </button>
              );
            })}
          </div>
          <div className="mt-2.5">
            <div className="text-[12.5px] font-medium text-foreground">{active.label}</div>
            <p className="mt-0.5 text-[11.5px] leading-snug text-muted-foreground">
              {active.description}
            </p>
          </div>
        </div>
      )}
    </div>
  );
}
