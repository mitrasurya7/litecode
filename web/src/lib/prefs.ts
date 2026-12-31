import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../api';
import type { PermissionMode, VoiceLanguage } from '../types/api';

export type ThemeMode = 'dark' | 'light' | 'system';
export type ThemePresetId = 'neutral' | 'midnight' | 'emerald' | 'rose' | 'nord' | 'catppuccin';
export type UIRadius = 'none' | 'sm' | 'md' | 'lg';
export type UIFont = 'inter' | 'system' | 'mono';

export interface ThemePreset {
  id: ThemePresetId;
  label: string;
  swatch: string;
  dark: Record<string, string>;
  light: Record<string, string>;
}

export const THEME_PRESETS: ThemePreset[] = [
  {
    id: 'neutral',
    label: 'Neutral',
    swatch: '#737373',
    dark: {},
    light: {},
  },
  {
    id: 'midnight',
    label: 'Midnight',
    swatch: '#6366f1',
    dark: {
      '--background': '#0b1020',
      '--card': '#11182d',
      '--popover': '#141c36',
      '--sidebar': '#080d1a',
      '--sidebar-accent': '#17203d',
      '--secondary': '#1b2547',
      '--muted': '#192342',
      '--accent': '#1e2952',
      '--primary': '#818cf8',
      '--primary-foreground': '#0b1020',
      '--ring': '#6366f1',
      '--border': 'rgba(148, 163, 184, 0.14)',
      '--sidebar-border': 'rgba(148, 163, 184, 0.12)',
    },
    light: {
      '--background': '#f8fafc',
      '--card': '#ffffff',
      '--popover': '#ffffff',
      '--sidebar': '#f1f5f9',
      '--sidebar-accent': '#e2e8f0',
      '--primary': '#4f46e5',
      '--primary-foreground': '#ffffff',
      '--ring': '#6366f1',
    },
  },
  {
    id: 'emerald',
    label: 'Emerald',
    swatch: '#10b981',
    dark: {
      '--background': '#0b1411',
      '--card': '#101d18',
      '--popover': '#13241d',
      '--sidebar': '#08100d',
      '--sidebar-accent': '#162a22',
      '--secondary': '#1a3027',
      '--muted': '#162821',
      '--accent': '#1c3329',
      '--primary': '#34d399',
      '--primary-foreground': '#052e16',
      '--ring': '#10b981',
      '--border': 'rgba(110, 231, 183, 0.12)',
      '--sidebar-border': 'rgba(110, 231, 183, 0.1)',
    },
    light: {
      '--background': '#f6fbf9',
      '--card': '#ffffff',
      '--popover': '#ffffff',
      '--sidebar': '#ecf5f1',
      '--sidebar-accent': '#dcebe5',
      '--primary': '#059669',
      '--primary-foreground': '#ffffff',
      '--ring': '#10b981',
    },
  },
  {
    id: 'rose',
    label: 'Rose',
    swatch: '#f43f5e',
    dark: {
      '--background': '#160d11',
      '--card': '#1f1318',
      '--popover': '#26171d',
      '--sidebar': '#11090d',
      '--sidebar-accent': '#2e1b22',
      '--secondary': '#321e26',
      '--muted': '#2a1820',
      '--accent': '#38212b',
      '--primary': '#fb7185',
      '--primary-foreground': '#1f070e',
      '--ring': '#f43f5e',
      '--border': 'rgba(251, 113, 133, 0.14)',
      '--sidebar-border': 'rgba(251, 113, 133, 0.1)',
    },
    light: {
      '--background': '#fff9fa',
      '--card': '#ffffff',
      '--popover': '#ffffff',
      '--sidebar': '#fdf0f3',
      '--sidebar-accent': '#f7dfe6',
      '--primary': '#e11d48',
      '--primary-foreground': '#ffffff',
      '--ring': '#f43f5e',
    },
  },
  {
    id: 'nord',
    label: 'Nord',
    swatch: '#88c0d0',
    dark: {
      '--background': '#2e3440',
      '--foreground': '#eceff4',
      '--card': '#343b49',
      '--popover': '#3b4252',
      '--sidebar': '#272c36',
      '--sidebar-foreground': '#eceff4',
      '--sidebar-accent': '#3b4252',
      '--secondary': '#3b4252',
      '--muted': '#3b4252',
      '--muted-foreground': '#b5c0d4',
      '--accent': '#434c5e',
      '--primary': '#88c0d0',
      '--primary-foreground': '#2e3440',
      '--ring': '#81a1c1',
      '--border': 'rgba(216, 222, 233, 0.12)',
      '--sidebar-border': 'rgba(216, 222, 233, 0.1)',
    },
    light: {
      '--background': '#eceff4',
      '--foreground': '#2e3440',
      '--card': '#f5f7fa',
      '--popover': '#ffffff',
      '--sidebar': '#e5e9f0',
      '--sidebar-accent': '#d8dee9',
      '--primary': '#5e81ac',
      '--primary-foreground': '#ffffff',
      '--ring': '#5e81ac',
    },
  },
  {
    id: 'catppuccin',
    label: 'Catppuccin',
    swatch: '#cba6f7',
    dark: {
      '--background': '#1e1e2e',
      '--foreground': '#cdd6f4',
      '--card': '#242438',
      '--popover': '#28283e',
      '--sidebar': '#181825',
      '--sidebar-foreground': '#cdd6f4',
      '--sidebar-accent': '#313244',
      '--secondary': '#313244',
      '--muted': '#313244',
      '--muted-foreground': '#a6adc8',
      '--accent': '#3b3d52',
      '--primary': '#cba6f7',
      '--primary-foreground': '#1e1e2e',
      '--ring': '#b4befe',
      '--border': 'rgba(180, 190, 254, 0.12)',
      '--sidebar-border': 'rgba(180, 190, 254, 0.1)',
    },
    light: {
      '--background': '#eff1f5',
      '--foreground': '#4c4f69',
      '--card': '#f8f9fc',
      '--popover': '#ffffff',
      '--sidebar': '#e6e9ef',
      '--sidebar-accent': '#dce0e8',
      '--primary': '#8839ef',
      '--primary-foreground': '#ffffff',
      '--ring': '#8839ef',
    },
  },
];

const MANAGED_THEME_VARS = [
  '--background',
  '--foreground',
  '--card',
  '--popover',
  '--sidebar',
  '--sidebar-foreground',
  '--sidebar-accent',
  '--secondary',
  '--muted',
  '--muted-foreground',
  '--accent',
  '--primary',
  '--primary-foreground',
  '--ring',
  '--border',
  '--sidebar-border',
  '--radius',
];

const RADIUS_MAP: Record<UIRadius, string> = {
  none: '0px',
  sm: '0.375rem',
  md: '0.625rem',
  lg: '0.875rem',
};

const FONT_MAP: Record<UIFont, string> = {
  inter: '"Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif',
  system: 'ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif',
  mono: '"JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace',
};

const VALID_THEME_PRESETS: ThemePresetId[] = THEME_PRESETS.map((p) => p.id);
const VALID_RADII: UIRadius[] = ['none', 'sm', 'md', 'lg'];
const VALID_FONTS: UIFont[] = ['inter', 'system', 'mono'];
const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/;
const CUSTOM_STYLE_ID = 'litecode-custom-theme';

export const ALLOWED_THEME_VARS = [
  '--background',
  '--foreground',
  '--card',
  '--card-foreground',
  '--popover',
  '--popover-foreground',
  '--primary',
  '--primary-foreground',
  '--secondary',
  '--secondary-foreground',
  '--muted',
  '--muted-foreground',
  '--accent',
  '--accent-foreground',
  '--destructive',
  '--success',
  '--warning',
  '--info',
  '--border',
  '--input',
  '--ring',
  '--sidebar',
  '--sidebar-foreground',
  '--sidebar-accent',
  '--sidebar-border',
  '--radius',
] as const;

const ALLOWED_VAR_SET = new Set<string>(ALLOWED_THEME_VARS);

export function buildThemePrompt(description: string, mode: ThemeMode): string {
  const target = mode === 'light' ? 'light' : 'dark';
  const req = description.trim() || 'Modern, clean, comfortable for long coding sessions';
  return `Generate a custom CSS theme for LiteCode (${target} mode) matching this style:
"${req}"

STRICT RULES (must follow all):
1. Output ONLY raw CSS inside a single \`:root { ... }\` block (no markdown fences, no explanations).
2. ONLY set these allowed CSS custom properties:
   ${ALLOWED_THEME_VARS.join(', ')}
3. Do NOT write any other selectors, HTML elements, or class names.
4. Do NOT use layout or dangerous properties (display, position, width, height, padding, margin, overflow, z-index, pointer-events, transform, animation, @import, url(), !important).
5. Use valid CSS colors (hex, rgb/rgba, hsl, or oklch) and keep readable contrast between background/card/sidebar and foreground/muted-foreground (WCAG AA >= 4.5:1 for body text).
6. Keep \`--radius\` between \`0px\` and \`0.875rem\`.
7. Keep \`--border\` and \`--sidebar-border\` subtle (low opacity).`;
}

export function sanitizeCustomThemeCss(raw: string): { css: string; dropped: string[] } {
  // Strip optional markdown code fences if the user pasted straight from an LLM.
  const stripped = raw
    .trim()
    .replace(/^```(?:css)?\s*/i, '')
    .replace(/\s*```$/, '')
    .slice(0, 8000);

  const dropped: string[] = [];
  if (!stripped) return { css: '', dropped };

  // Extract only safe `--allowed-var: value;` declarations.
  const declRe = /(--[a-z-]+)\s*:\s*([^;{}]+);?/gi;
  const safeDecls: string[] = [];
  const lower = stripped.toLowerCase();
  if (lower.includes('@import') || lower.includes('url(') || lower.includes('expression(')) {
    dropped.push('external/unsafe directives (@import, url())');
  }

  let match: RegExpExecArray | null;
  while ((match = declRe.exec(stripped)) !== null) {
    const prop = match[1].toLowerCase();
    const val = match[2].replace(/!important/gi, '').trim();
    if (!ALLOWED_VAR_SET.has(prop)) {
      dropped.push(prop);
      continue;
    }
    if (!val || /url\(|expression\(|javascript:|@import/i.test(val)) {
      dropped.push(prop);
      continue;
    }
    safeDecls.push(`  ${prop}: ${val};`);
  }

  if (safeDecls.length === 0) {
    return { css: '', dropped: dropped.length ? dropped : ['no valid theme variables found'] };
  }
  return {
    css: `:root {\n${safeDecls.join('\n')}\n}`,
    dropped: Array.from(new Set(dropped)),
  };
}

export function sanitizeBgImageUrl(raw: string): string {
  const s = raw.trim();
  if (!s) return '';
  if (/^data:image\/(?:png|jpeg|jpg|webp|gif|avif);base64,[A-Za-z0-9+/=\s]+$/i.test(s)) {
    return s.replace(/\s+/g, '');
  }
  if (/^https?:\/\/[^\s"'()<>]+$/i.test(s)) {
    return s;
  }
  return '';
}

function accentForeground(hex: string): string {
  const r = parseInt(hex.slice(1, 3), 16) / 255;
  const g = parseInt(hex.slice(3, 5), 16) / 255;
  const b = parseInt(hex.slice(5, 7), 16) / 255;
  const lum = 0.2126 * r + 0.7152 * g + 0.0722 * b;
  return lum > 0.55 ? '#0f172a' : '#ffffff';
}

export interface LiteCodePrefs {
  theme: ThemeMode;
  themePreset: ThemePresetId;
  customAccent: string;
  uiRadius: UIRadius;
  uiFont: UIFont;
  customCss: string;
  bgImage: string;
  bgDim: number;
  bgBlur: number;
  autoUpdate: boolean;
  confirmDelete: boolean;
  notificationSound: boolean;
  defaultModelId: string;
  defaultBaseBranch: string;
  defaultPermissionMode: PermissionMode;
  autoPrune: boolean;
  allowFileEditing: boolean;
  voiceEnabled: boolean;
  voiceLanguage: VoiceLanguage;
  voiceOutputEnabled: boolean;
  voiceOutputAutoRead: boolean;
  voiceOutputRate: number;
  pinnedIds: string[];
  archivedIds: string[];
}

const VALID_PERMISSION_MODES: PermissionMode[] = [
  'approval-required',
  'auto-accept-edits',
  'auto',
  'full-access',
];

const STORAGE_KEY = 'litecode:prefs';

const DEFAULT_PREFS: LiteCodePrefs = {
  theme: 'dark',
  themePreset: 'neutral',
  customAccent: '',
  uiRadius: 'md',
  uiFont: 'inter',
  customCss: '',
  bgImage: '',
  bgDim: 78,
  bgBlur: 0,
  autoUpdate: true,
  confirmDelete: true,
  notificationSound: true,
  defaultModelId: '',
  defaultBaseBranch: 'HEAD',
  defaultPermissionMode: 'approval-required',
  autoPrune: true,
  allowFileEditing: false,
  voiceEnabled: false,
  voiceLanguage: 'auto',
  voiceOutputEnabled: false,
  voiceOutputAutoRead: false,
  voiceOutputRate: 1,
  pinnedIds: [],
  archivedIds: [],
};

let settingsPromise: Promise<Record<string, unknown>> | null = null;

export function fetchAppSettings(): Promise<Record<string, unknown>> {
  if (!settingsPromise) {
    settingsPromise = api.getSettings().catch(() => {
      settingsPromise = null;
      return {};
    });
  }
  return settingsPromise;
}

export function saveAppSetting(key: string, value: unknown): void {
  if (settingsPromise) {
    settingsPromise = settingsPromise.then((cur) => ({ ...cur, [key]: value }));
  }
  void api.saveSettings({ [key]: value }).catch(() => {
    // ignore transient backend write errors
  });
}

const VALID_VOICE_LANGS: VoiceLanguage[] = ['auto', 'id', 'en'];

function normalizePrefs(parsed: Partial<LiteCodePrefs> | null | undefined): LiteCodePrefs {
  if (!parsed || typeof parsed !== 'object') return DEFAULT_PREFS;
  return {
    ...DEFAULT_PREFS,
    ...parsed,
    themePreset: VALID_THEME_PRESETS.includes(parsed.themePreset as ThemePresetId)
      ? (parsed.themePreset as ThemePresetId)
      : DEFAULT_PREFS.themePreset,
    customAccent:
      typeof parsed.customAccent === 'string' && HEX_COLOR_RE.test(parsed.customAccent)
        ? parsed.customAccent
        : '',
    uiRadius: VALID_RADII.includes(parsed.uiRadius as UIRadius)
      ? (parsed.uiRadius as UIRadius)
      : DEFAULT_PREFS.uiRadius,
    uiFont: VALID_FONTS.includes(parsed.uiFont as UIFont)
      ? (parsed.uiFont as UIFont)
      : DEFAULT_PREFS.uiFont,
    customCss: typeof parsed.customCss === 'string' ? parsed.customCss.slice(0, 8000) : '',
    bgImage: typeof parsed.bgImage === 'string' ? sanitizeBgImageUrl(parsed.bgImage) : '',
    bgDim:
      typeof parsed.bgDim === 'number' && Number.isFinite(parsed.bgDim)
        ? Math.min(95, Math.max(0, Math.round(parsed.bgDim)))
        : DEFAULT_PREFS.bgDim,
    bgBlur:
      typeof parsed.bgBlur === 'number' && Number.isFinite(parsed.bgBlur)
        ? Math.min(24, Math.max(0, Math.round(parsed.bgBlur)))
        : DEFAULT_PREFS.bgBlur,
    autoUpdate: parsed.autoUpdate !== undefined ? Boolean(parsed.autoUpdate) : DEFAULT_PREFS.autoUpdate,
    defaultPermissionMode: VALID_PERMISSION_MODES.includes(
      parsed.defaultPermissionMode as PermissionMode,
    )
      ? (parsed.defaultPermissionMode as PermissionMode)
      : DEFAULT_PREFS.defaultPermissionMode,
    voiceEnabled: Boolean(parsed.voiceEnabled),
    voiceLanguage: VALID_VOICE_LANGS.includes(parsed.voiceLanguage as VoiceLanguage)
      ? (parsed.voiceLanguage as VoiceLanguage)
      : DEFAULT_PREFS.voiceLanguage,
    voiceOutputEnabled: Boolean(parsed.voiceOutputEnabled),
    voiceOutputAutoRead: Boolean(parsed.voiceOutputAutoRead),
    voiceOutputRate:
      typeof parsed.voiceOutputRate === 'number' &&
      parsed.voiceOutputRate >= 0.5 &&
      parsed.voiceOutputRate <= 2
        ? parsed.voiceOutputRate
        : DEFAULT_PREFS.voiceOutputRate,
    pinnedIds: Array.isArray(parsed.pinnedIds) ? parsed.pinnedIds : [],
    archivedIds: Array.isArray(parsed.archivedIds) ? parsed.archivedIds : [],
  };
}

export function loadPrefs(): LiteCodePrefs {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_PREFS;
    return normalizePrefs(JSON.parse(raw) as Partial<LiteCodePrefs>);
  } catch {
    return DEFAULT_PREFS;
  }
}

function saveLocalPrefs(prefs: LiteCodePrefs) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(prefs));
  } catch {
    // ignore storage errors
  }
}

function savePrefs(prefs: LiteCodePrefs) {
  saveLocalPrefs(prefs);
  saveAppSetting('prefs', prefs);
}

export function applyTheme(
  theme: ThemeMode,
  opts?: Pick<
    LiteCodePrefs,
    'themePreset' | 'customAccent' | 'uiRadius' | 'uiFont' | 'customCss' | 'bgImage' | 'bgDim' | 'bgBlur'
  >,
) {
  const root = document.documentElement;
  const prefersDark = window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? true;
  const useDark = theme === 'dark' || (theme === 'system' && prefersDark);
  root.classList.toggle('dark', useDark);
  root.classList.toggle('light', !useDark);

  for (const v of MANAGED_THEME_VARS) {
    root.style.removeProperty(v);
  }

  const presetId = opts?.themePreset ?? 'neutral';
  const preset = THEME_PRESETS.find((p) => p.id === presetId);
  if (preset) {
    const vars = useDark ? preset.dark : preset.light;
    for (const [k, val] of Object.entries(vars)) {
      root.style.setProperty(k, val);
    }
  }

  const accent = opts?.customAccent ?? '';
  if (HEX_COLOR_RE.test(accent)) {
    root.style.setProperty('--primary', accent);
    root.style.setProperty('--ring', accent);
    root.style.setProperty('--primary-foreground', accentForeground(accent));
  }

  const radius = opts?.uiRadius ?? 'md';
  if (radius !== 'md' && RADIUS_MAP[radius]) {
    root.style.setProperty('--radius', RADIUS_MAP[radius]);
  }

  const font = opts?.uiFont ?? 'inter';
  if (font === 'inter') {
    root.style.removeProperty('--font-sans');
    document.body.style.removeProperty('font-family');
  } else {
    root.style.setProperty('--font-sans', FONT_MAP[font]);
    document.body.style.fontFamily = FONT_MAP[font];
  }

  const { css } = sanitizeCustomThemeCss(opts?.customCss ?? '');
  let styleEl = document.getElementById(CUSTOM_STYLE_ID) as HTMLStyleElement | null;
  if (css) {
    if (!styleEl) {
      styleEl = document.createElement('style');
      styleEl.id = CUSTOM_STYLE_ID;
      document.head.appendChild(styleEl);
    }
    styleEl.textContent = css;
  } else if (styleEl) {
    styleEl.remove();
  }

  const safeBg = sanitizeBgImageUrl(opts?.bgImage ?? '');
  if (safeBg) {
    const dim = Math.min(95, Math.max(0, Math.round(opts?.bgDim ?? DEFAULT_PREFS.bgDim)));
    const blur = Math.min(24, Math.max(0, Math.round(opts?.bgBlur ?? DEFAULT_PREFS.bgBlur)));
    document.body.classList.add('has-bg-image');
    root.style.setProperty('--lc-bg-image', `url("${safeBg}")`);
    root.style.setProperty('--lc-bg-dim', String(dim));
    root.style.setProperty('--lc-bg-blur', `${blur}px`);
  } else {
    document.body.classList.remove('has-bg-image');
    root.style.removeProperty('--lc-bg-image');
    root.style.removeProperty('--lc-bg-dim');
    root.style.removeProperty('--lc-bg-blur');
  }
}

export function usePrefs() {
  const [prefs, setPrefs] = useState<LiteCodePrefs>(() => loadPrefs());
  const dirtyRef = useRef(false);

  useEffect(() => {
    let cancelled = false;
    void fetchAppSettings().then((settings) => {
      if (cancelled || dirtyRef.current) return;
      const remote = settings.prefs as Partial<LiteCodePrefs> | undefined;
      if (remote && typeof remote === 'object') {
        const next = normalizePrefs(remote);
        saveLocalPrefs(next);
        setPrefs(next);
      } else {
        try {
          if (localStorage.getItem(STORAGE_KEY)) {
            saveAppSetting('prefs', loadPrefs());
          }
        } catch {
          // ignore storage errors
        }
      }
    });
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    const themeOpts = {
      themePreset: prefs.themePreset,
      customAccent: prefs.customAccent,
      uiRadius: prefs.uiRadius,
      uiFont: prefs.uiFont,
      customCss: prefs.customCss,
      bgImage: prefs.bgImage,
      bgDim: prefs.bgDim,
      bgBlur: prefs.bgBlur,
    };
    applyTheme(prefs.theme, themeOpts);
    if (prefs.theme !== 'system') return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => applyTheme('system', themeOpts);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, [
    prefs.theme,
    prefs.themePreset,
    prefs.customAccent,
    prefs.uiRadius,
    prefs.uiFont,
    prefs.customCss,
    prefs.bgImage,
    prefs.bgDim,
    prefs.bgBlur,
  ]);

  const update = useCallback((patch: Partial<LiteCodePrefs>) => {
    dirtyRef.current = true;
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      savePrefs(next);
      return next;
    });
  }, []);

  const toggleId = useCallback((key: 'pinnedIds' | 'archivedIds', id: string) => {
    dirtyRef.current = true;
    setPrefs((prev) => {
      const exists = prev[key].includes(id);
      const list = exists ? prev[key].filter((x) => x !== id) : [id, ...prev[key]];
      const next = { ...prev, [key]: list };
      savePrefs(next);
      return next;
    });
  }, []);

  return { prefs, update, toggleId };
}
