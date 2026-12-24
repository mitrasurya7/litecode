import { cn } from '../lib/utils';

/** Minimal geometric LiteCode mark: an L paired with an isolated branch node. */
export function LiteCodeLogo({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" fill="none" className={cn('size-5 shrink-0', className)} aria-hidden="true">
      <rect width="32" height="32" rx="8" className="fill-zinc-900 dark:fill-zinc-900" />
      <rect
        x="0.75"
        y="0.75"
        width="30.5"
        height="30.5"
        rx="7.25"
        stroke="currentColor"
        strokeOpacity="0.18"
        strokeWidth="1.5"
      />
      <path
        d="M10.5 8.5v13a2 2 0 0 0 2 2h9.5"
        stroke="#FAFAFA"
        strokeWidth="2.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path
        d="M10.5 16.5c2.2 0 3.6-1.4 4.8-3.4l2.1-3.5"
        stroke="#38BDF8"
        strokeWidth="2.4"
        strokeLinecap="round"
      />
      <circle cx="18.2" cy="8.5" r="2.2" fill="#38BDF8" />
    </svg>
  );
}
