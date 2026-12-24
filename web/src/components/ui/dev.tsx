import { cn } from '../../lib/utils';

export const IN_DEV_TITLE = 'In development';

/** Small marker for features that are visible but not implemented yet. */
export function DevBadge({ className, label = 'Dev' }: { className?: string; label?: string }) {
  return (
    <span
      title={IN_DEV_TITLE}
      className={cn(
        'inline-flex h-4 shrink-0 items-center rounded-sm border border-dashed border-warning/40 px-1 font-mono text-[9px] font-medium uppercase tracking-wide text-warning/90',
        className,
      )}
    >
      {label}
    </span>
  );
}
