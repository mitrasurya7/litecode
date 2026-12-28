import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronRight, ChevronUp, Plus, Search, SquareTerminal, Star } from 'lucide-react';
import antigravityIcon from '../assets/antigravity.png';
import claudeIcon from '../assets/claude.png';
import codexIcon from '../assets/codex.png';
import ompIcon from '../assets/omp.png';
import { fetchAppSettings, saveAppSetting } from '../lib/prefs';
import { cn, usePopover } from '../lib/utils';
import type { ACPOption, PermissionMode, ProviderInfo } from '../types/api';
import { PERMISSION_OPTIONS } from './PermissionPickerPopover';
import { Kbd } from './ui/input';

export interface PickerModel {
  id: string;
  rawModelId?: string;
  name: string;
  provider: 'acp' | 'terminal' | 'cli';
  providerId?: string;
  cliCommand?: string;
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
  permissionMode?: PermissionMode;
  onPermissionModeChange?: (mode: PermissionMode) => void;
  onOpenProviderSetup?: () => void;
  disabled?: boolean;
}

const TERMINAL_MODELS: PickerModel[] = [
  {
    id: 'agy-tui',
    name: 'agy Terminal',
    provider: 'terminal',
    providerId: 'terminal',
    cliCommand: 'agy',
    group: 'Terminal',
    command: 'agy',
    description: 'Interactive CLI',
  },
  {
    id: 'shell',
    name: 'Shell (sh)',
    provider: 'terminal',
    providerId: 'terminal',
    cliCommand: 'sh',
    group: 'Terminal',
    command: 'sh',
    description: 'Isolated worktree shell',
  },
];

export function buildLaunchModels(
  acpModels: ACPOption[],
  providers: ProviderInfo[],
  codexModels: ACPOption[] = [],
  providerModels: Record<string, ACPOption[]> = {},
  opts?: { includeTerminal?: boolean },
): PickerModel[] {
  const agyInfo = providers.find((p) => p.id === 'agy');
  const agyInstalled = agyInfo ? agyInfo.installed : true;
  const agyCmd = agyInfo?.launch_cmd || 'agy acp --stdio';

  const primaryAcp: PickerModel[] =
    agyInstalled && acpModels.length > 0
      ? acpModels.map((m) => ({
          id: m.id,
          rawModelId: m.id,
          name: m.name,
          provider: 'acp',
          providerId: 'agy',
          cliCommand: 'agy',
          group: 'Antigravity',
          installed: true,
          isModel: true,
          description: m.description,
        }))
      : [
          {
            id: 'agy-acp',
            name: 'Antigravity ACP',
            provider: 'acp',
            providerId: 'agy',
            cliCommand: 'agy',
            group: 'Antigravity',
            command: agyCmd,
            installed: agyInstalled,
            description: agyInstalled ? 'Native Google ACP chat' : 'agy CLI not found on PATH',
          },
        ];

  const extraAcp: PickerModel[] = providers
    .filter((p) => p.kind === 'acp' && p.id !== 'agy')
    .flatMap((p) => {
      const dynModels = p.id === 'codex' ? codexModels : (providerModels[p.id] ?? []);
      if (p.installed && dynModels.length > 0) {
        return dynModels.map((m) => ({
          id: p.id === 'codex' ? m.id : `${p.id}/${m.id}`,
          rawModelId: m.id,
          name: m.name,
          provider: 'acp' as const,
          providerId: p.id,
          cliCommand: p.command,
          group: p.name,
          mark: p.mark,
          command: p.launch_cmd,
          installed: true,
          isModel: true,
          description: m.description || `${p.name} built-in chat`,
        }));
      }
      const isBuiltIn = /\b(app-server|stream-json)\b|^openai-api:/.test(p.launch_cmd);
      return [
        {
          id: p.id,
          name: isBuiltIn
            ? p.name
            : p.name.includes('ACP')
              ? p.name
              : `${p.name.split(/\s+/)[0]} ACP`,
          provider: 'acp' as const,
          providerId: p.id,
          cliCommand: p.command,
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

  if (opts?.includeTerminal === false) {
    return [...primaryAcp, ...extraAcp];
  }

  const cliProviders: PickerModel[] = providers
    .filter((p) => p.kind === 'cli')
    .map((p) => ({
      id: p.id,
      name: p.name,
      provider: 'cli',
      providerId: p.id,
      cliCommand: p.command,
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

export function detectProviderIdFromCommand(agentCommand: string): string {
  const trimmed = agentCommand.trim();
  if (trimmed.startsWith('openai-api:')) {
    return 'custom:' + trimmed.slice('openai-api:'.length);
  }
  const cmd = trimmed.toLowerCase();
  const bin = cmd.split(/\s+/)[0]?.split('/').pop() ?? '';
  if (bin === 'sh' || bin === 'bash' || bin === 'zsh') return 'terminal';
  if (bin === 'agy' && !/\bacp\b/.test(cmd)) return 'terminal';
  if (bin === 'codex') return 'codex';
  if (bin === 'claude') return 'claude';
  if (bin === 'opencode') return 'opencode';
  if (bin === 'omp') return 'omp';
  return 'agy';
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
  const providerId = detectProviderIdFromCommand(agentCommand);
  if (defaultModelId) {
    const def = models.find((m) => m.id === defaultModelId && m.installed !== false);
    if (def && (!def.providerId || def.providerId === providerId)) return def.id;
  }
  const matched = models.find((m) => m.installed !== false && m.providerId === providerId);
  if (matched) return matched.id;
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
  const list = Array.from(favs);
  try {
    localStorage.setItem('litecode:fav-models', JSON.stringify(list));
  } catch {
    // ignore storage errors
  }
  saveAppSetting('fav_models', list);
}

function shortName(name: string): string {
  return name.replace(/^Gemini\s+/i, '').trim() || name;
}

export function formatModelHandoffLabel(name: string): string {
  const parsed = splitModelName(name);
  return shortName(parsed ? parsed.base : name);
}

function formatVariantLabel(label: string): string {
  if (label.trim().toLowerCase() === 'xhigh') return 'Extra High';
  return label;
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

/** Returns the bundled PNG icon URL for a known provider mark, if any. */
export function providerIconSrc(mark?: string): string | undefined {
  if (!mark) return antigravityIcon;
  if (mark === 'Cl') return claudeIcon;
  if (mark === 'Cx') return codexIcon;
  if (mark === 'Om') return ompIcon;
  return undefined;
}

export function ProviderMark({
  provider,
  mark,
  className,
}: {
  provider?: 'acp' | 'terminal' | 'cli';
  mark?: string;
  className?: string;
}) {
  if (provider === 'terminal') {
    return <SquareTerminal className={cn('size-3.5 shrink-0 text-muted-foreground', className)} />;
  }
  const iconSrc = providerIconSrc(mark);
  if (iconSrc) {
    return (
      <img
        src={iconSrc}
        alt=""
        aria-hidden="true"
        draggable={false}
        className={cn(
          'size-3.5 shrink-0 select-none object-contain',
          mark === 'Cx' && 'dark:invert',
          mark === 'Om' && 'rounded-[3px]',
          className,
        )}
      />
    );
  }
  if (mark === 'Oc') {
    return (
      <svg
        viewBox="0 0 240 300"
        fill="none"
        className={cn('size-3.5 shrink-0', className)}
        aria-hidden="true"
      >
        <path d="M180 240H60V120H180V240Z" fill="#4B4B4B" />
        <path d="M180 60H60V240H180V60ZM240 300H0V0H240V300Z" fill="#EEEEEE" />
      </svg>
    );
  }
  return (
    <span
      className={cn(
        'inline-flex size-3.5 shrink-0 items-center justify-center rounded-[3px] bg-foreground/90 text-[8px] font-bold leading-none text-background',
        className,
      )}
    >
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
  providerId: string;
  cliCommand?: string;
  group?: string;
  mark?: string;
  installed?: boolean;
  description?: string;
  defaultModelId: string;
  variants: ModelVariant[];
}

interface ProviderBucket {
  id: string;
  label: string;
  provider: 'acp' | 'terminal' | 'cli';
  mark?: string;
  cliCommand?: string;
  installed: boolean;
  items: GroupedModel[];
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

const RAIL_PROVIDER_ORDER: Record<string, number> = {
  codex: 0,
  claude: 1,
  opencode: 2,
  agy: 3,
  omp: 4,
  terminal: 5,
};

const FAVORITES_TAB = '__favorites__';

function isEffortLabel(label: string): boolean {
  return label.trim().toLowerCase() in EFFORT_ORDER;
}

function splitModelName(name: string): { base: string; variant: string } | null {
  const m = name.trim().match(/^(.+?)\s*\(([^()]+)\)$/);
  if (!m) return null;
  // Don't treat provider names like "Antigravity (agy)" or "OMP (Oh My Pi)" or "Shell (sh)" as model variants.
  const variantLower = m[2].trim().toLowerCase();
  if (variantLower === 'agy' || variantLower === 'oh my pi' || variantLower === 'sh') {
    return null;
  }
  return { base: m[1].trim(), variant: m[2].trim() };
}

function resolveBucketId(m: PickerModel, fallbackMark?: string): string {
  if (m.providerId) return m.providerId;
  if (m.provider === 'terminal') return 'terminal';
  if (m.provider === 'cli') return 'cli';
  const mk = m.mark ?? fallbackMark;
  if (mk === 'Cx') return 'codex';
  if (mk === 'Cl') return 'claude';
  if (mk === 'Oc') return 'opencode';
  if (mk === 'Om') return 'omp';
  return 'agy';
}

function groupModels(models: PickerModel[], fallbackMark?: string): GroupedModel[] {
  const baseCounts = new Map<string, number>();
  for (const m of models) {
    if (m.provider !== 'acp') continue;
    const parsed = splitModelName(m.name);
    if (!parsed) continue;
    const bId = resolveBucketId(m, fallbackMark);
    const k = `${bId}:${parsed.base.toLowerCase()}`;
    baseCounts.set(k, (baseCounts.get(k) ?? 0) + 1);
  }

  const out: GroupedModel[] = [];
  const byKey = new Map<string, GroupedModel>();

  for (const m of models) {
    const bId = resolveBucketId(m, fallbackMark);
    const parsed = m.provider === 'acp' ? splitModelName(m.name) : null;
    const groupKey = parsed ? `${bId}:${parsed.base.toLowerCase()}` : null;

    if (parsed && groupKey && (baseCounts.get(groupKey) ?? 0) >= 2) {
      let entry = byKey.get(groupKey);
      if (!entry) {
        entry = {
          key: groupKey,
          name: parsed.base,
          provider: m.provider,
          providerId: bId,
          cliCommand: m.cliCommand,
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
        providerId: bId,
        cliCommand: m.cliCommand,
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
  permissionMode,
  onPermissionModeChange,
  onOpenProviderSetup,
  disabled,
}: ModelPickerPopoverProps) {
  const { open, setOpen, ref } = usePopover();
  const [query, setQuery] = useState('');
  const [activeTab, setActiveTab] = useState<string>('');
  const [permMenuOpen, setPermMenuOpen] = useState(false);
  const [rightMenuOpen, setRightMenuOpen] = useState(false);
  const [favs, setFavs] = useState<Set<string>>(() => loadFavorites());
  const favsDirtyRef = useRef(false);
  const searchRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    let cancelled = false;
    void fetchAppSettings().then((settings) => {
      if (cancelled || favsDirtyRef.current) return;
      if (Array.isArray(settings.fav_models)) {
        const list = settings.fav_models.filter((v): v is string => typeof v === 'string');
        try {
          localStorage.setItem('litecode:fav-models', JSON.stringify(list));
        } catch {
          // ignore storage errors
        }
        setFavs(new Set(list));
      } else {
        const local = loadFavorites();
        if (local.size > 0) saveAppSetting('fav_models', Array.from(local));
      }
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const groupedModels = useMemo(
    () => groupModels(models, providerMark),
    [models, providerMark],
  );

  const selectedGroup =
    groupedModels.find(
      (g) => g.defaultModelId === selectedModelId || g.variants.some((v) => v.id === selectedModelId),
    ) ??
    groupedModels.find((g) => g.installed !== false) ??
    groupedModels[0];

  const selectedVariant =
    selectedGroup && selectedGroup.variants.length > 0
      ? (selectedGroup.variants.find((v) => v.id === selectedModelId) ?? selectedGroup.variants[0])
      : undefined;

  const selectedRight = rightOptions.find((o) => o.id === selectedRightId);

  const providerBuckets = useMemo<ProviderBucket[]>(() => {
    const map = new Map<string, ProviderBucket>();
    for (const entry of groupedModels) {
      let bucket = map.get(entry.providerId);
      if (!bucket) {
        const label =
          entry.group ??
          (entry.provider === 'terminal'
            ? 'Terminal'
            : entry.provider === 'cli'
              ? 'CLI providers'
              : providerLabel);
        bucket = {
          id: entry.providerId,
          label,
          provider: entry.provider,
          mark: entry.mark ?? (entry.providerId === 'agy' ? providerMark : undefined),
          cliCommand: entry.cliCommand,
          installed: false,
          items: [],
        };
        map.set(entry.providerId, bucket);
      }
      if (entry.installed !== false) bucket.installed = true;
      if (!bucket.cliCommand && entry.cliCommand) bucket.cliCommand = entry.cliCommand;
      bucket.items.push(entry);
    }
    return Array.from(map.values()).sort((a, b) => {
      const oa = RAIL_PROVIDER_ORDER[a.id] ?? 50;
      const ob = RAIL_PROVIDER_ORDER[b.id] ?? 50;
      return oa - ob;
    });
  }, [groupedModels, providerLabel, providerMark]);

  useEffect(() => {
    if (open) {
      setQuery('');
      setPermMenuOpen(false);
      setRightMenuOpen(false);
      setActiveTab(selectedGroup?.providerId ?? providerBuckets[0]?.id ?? FAVORITES_TAB);
      requestAnimationFrame(() => searchRef.current?.focus());
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const isFavEntry = (entry: GroupedModel) =>
    favs.has(entry.key) ||
    favs.has(entry.defaultModelId) ||
    entry.variants.some((v) => favs.has(v.id));

  const effectiveTab =
    activeTab === FAVORITES_TAB || providerBuckets.some((b) => b.id === activeTab)
      ? activeTab
      : (selectedGroup?.providerId ?? providerBuckets[0]?.id ?? FAVORITES_TAB);

  const activeBucket =
    effectiveTab === FAVORITES_TAB
      ? undefined
      : providerBuckets.find((b) => b.id === effectiveTab);

  const visibleItems = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (q) {
      return groupedModels.filter((entry) => {
        if (entry.installed === false) return false;
        if (
          entry.name.toLowerCase().includes(q) ||
          entry.defaultModelId.toLowerCase().includes(q) ||
          (entry.group?.toLowerCase().includes(q) ?? false) ||
          (entry.description?.toLowerCase().includes(q) ?? false)
        ) {
          return true;
        }
        return entry.variants.some(
          (v) =>
            v.id.toLowerCase().includes(q) ||
            v.name.toLowerCase().includes(q) ||
            v.label.toLowerCase().includes(q) ||
            formatVariantLabel(v.label).toLowerCase().includes(q) ||
            (v.description?.toLowerCase().includes(q) ?? false),
        );
      });
    }
    if (effectiveTab === FAVORITES_TAB) {
      return groupedModels.filter((m) => m.installed !== false && isFavEntry(m));
    }
    return (activeBucket?.items ?? []).filter((m) => m.installed !== false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [groupedModels, query, effectiveTab, activeBucket, favs]);

  function selectGroup(entry: GroupedModel) {
    if (entry.installed === false) return;
    setActiveTab(entry.providerId);
    if (entry.variants.length === 0) {
      onSelectModel(entry.defaultModelId);
      if (rightOptions.length === 0 || entry.provider !== 'acp') setOpen(false);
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
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key >= '1' && e.key <= '8') {
        const target = visibleItems[Number(e.key) - 1];
        if (target && target.installed !== false) {
          e.preventDefault();
          selectGroup(target);
        }
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, visibleItems, selectedGroup, selectedVariant, onSelectModel, rightOptions.length]);

  function toggleFav(entry: GroupedModel) {
    favsDirtyRef.current = true;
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
      ? 'Reasoning'
      : 'Variant';
  const hasExtraRight = rightOptions.length > 0 && Boolean(onSelectRight);
  const hasRightPanel = activeVariants.length > 0 || hasExtraRight;
  const hasFooter = Boolean(permissionMode && onPermissionModeChange);
  const activePerm =
    PERMISSION_OPTIONS.find((o) => o.id === permissionMode) ?? PERMISSION_OPTIONS[0];
  const ActivePermIcon = activePerm.Icon;
  const showItemProviderMark = Boolean(query.trim()) || effectiveTab === FAVORITES_TAB;

  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        disabled={disabled}
        onClick={() => setOpen((v) => !v)}
        aria-haspopup="dialog"
        aria-expanded={open}
        className={cn(
          'inline-flex h-7 max-w-[260px] cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/65 px-2.5 text-xs transition-colors hover:bg-secondary disabled:cursor-not-allowed disabled:opacity-50',
          open && 'bg-secondary ring-1 ring-border',
        )}
      >
        <ProviderMark provider={selectedGroup?.provider} mark={selectedGroup?.mark ?? providerMark} />
        <span className="truncate font-medium text-foreground">
          {selectedGroup ? shortName(selectedGroup.name) : 'Select model'}
          {selectedVariant && (
            <span className="font-normal text-muted-foreground">
              {' '}
              {formatVariantLabel(selectedVariant.label)}
            </span>
          )}
          {!selectedVariant && selectedRight && (
            <span className="font-normal text-muted-foreground"> {selectedRight.name}</span>
          )}
        </span>
      </button>

      {open && (
        <div
          role="dialog"
          aria-label="Select AI model"
          className={cn(
            'absolute bottom-full left-0 z-50 mb-2 flex flex-col overflow-hidden rounded-xl border border-border bg-popover text-popover-foreground shadow-2xl',
            hasRightPanel
              ? 'w-[min(520px,calc(100vw-2rem))]'
              : 'w-[min(360px,calc(100vw-2rem))]',
          )}
        >
          <div className="flex h-[304px] min-h-0">
            {/* Left vertical provider rail */}
            <div
              role="tablist"
              aria-label="AI providers"
              className="flex w-11 shrink-0 flex-col items-center gap-1 border-r border-border bg-card/30 py-2"
            >
              <button
                type="button"
                role="tab"
                aria-selected={effectiveTab === FAVORITES_TAB && !query.trim()}
                title="Favorites"
                onClick={() => {
                  setQuery('');
                  setActiveTab(FAVORITES_TAB);
                }}
                className={cn(
                  'relative flex size-8 cursor-pointer items-center justify-center rounded-lg transition-colors',
                  effectiveTab === FAVORITES_TAB && !query.trim()
                    ? 'bg-accent text-foreground before:absolute before:-left-1.5 before:top-1.5 before:bottom-1.5 before:w-[2.5px] before:rounded-r before:bg-primary'
                    : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground',
                )}
              >
                <Star
                  className={cn(
                    'size-4',
                    effectiveTab === FAVORITES_TAB && !query.trim() && 'fill-current',
                  )}
                />
              </button>

              {providerBuckets.map((bucket) => {
                const isTabActive = effectiveTab === bucket.id && !query.trim();
                return (
                  <button
                    key={bucket.id}
                    type="button"
                    role="tab"
                    aria-selected={isTabActive}
                    title={bucket.installed ? bucket.label : `${bucket.label} (not installed)`}
                    onClick={() => {
                      setQuery('');
                      setActiveTab(bucket.id);
                    }}
                    className={cn(
                      'relative flex size-8 cursor-pointer items-center justify-center rounded-lg transition-colors',
                      isTabActive
                        ? 'bg-accent text-foreground before:absolute before:-left-1.5 before:top-1.5 before:bottom-1.5 before:w-[2.5px] before:rounded-r before:bg-primary'
                        : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground',
                      !bucket.installed && !isTabActive && 'opacity-55 hover:opacity-90',
                    )}
                  >
                    <ProviderMark
                      provider={bucket.provider}
                      mark={bucket.mark}
                      className="size-4"
                    />
                  </button>
                );
              })}

              {onOpenProviderSetup && (
                <button
                  type="button"
                  title="Configure providers & accounts"
                  aria-label="Configure providers & accounts"
                  onClick={() => {
                    setOpen(false);
                    onOpenProviderSetup();
                  }}
                  className="mt-auto flex size-8 cursor-pointer items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-accent/60 hover:text-foreground"
                >
                  <Plus className="size-4" />
                </button>
              )}
            </div>

            {/* Middle column: search + model list / provider setup state */}
            <div className="flex min-w-0 flex-1 flex-col">
              <div className="flex h-10 shrink-0 items-center gap-2 border-b border-border px-3">
                <Search className="size-3.5 shrink-0 text-muted-foreground" />
                <input
                  ref={searchRef}
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="Search models..."
                  className="w-full bg-transparent text-xs outline-none placeholder:text-muted-foreground"
                />
              </div>

              <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
                {!query.trim() && activeBucket && !activeBucket.installed ? (
                  <div className="px-2.5 py-2 text-xs leading-relaxed">
                    <p className="text-muted-foreground">
                      {activeBucket.label} CLI (&lsquo;{activeBucket.cliCommand || activeBucket.id}&rsquo;) was not found on PATH.
                    </p>
                    {onOpenProviderSetup && (
                      <button
                        type="button"
                        onClick={() => {
                          setOpen(false);
                          onOpenProviderSetup();
                        }}
                        className="mt-1.5 cursor-pointer font-medium text-foreground hover:underline"
                      >
                        Open provider setup
                      </button>
                    )}
                  </div>
                ) : visibleItems.length === 0 ? (
                  <p className="px-3 py-8 text-center text-xs text-muted-foreground">
                    {effectiveTab === FAVORITES_TAB && !query.trim()
                      ? 'No favorite models yet. Star a model to pin it here.'
                      : 'No matching models.'}
                  </p>
                ) : (
                  <div className="space-y-0.5">
                    {visibleItems.map((entry, idx) => {
                      const active = entry.key === selectedGroup?.key;
                      const isFav = isFavEntry(entry);
                      return (
                        <div
                          key={entry.key}
                          className={cn(
                            'group flex h-8 items-center gap-2 rounded-md px-2.5 text-xs transition-colors',
                            active
                              ? 'bg-accent text-accent-foreground'
                              : 'hover:bg-accent/60',
                          )}
                        >
                          <button
                            type="button"
                            onClick={() => selectGroup(entry)}
                            title={entry.description}
                            className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
                          >
                            {showItemProviderMark && (
                              <ProviderMark
                                provider={entry.provider}
                                mark={entry.mark ?? (entry.providerId === 'agy' ? providerMark : undefined)}
                              />
                            )}
                            <span className="truncate">{shortName(entry.name)}</span>
                            {active && <Check className="ml-auto size-3.5 shrink-0" />}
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
                          {entry.provider === 'cli' ? (
                            <span className="shrink-0 text-[10px] text-muted-foreground">CLI</span>
                          ) : (
                            idx < 8 && <Kbd className="h-4 text-[9px]">^{idx + 1}</Kbd>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>

            {/* Right column: Reasoning / Variant + Mode */}
            {hasRightPanel && (
              <div className="flex w-[168px] shrink-0 flex-col border-l border-border">
                {activeVariants.length > 0 && (
                  <>
                    <div className="flex h-10 shrink-0 items-center justify-between gap-2 border-b border-border px-3">
                      <span className="text-[11.5px] font-medium text-muted-foreground">
                        {variantSectionLabel}
                      </span>
                      {selectedGroup && (
                        <span className="truncate text-[11px] text-muted-foreground/80">
                          {shortName(selectedGroup.name)}
                        </span>
                      )}
                    </div>
                    <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
                      {activeVariants.map((variant) => {
                        const active = variant.id === selectedVariant?.id;
                        return (
                          <button
                            key={variant.id}
                            type="button"
                            onClick={() => onSelectModel(variant.id)}
                            title={variant.description ?? variant.name}
                            className={cn(
                              'flex h-8 w-full cursor-pointer items-center justify-between rounded-md px-2.5 text-xs transition-colors',
                              active
                                ? 'bg-accent text-accent-foreground font-medium'
                                : 'text-foreground/90 hover:bg-accent/60',
                            )}
                          >
                            <span className="truncate">{formatVariantLabel(variant.label)}</span>
                            {active && <Check className="size-3.5 shrink-0" />}
                          </button>
                        );
                      })}
                    </div>
                  </>
                )}

                {hasExtraRight && onSelectRight && (
                  <div
                    className={cn(
                      'relative',
                      activeVariants.length > 0 ? 'border-t border-border p-1.5' : 'flex min-h-0 flex-1 flex-col',
                    )}
                  >
                    {activeVariants.length > 0 ? (
                      <>
                        <button
                          type="button"
                          onClick={() => setRightMenuOpen((v) => !v)}
                          className="flex w-full cursor-pointer items-center justify-between rounded-md px-2.5 py-1.5 text-left transition-colors hover:bg-accent/60"
                        >
                          <div className="min-w-0">
                            <div className="text-[10.5px] text-muted-foreground">{rightLabel}</div>
                            <div className="truncate text-xs font-medium text-foreground">
                              {selectedRight?.name ?? rightOptions[0]?.name ?? 'Default'}
                            </div>
                          </div>
                          <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
                        </button>
                        {rightMenuOpen && (
                          <div className="mt-1 space-y-0.5 border-t border-border/60 pt-1">
                            {rightOptions.map((opt) => {
                              const active = opt.id === selectedRightId;
                              return (
                                <button
                                  key={opt.id}
                                  type="button"
                                  onClick={() => {
                                    onSelectRight(opt.id);
                                    setRightMenuOpen(false);
                                  }}
                                  title={opt.description}
                                  className={cn(
                                    'flex h-7 w-full cursor-pointer items-center justify-between rounded-md px-2.5 text-xs',
                                    active ? 'bg-accent text-accent-foreground' : 'hover:bg-accent/60',
                                  )}
                                >
                                  <span className="truncate">{opt.name}</span>
                                  {active && <Check className="size-3.5 shrink-0" />}
                                </button>
                              );
                            })}
                          </div>
                        )}
                      </>
                    ) : (
                      <>
                        <div className="flex h-10 shrink-0 items-center border-b border-border px-3 text-[11.5px] font-medium text-muted-foreground">
                          {rightLabel}
                        </div>
                        <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
                          {rightOptions.map((opt) => {
                            const active = opt.id === selectedRightId;
                            return (
                              <button
                                key={opt.id}
                                type="button"
                                onClick={() => onSelectRight(opt.id)}
                                title={opt.description}
                                className={cn(
                                  'flex h-8 w-full cursor-pointer items-center justify-between rounded-md px-2.5 text-xs',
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

          {/* Optional bottom access bar matching Screenshot 1 */}
          {hasFooter && onPermissionModeChange && (
            <div className="relative flex h-8 items-center justify-end border-t border-border bg-card/30 px-3">
              {permMenuOpen && (
                <div className="absolute right-2 bottom-full z-10 mb-1 w-52 rounded-lg border border-border bg-popover p-1 shadow-xl">
                  {PERMISSION_OPTIONS.map((opt) => {
                    const Icon = opt.Icon;
                    const active = opt.id === permissionMode;
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        onClick={() => {
                          onPermissionModeChange(opt.id);
                          setPermMenuOpen(false);
                        }}
                        title={opt.description}
                        className={cn(
                          'flex h-7 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs',
                          active ? 'bg-accent text-accent-foreground' : 'hover:bg-accent/60',
                        )}
                      >
                        <Icon className="size-3.5 shrink-0" />
                        <span className="truncate">{opt.label}</span>
                        {active && <Check className="ml-auto size-3.5 shrink-0" />}
                      </button>
                    );
                  })}
                </div>
              )}
              <button
                type="button"
                onClick={() => setPermMenuOpen((v) => !v)}
                className={cn(
                  'inline-flex cursor-pointer items-center gap-1.5 rounded-md px-2 py-0.5 text-[11px] transition-colors hover:bg-accent/60',
                  permissionMode === 'full-access'
                    ? 'text-warning'
                    : 'text-muted-foreground hover:text-foreground',
                )}
              >
                <ActivePermIcon className="size-3" />
                <span>{activePerm.label}</span>
                <ChevronUp className="size-3 opacity-75" />
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
