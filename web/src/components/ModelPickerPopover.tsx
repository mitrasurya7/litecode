import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Search, SquareTerminal, Star } from 'lucide-react';
import antigravityIcon from '../assets/antigravity.png';
import claudeIcon from '../assets/claude.png';
import codexIcon from '../assets/codex.png';
import ompIcon from '../assets/omp.png';
import { cn, usePopover } from '../lib/utils';
import type { ACPOption, ProviderInfo } from '../types/api';
import { Button } from './ui/button';
import { Kbd } from './ui/input';

export interface PickerModel {
  id: string;
  name: string;
  provider: 'acp' | 'terminal' | 'cli';
  description?: string;
  group?: string;
  mark?: string;
  command?: string;
  installed?: boolean;
  isModel?: boolean;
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

const TERMINAL_MODELS: PickerModel[] = [
  { id: 'agy-tui', name: 'agy Terminal', provider: 'terminal', group: 'Terminal', command: 'agy', description: 'Interactive CLI' },
  { id: 'shell', name: 'Shell (sh)', provider: 'terminal', group: 'Terminal', command: 'sh', description: 'Isolated worktree shell' },
];

export function buildLaunchModels(
  acpModels: ACPOption[],
  providers: ProviderInfo[],
  codexModels: ACPOption[] = [],
): PickerModel[] {
  const primaryAcp: PickerModel[] =
    acpModels.length > 0
      ? acpModels.map((m) => ({
          id: m.id,
          name: m.name,
          provider: 'acp',
          description: m.description,
        }))
      : [
          {
            id: 'agy-acp',
            name: 'agy ACP',
            provider: 'acp',
            command: 'agy acp --stdio',
            description: 'Native Google ACP chat',
          },
        ];

  const extraAcp: PickerModel[] = providers
    .filter((p) => p.kind === 'acp' && p.id !== 'agy')
    .flatMap((p) => {
      if (p.id === 'codex' && codexModels.length > 0) {
        return codexModels.map((m) => ({
          id: m.id,
          name: m.name,
          provider: 'acp' as const,
          group: p.name,
          mark: p.mark,
          command: p.launch_cmd,
          installed: p.installed,
          isModel: true,
          description: p.installed
            ? m.description || `${p.name} built-in chat`
            : `${p.command} CLI not found on PATH`,
        }));
      }
      const isBuiltIn = /\b(app-server|stream-json)\b/.test(p.launch_cmd);
      return [
        {
          id: p.id,
          name: isBuiltIn
            ? p.name
            : p.name.includes('ACP')
              ? p.name
              : `${p.name.split(/\s+/)[0]} ACP`,
          provider: 'acp' as const,
          group: p.name,
          mark: p.mark,
          command: p.launch_cmd,
          installed: p.installed,
          description: p.installed
            ? isBuiltIn
              ? `${p.name} built-in chat`
              : `${p.name} native ACP chat`
            : `${p.command} CLI not found on PATH`,
        },
      ];
    });

  const cliProviders: PickerModel[] = providers
    .filter((p) => p.kind === 'cli')
    .map((p) => ({
      id: p.id,
      name: p.name,
      provider: 'cli',
      group: 'CLI providers',
      mark: p.mark,
      command: p.launch_cmd,
      installed: p.installed,
      description: p.installed ? `Launch ${p.name} in terminal` : `${p.command} CLI not found on PATH`,
    }));

  return [...primaryAcp, ...extraAcp, ...TERMINAL_MODELS, ...cliProviders];
}

export function resolveLaunchCommand(model: PickerModel | undefined, sandbox: boolean): string {
  const base = model?.command?.trim() || 'agy acp --stdio';
  if (/^agy(\s|$)/.test(base) && sandbox && !/\s--sandbox(\s|$)/.test(base)) {
    return `${base} --sandbox`;
  }
  return base;
}

export function inferModelIdFromCommand(
  agentCommand: string,
  models: PickerModel[],
  defaultModelId = '',
): string {
  const cmd = agentCommand.trim().toLowerCase();
  const bin = cmd.split(/\s+/)[0]?.split('/').pop() ?? '';
  if (bin === 'sh' || bin === 'bash' || bin === 'zsh') return 'shell';
  if (bin === 'agy' && !/\bacp\b/.test(cmd)) return 'agy-tui';
  const matched = models.find((m) => {
    if (!m.command || m.installed === false) return false;
    const mBin = m.command.trim().toLowerCase().split(/\s+/)[0]?.split('/').pop() ?? '';
    return mBin === bin && mBin !== 'agy';
  });
  if (matched) return matched.id;
  if (defaultModelId && models.some((m) => m.id === defaultModelId && m.installed !== false)) {
    return defaultModelId;
  }
  return models.find((m) => m.installed !== false)?.id ?? models[0]?.id ?? 'agy-acp';
}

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

export function ProviderMark({ provider, mark }: { provider?: 'acp' | 'terminal' | 'cli'; mark?: string }) {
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
  provider: 'acp' | 'terminal' | 'cli';
  group?: string;
  mark?: string;
  installed?: boolean;
  description?: string;
  defaultModelId: string;
  variants: ModelVariant[];
}

const EFFORT_ORDER: Record<string, number> = {
  none: -1,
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
  ultra: 6,
  persistent: 7,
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
    const k = `${m.group ?? 'acp'}:${parsed.base.toLowerCase()}`;
    baseCounts.set(k, (baseCounts.get(k) ?? 0) + 1);
  }

  const out: GroupedModel[] = [];
  const byKey = new Map<string, GroupedModel>();

  for (const m of models) {
    const parsed = m.provider === 'acp' ? splitModelName(m.name) : null;
    const groupKey = parsed ? `${m.group ?? 'acp'}:${parsed.base.toLowerCase()}` : null;

    if (parsed && groupKey && (baseCounts.get(groupKey) ?? 0) >= 2) {
      let entry = byKey.get(groupKey);
      if (!entry) {
        entry = {
          key: groupKey,
          name: parsed.base,
          provider: m.provider,
          group: m.group,
          mark: m.mark,
          installed: m.installed,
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
        group: m.group,
        mark: m.mark,
        installed: m.installed,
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
  const searchRef = useRef<HTMLInputElement | null>(null);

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
    if (entry.installed === false) return;
    if (entry.variants.length === 0) {
      onSelectModel(entry.defaultModelId);
      if (rightOptions.length === 0 || entry.provider !== 'acp' || Boolean(entry.group)) setOpen(false);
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
        if (target && target.installed !== false) {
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
    const favItems = visible.filter((m) => m.installed !== false && isFavEntry(m));
    const bucketOrder: string[] = [];
    const buckets = new Map<string, GroupedModel[]>();
    for (const m of visible) {
      if (m.installed !== false && isFavEntry(m)) continue;
      const label =
        m.group ??
        (m.provider === 'terminal' ? 'Terminal' : m.provider === 'cli' ? 'CLI providers' : providerLabel);
      let list = buckets.get(label);
      if (!list) {
        list = [];
        buckets.set(label, list);
        bucketOrder.push(label);
      }
      list.push(m);
    }
    const out: { label: string; items: GroupedModel[] }[] = [];
    if (favItems.length > 0) out.push({ label: 'Favorites', items: favItems });
    for (const label of bucketOrder) {
      const items = buckets.get(label);
      if (items && items.length > 0) out.push({ label, items });
    }
    return out;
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
        <ProviderMark provider={selectedGroup?.provider} mark={selectedGroup?.mark ?? providerMark} />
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
                    const installed = entry.installed !== false;
                    const active = installed && entry.key === selectedGroup?.key;
                    const idx = groupedModels.indexOf(entry);
                    const isFav = isFavEntry(entry);
                    return (
                      <div
                        key={entry.key}
                        className={cn(
                          'group flex h-8 items-center gap-2 rounded-md px-2 text-xs',
                          !installed
                            ? 'text-muted-foreground opacity-60'
                            : active
                              ? 'bg-accent text-accent-foreground'
                              : 'hover:bg-accent/60',
                        )}
                      >
                        <button
                          type="button"
                          disabled={!installed}
                          onClick={() => selectGroup(entry)}
                          title={entry.description}
                          className={cn(
                            'flex min-w-0 flex-1 items-center gap-2 text-left',
                            installed ? 'cursor-pointer' : 'cursor-not-allowed',
                          )}
                        >
                          <ProviderMark provider={entry.provider} mark={entry.mark ?? providerMark} />
                          <span className="truncate">{entry.name}</span>
                          {active && <Check className="size-3.5 shrink-0" />}
                        </button>
                        {!installed ? (
                          <span className="ml-auto shrink-0 text-[10px] text-muted-foreground">Not installed</span>
                        ) : (
                          <>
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
                            {entry.provider === 'cli' ? (
                              <span className="shrink-0 text-[10px] text-muted-foreground">CLI</span>
                            ) : (
                              idx < 8 && <Kbd className="h-4 text-[9px]">^{idx + 1}</Kbd>
                            )}
                          </>
                        )}
                      </div>
                    );
                  })}
                </div>
              ))}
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
