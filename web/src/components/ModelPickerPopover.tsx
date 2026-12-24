import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Search, SquareTerminal, Star } from 'lucide-react';
import antigravityIcon from '../assets/antigravity.png';
import claudeIcon from '../assets/claude.png';
import codexIcon from '../assets/codex.png';
import ompIcon from '../assets/omp.png';
import { api } from '../api';
import { cn, usePopover } from '../lib/utils';
import type { ACPOption } from '../types/api';
import { Button } from './ui/button';
import { Kbd } from './ui/input';

export interface PickerModel {
  id: string;
  name: string;
  provider: 'acp' | 'terminal';
  description?: string;
}

interface ModelPickerPopoverProps {
  models: PickerModel[];
  selectedModelId: string;
  onSelectModel: (id: string) => void;
  rightLabel?: string;
  rightOptions?: ACPOption[];
  selectedRightId?: string;
  onSelectRight?: (id: string) => void;
  providerLabel?: string;
  providerMark?: string;
}

/** Providers shown in the picker but not wired to a backend runner yet. */
const UPCOMING_PROVIDERS = [
  { id: 'codex', name: 'Codex', mark: 'Cx' },
  { id: 'claude', name: 'Claude Code', mark: 'Cl' },
  { id: 'opencode', name: 'OpenCode', mark: 'Oc' },
];

function loadFavorites(): Set<string> {
  try {
    const raw = localStorage.getItem('litecode:fav-models');
    return raw ? new Set(JSON.parse(raw) as string[]) : new Set();
  } catch {
    return new Set();
  }
}

function saveFavorites(favs: Set<string>) {
  try {
    localStorage.setItem('litecode:fav-models', JSON.stringify(Array.from(favs)));
  } catch {
    // ignore storage errors
  }
}

function shortName(name: string): string {
  return name.replace(/^Gemini\s+/i, '').trim() || name;
}

/** Official Antigravity icon asset (used when no custom text mark is given). */
export function AntigravityMark({ className }: { className?: string }) {
  return (
    <img
      src={antigravityIcon}
      alt=""
      aria-hidden="true"
      draggable={false}
      className={cn('size-3.5 shrink-0 select-none object-contain', className)}
    />
  );
}

export function ProviderMark({ provider, mark }: { provider?: 'acp' | 'terminal'; mark?: string }) {
  if (provider === 'terminal') return <SquareTerminal className="size-3.5 shrink-0 text-muted-foreground" />;
  if (!mark) return <AntigravityMark />;
  if (mark === 'Cl' || mark === 'Cx' || mark === 'Om') {
    const src = mark === 'Cl' ? claudeIcon : mark === 'Cx' ? codexIcon : ompIcon;
    return (
      <img
        src={src}
        alt=""
        aria-hidden="true"
        draggable={false}
        className={cn('size-3.5 shrink-0 select-none object-contain', mark === 'Om' && 'rounded-[3px]')}
      />
    );
  }
  if (mark === 'Oc') {
    return (
      <svg
        viewBox="0 0 240 300"
        fill="none"
        className="size-3.5 shrink-0"
        aria-hidden="true"
      >
        <path d="M180 240H60V120H180V240Z" fill="#4B4B4B" />
        <path d="M180 60H60V240H180V60ZM240 300H0V0H240V300Z" fill="#EEEEEE" />
      </svg>
    );
  }
  return (
    <span className="inline-flex size-3.5 shrink-0 items-center justify-center rounded-[3px] bg-foreground/90 text-[8px] font-bold leading-none text-background">
      {mark}
    </span>
  );
}

interface ModelVariant {
  id: string;
  label: string;
  name: string;
  description?: string;
}

interface GroupedModel {
  key: string;
  name: string;
  provider: 'acp' | 'terminal';
  description?: string;
  defaultModelId: string;
  variants: ModelVariant[];
}

const EFFORT_ORDER: Record<string, number> = {
  minimal: 0,
  min: 0,
  low: 1,
  medium: 2,
  med: 2,
  high: 3,
  xhigh: 4,
  'extra high': 4,
  extra: 4,
  max: 5,
};

function isEffortLabel(label: string): boolean {
  return label.trim().toLowerCase() in EFFORT_ORDER;
}

function splitModelName(name: string): { base: string; variant: string } | null {
  const m = name.trim().match(/^(.+?)\s*\(([^()]+)\)$/);
  if (!m) return null;
  return { base: m[1].trim(), variant: m[2].trim() };
}

function groupModels(models: PickerModel[]): GroupedModel[] {
  const baseCounts = new Map<string, number>();
  for (const m of models) {
    if (m.provider !== 'acp') continue;
    const parsed = splitModelName(m.name);
    if (!parsed) continue;
    const k = `acp:${parsed.base.toLowerCase()}`;
    baseCounts.set(k, (baseCounts.get(k) ?? 0) + 1);
  }

  const out: GroupedModel[] = [];
  const byKey = new Map<string, GroupedModel>();

  for (const m of models) {
    const parsed = m.provider === 'acp' ? splitModelName(m.name) : null;
    const groupKey = parsed ? `acp:${parsed.base.toLowerCase()}` : null;

    if (parsed && groupKey && (baseCounts.get(groupKey) ?? 0) >= 2) {
      let entry = byKey.get(groupKey);
      if (!entry) {
        entry = {
          key: groupKey,
          name: parsed.base,
          provider: m.provider,
          description: m.description,
          defaultModelId: m.id,
          variants: [],
        };
        byKey.set(groupKey, entry);
        out.push(entry);
      }
      entry.variants.push({
        id: m.id,
        label: parsed.variant,
        name: m.name,
        description: m.description,
      });
    } else {
      out.push({
        key: m.id,
        name: m.name,
        provider: m.provider,
        description: m.description,
        defaultModelId: m.id,
        variants: [],
      });
    }
  }

  for (const entry of out) {
    if (entry.variants.length > 1 && entry.variants.every((v) => isEffortLabel(v.label))) {
      entry.variants.sort(
        (a, b) =>
          (EFFORT_ORDER[a.label.trim().toLowerCase()] ?? 99) -
          (EFFORT_ORDER[b.label.trim().toLowerCase()] ?? 99),
      );
    }
  }

  return out;
}

export function ModelPickerPopover({
  models,
  selectedModelId,
  onSelectModel,
  rightLabel = 'Mode',
  rightOptions = [],
  selectedRightId = '',
  onSelectRight,
  providerLabel = 'Antigravity',
  providerMark,
}: ModelPickerPopoverProps) {
  const { open, setOpen, ref } = usePopover();
  const [query, setQuery] = useState('');
  const [favs, setFavs] = useState<Set<string>>(() => loadFavorites());
  const [installedCLIs, setInstalledCLIs] = useState<Set<string>>(new Set());
  const searchRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    void api
      .listProviders()
      .then((res) => {
        if (!cancelled) {
          setInstalledCLIs(new Set((res.providers ?? []).filter((p) => p.installed).map((p) => p.id)));
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [open]);

  const groupedModels = useMemo(() => groupModels(models), [models]);

  const selectedGroup =
    groupedModels.find(
      (g) => g.defaultModelId === selectedModelId || g.variants.some((v) => v.id === selectedModelId),
    ) ?? groupedModels[0];

  const selectedVariant =
    selectedGroup && selectedGroup.variants.length > 0
      ? (selectedGroup.variants.find((v) => v.id === selectedModelId) ?? selectedGroup.variants[0])
      : undefined;

  const selectedRight = rightOptions.find((o) => o.id === selectedRightId);

  function selectGroup(entry: GroupedModel) {
    if (entry.variants.length === 0) {
      onSelectModel(entry.defaultModelId);
      if (rightOptions.length === 0) setOpen(false);
      return;
    }
    if (entry.key === selectedGroup?.key) return;
    const preferredLabel = selectedVariant?.label.trim().toLowerCase();
    const matched = preferredLabel
      ? entry.variants.find((v) => v.label.trim().toLowerCase() === preferredLabel)
      : undefined;
    onSelectModel(matched?.id ?? entry.defaultModelId);
  }

  useEffect(() => {
    if (open) searchRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key >= '1' && e.key <= '8') {
        const target = groupedModels[Number(e.key) - 1];
        if (target) {
          e.preventDefault();
          selectGroup(target);
        }
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [open, groupedModels, selectedGroup, selectedVariant, onSelectModel, rightOptions.length]);

  const isFavEntry = (entry: GroupedModel) =>
    favs.has(entry.key) ||
    favs.has(entry.defaultModelId) ||
    entry.variants.some((v) => favs.has(v.id));

  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const hit = (entry: GroupedModel) => {
      if (!q) return true;
      if (
        entry.name.toLowerCase().includes(q) ||
        entry.defaultModelId.toLowerCase().includes(q) ||
        (entry.description?.toLowerCase().includes(q) ?? false)
      ) {
        return true;
      }
      return entry.variants.some(
        (v) =>
          v.id.toLowerCase().includes(q) ||
          v.name.toLowerCase().includes(q) ||
          v.label.toLowerCase().includes(q) ||
          (v.description?.toLowerCase().includes(q) ?? false),
      );
    };
    const visible = groupedModels.filter(hit);
    return [
      { label: 'Favorites', items: visible.filter((m) => isFavEntry(m)) },
      {
        label: providerLabel,
        items: visible.filter((m) => m.provider === 'acp' && m.key !== 'omp-acp' && !isFavEntry(m)),
      },
      { label: 'OMP (Oh My Pi)', items: visible.filter((m) => m.key === 'omp-acp' && !isFavEntry(m)) },
      { label: 'Terminal', items: visible.filter((m) => m.provider === 'terminal' && !isFavEntry(m)) },
    ].filter((g) => g.items.length > 0);
  }, [groupedModels, query, favs, providerLabel]);

  function toggleFav(entry: GroupedModel) {
    setFavs((prev) => {
      const next = new Set(prev);
      const currentlyFav =
        next.has(entry.key) ||
        next.has(entry.defaultModelId) ||
        entry.variants.some((v) => next.has(v.id));
      if (currentlyFav) {
        next.delete(entry.key);
        next.delete(entry.defaultModelId);
        for (const v of entry.variants) next.delete(v.id);
      } else {
        next.add(entry.key);
      }
      saveFavorites(next);
      return next;
    });
  }

  const activeVariants = selectedGroup?.variants ?? [];
  const variantSectionLabel =
    activeVariants.length > 0 && activeVariants.every((v) => isEffortLabel(v.label))
      ? 'Thinking'
      : 'Variant';
  const hasExtraRight = rightOptions.length > 0 && Boolean(onSelectRight);
  const hasRightPanel = activeVariants.length > 0 || hasExtraRight;

  return (
    <div ref={ref} className="relative">
      <Button variant="ghost" size="xs" onClick={() => setOpen((v) => !v)} className="max-w-[240px] text-foreground/90">
        <ProviderMark provider={selectedGroup?.provider} mark={selectedGroup?.key === 'omp-acp' ? 'Om' : providerMark} />
        <span className="truncate">
          {selectedGroup ? shortName(selectedGroup.name) : 'Select model'}
          {selectedVariant && <span className="text-muted-foreground"> · {selectedVariant.label}</span>}
          {selectedRight && <span className="text-muted-foreground"> · {selectedRight.name}</span>}
        </span>
        <ChevronDown className="size-3 text-muted-foreground" />
      </Button>

      {open && (
        <div
          className={cn(
            'absolute bottom-full left-0 z-50 mb-2 flex overflow-hidden rounded-lg border border-border bg-popover text-popover-foreground shadow-lg',
            hasRightPanel ? 'w-[min(460px,calc(100vw-2rem))]' : 'w-[min(320px,calc(100vw-2rem))]',
          )}
        >
          <div className="flex min-w-0 flex-1 flex-col">
            <div className="flex h-9 items-center gap-2 border-b border-border px-3">
              <Search className="size-3.5 shrink-0 text-muted-foreground" />
              <input
                ref={searchRef}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="Search models…"
                className="w-full bg-transparent text-xs outline-none placeholder:text-muted-foreground"
              />
            </div>

            <div className="max-h-[300px] overflow-y-auto p-1">
              {groups.length === 0 && (
                <p className="px-2 py-6 text-center text-xs text-muted-foreground">No matching models.</p>
              )}
              {groups.map((g) => (
                <div key={g.label} className="mb-1">
                  <div className="px-2 py-1.5 text-[11px] font-medium text-muted-foreground">{g.label}</div>
                  {g.items.map((entry) => {
                    const active = entry.key === selectedGroup?.key;
                    const idx = groupedModels.indexOf(entry);
                    const isFav = isFavEntry(entry);
                    return (
                      <div
                        key={entry.key}
                        className={cn(
                          'group flex h-8 items-center gap-2 rounded-md px-2 text-xs',
                          active ? 'bg-accent text-accent-foreground' : 'hover:bg-accent/60',
                        )}
                      >
                        <button
                          type="button"
                          onClick={() => selectGroup(entry)}
                          title={entry.description}
                          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
                        >
                          <ProviderMark provider={entry.provider} mark={entry.key === 'omp-acp' ? 'Om' : providerMark} />
                          <span className="truncate">{entry.name}</span>
                          {active && <Check className="size-3.5 shrink-0" />}
                        </button>
                        <button
                          type="button"
                          onClick={() => toggleFav(entry)}
                          title={isFav ? 'Remove favorite' : 'Add favorite'}
                          className={cn(
                            'cursor-pointer text-muted-foreground hover:text-foreground',
                            isFav ? 'opacity-100' : 'opacity-0 group-hover:opacity-100',
                          )}
                        >
                          <Star className={cn('size-3', isFav && 'fill-current text-warning')} />
                        </button>
                        {idx < 8 && <Kbd className="h-4 text-[9px]">^{idx + 1}</Kbd>}
                      </div>
                    );
                  })}
                </div>
              ))}

              {!query && (
                <div className="mb-1">
                  <div className="px-2 py-1.5 text-[11px] font-medium text-muted-foreground">CLI providers</div>
                  {UPCOMING_PROVIDERS.map((p) => {
                    const installed = installedCLIs.has(p.id);
                    return (
                      <button
                        key={p.id}
                        type="button"
                        disabled={!installed}
                        title={installed ? `Launch ${p.name} in terminal` : `${p.name} CLI not found on PATH`}
                        onClick={() => {
                          onSelectModel(p.id);
                          setOpen(false);
                        }}
                        className={cn(
                          'flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-xs',
                          installed
                            ? 'cursor-pointer text-popover-foreground hover:bg-accent/60'
                            : 'cursor-not-allowed text-muted-foreground opacity-60',
                        )}
                      >
                        <ProviderMark mark={p.mark} />
                        <span className="truncate">{p.name}</span>
                        <span className="ml-auto text-[10px] text-muted-foreground">
                          {installed ? 'CLI' : 'Not installed'}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          </div>

          {hasRightPanel && (
            <div className="flex w-[150px] shrink-0 flex-col border-l border-border">
              {activeVariants.length > 0 && (
                <>
                  <div className="flex h-9 items-center border-b border-border px-3 text-[11px] font-medium text-muted-foreground">
                    {variantSectionLabel}
                  </div>
                  <div className="overflow-y-auto p-1">
                    {activeVariants.map((variant) => {
                      const active = variant.id === selectedVariant?.id;
                      return (
                        <button
                          key={variant.id}
                          type="button"
                          onClick={() => onSelectModel(variant.id)}
                          title={variant.description ?? variant.name}
                          className={cn(
                            'flex h-8 w-full cursor-pointer items-center justify-between rounded-md px-2 text-xs',
                            active ? 'bg-accent text-accent-foreground' : 'hover:bg-accent/60',
                          )}
                        >
                          <span className="truncate">{variant.label}</span>
                          {active && <Check className="size-3.5 shrink-0" />}
                        </button>
                      );
                    })}
                  </div>
                </>
              )}

              {hasExtraRight && onSelectRight && (
                <>
                  <div
                    className={cn(
                      'flex h-9 items-center border-b border-border px-3 text-[11px] font-medium text-muted-foreground',
                      activeVariants.length > 0 && 'border-t',
                    )}
                  >
                    {rightLabel}
                  </div>
                  <div className="flex-1 overflow-y-auto p-1">
                    {rightOptions.map((opt) => {
                      const active = opt.id === selectedRightId;
                      return (
                        <button
                          key={opt.id}
                          type="button"
                          onClick={() => onSelectRight(opt.id)}
                          title={opt.description}
                          className={cn(
                            'flex h-8 w-full cursor-pointer items-center justify-between rounded-md px-2 text-xs',
                            active ? 'bg-accent text-accent-foreground' : 'hover:bg-accent/60',
                          )}
                        >
                          <span className="truncate">{opt.name}</span>
                          {active && <Check className="size-3.5 shrink-0" />}
                        </button>
                      );
                    })}
                  </div>
                </>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
