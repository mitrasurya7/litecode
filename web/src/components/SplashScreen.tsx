import { useEffect, useState } from 'react';
import { cn } from '../lib/utils';
import { LiteCodeLogo } from './LiteCodeLogo';

interface SplashScreenProps {
  ready: boolean;
  onDone?: () => void;
}

export function SplashScreen({ ready, onDone }: SplashScreenProps) {
  const [minElapsed, setMinElapsed] = useState(false);
  const [mounted, setMounted] = useState(true);

  useEffect(() => {
    const t = window.setTimeout(() => setMinElapsed(true), 1500);
    return () => window.clearTimeout(t);
  }, []);

  const leaving = ready && minElapsed;

  useEffect(() => {
    if (!leaving) return;
    const t = window.setTimeout(() => {
      setMounted(false);
      onDone?.();
    }, 360);
    return () => window.clearTimeout(t);
  }, [leaving, onDone]);

  if (!mounted) return null;

  return (
    <div
      role="status"
      aria-label="Loading LiteCode"
      className={cn(
        'fixed inset-0 z-[100] flex flex-col items-center justify-center bg-background text-foreground transition-all duration-350 ease-out',
        leaving && 'pointer-events-none scale-[1.015] opacity-0',
      )}
    >
      {/* Subtle radial ambient glow behind the logo */}
      <div className="pointer-events-none absolute inset-0 flex items-center justify-center overflow-hidden">
        <div className="h-[340px] w-[340px] rounded-full bg-foreground/[0.04] blur-3xl" />
      </div>

      <div className="relative flex flex-col items-center">
        <div className="relative flex size-16 items-center justify-center">
          <span className="litecode-splash-ring absolute inset-0 rounded-2xl border border-foreground/15" />
          <div className="relative flex size-14 items-center justify-center rounded-2xl border border-border/80 bg-card/80 shadow-2xl backdrop-blur-sm">
            <LiteCodeLogo className="size-8" />
          </div>
        </div>

        <h1 className="mt-5 text-[18px] font-semibold tracking-[-0.025em] text-foreground">
          LiteCode
        </h1>
        <p className="mt-1 font-mono text-[11px] text-muted-foreground">
          {leaving ? 'Ready' : 'Starting local orchestrator…'}
        </p>

        <div className="mt-5 h-[2px] w-40 overflow-hidden rounded-full bg-border/70">
          <div className="litecode-splash-bar h-full w-1/2 rounded-full bg-foreground/80" />
        </div>
      </div>
    </div>
  );
}
