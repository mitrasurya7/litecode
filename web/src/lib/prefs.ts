import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../api';
import type { PermissionMode, VoiceLanguage } from '../types/api';

export type ThemeMode = 'dark' | 'light' | 'system';

export interface LiteCodePrefs {
  theme: ThemeMode;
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

export function applyTheme(theme: ThemeMode) {
  const root = document.documentElement;
  const prefersDark = window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? true;
  const useDark = theme === 'dark' || (theme === 'system' && prefersDark);
  root.classList.toggle('dark', useDark);
  root.classList.toggle('light', !useDark);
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
    applyTheme(prefs.theme);
    if (prefs.theme !== 'system') return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => applyTheme('system');
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, [prefs.theme]);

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
