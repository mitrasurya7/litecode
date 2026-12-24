import { useEffect, type ReactNode } from 'react';
import { X } from 'lucide-react';
import { cn } from '../../lib/utils';
import { Button } from './button';

interface DialogProps {
  title: string;
  description?: ReactNode;
  onClose: () => void;
  children: ReactNode;
  className?: string;
  compact?: boolean;
}

export function Dialog({ title, description, onClose, children, className, compact = false }: DialogProps) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [onClose]);

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4 backdrop-blur-[2px]"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className={cn(
          'relative w-full max-w-lg overflow-hidden rounded-xl border border-border/80 bg-popover text-popover-foreground shadow-2xl',
          className,
        )}
      >
        <div
          className={cn(
            'flex items-start justify-between gap-4 px-5',
            compact ? 'pt-5 pb-2' : 'border-b border-border py-4',
          )}
        >
          <div className="min-w-0">
            <h2 className="text-sm font-semibold leading-snug tracking-[-0.01em]">{title}</h2>
            {description && (
              <p className="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">{description}</p>
            )}
          </div>
          {!compact && (
            <Button variant="ghost" size="icon-sm" onClick={onClose} title="Close" className="-mr-2 -mt-1.5">
              <X className="size-4" />
            </Button>
          )}
        </div>
        {children}
      </div>
    </div>
  );
}
