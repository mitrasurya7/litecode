import logoMark from '../assets/litecode-logo.png';
import { cn } from '../lib/utils';

/** Official LiteCode mark (black in light mode, inverted white in dark mode). */
export function LiteCodeLogo({ className }: { className?: string }) {
  return (
    <img
      src={logoMark}
      alt=""
      aria-hidden="true"
      draggable={false}
      className={cn('size-5 shrink-0 select-none object-contain dark:invert', className)}
    />
  );
}
