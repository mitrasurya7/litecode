import type { ButtonHTMLAttributes, MouseEvent } from 'react';
import { cn } from '../../lib/utils';
import { DevBadge, IN_DEV_TITLE } from './dev';

const variants = {
  default: 'bg-primary text-primary-foreground shadow-xs hover:bg-primary/90',
  secondary: 'bg-secondary text-secondary-foreground hover:bg-secondary/80',
  outline: 'border border-input bg-transparent shadow-xs hover:bg-accent hover:text-accent-foreground',
  ghost: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground',
  destructive: 'bg-destructive/15 text-destructive hover:bg-destructive/25',
  link: 'text-foreground underline-offset-4 hover:underline',
} as const;

const sizes = {
  default: 'h-8 gap-2 px-3 text-[13px]',
  sm: 'h-7 gap-1.5 px-2.5 text-xs',
  xs: 'h-6 gap-1 px-2 text-[11px]',
  icon: 'size-8',
  'icon-sm': 'size-7',
  'icon-xs': 'size-6',
} as const;

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: keyof typeof variants;
  size?: keyof typeof sizes;
  /** Marks the action as not implemented yet: inert, dimmed and tagged "Dev". */
  dev?: boolean;
}

export function Button({
  variant = 'default',
  size = 'default',
  dev = false,
  className,
  type = 'button',
  title,
  onClick,
  children,
  ...props
}: ButtonProps) {
  return (
    <button
      type={type}
      // aria-disabled (not disabled) keeps the native tooltip working for dev items.
      aria-disabled={dev || undefined}
      title={dev ? `${title ?? ''}${title ? ' — ' : ''}${IN_DEV_TITLE}` : title}
      onClick={(e: MouseEvent<HTMLButtonElement>) => {
        if (dev) {
          e.preventDefault();
          return;
        }
        onClick?.(e);
      }}
      className={cn(
        'inline-flex shrink-0 cursor-pointer items-center justify-center whitespace-nowrap rounded-md font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0',
        variants[variant],
        sizes[size],
        dev && 'cursor-not-allowed opacity-60 hover:bg-transparent',
        className,
      )}
      {...props}
    >
      {children}
      {dev && !size.startsWith('icon') && <DevBadge />}
    </button>
  );
}
