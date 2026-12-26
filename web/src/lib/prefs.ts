import { useCallback, useEffect, useState } from 'react';
import type { PermissionMode } from '../types/api';

export type ThemeMode = 'dark' | 'light' | 'system';

export interface LiteCodePrefs {
  theme: ThemeMode;
  confirmDelete: boolean;
  notificationSound: boolean;
  defaultModelId: string;
  defaultBaseBranch: string;
  defaultPermissionMode: PermissionMode;
  autoPrune: boolean;
  allowFileEditing: boolean;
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
  confirmDelete: true,
  notificationSound: true,
  defaultModelId: '',
  defaultBaseBranch: 'HEAD',
  defaultPermissionMode: 'approval-required',
  autoPrune: true,
  allowFileEditing: false,
  pinnedIds: [],
  archivedIds: [],
};

export function loadPrefs(): LiteCodePrefs {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_PREFS;
    const parsed = JSON.parse(raw) as Partial<LiteCodePrefs>;
    return {
      ...DEFAULT_PREFS,
      ...parsed,
      defaultPermissionMode: VALID_PERMISSION_MODES.includes(
        parsed.defaultPermissionMode as PermissionMode,
      )
        ? (parsed.defaultPermissionMode as PermissionMode)
        : DEFAULT_PREFS.defaultPermissionMode,
      pinnedIds: Array.isArray(parsed.pinnedIds) ? parsed.pinnedIds : [],
      archivedIds: Array.isArray(parsed.archivedIds) ? parsed.archivedIds : [],
    };
  } catch {
    return DEFAULT_PREFS;
  }
}

function savePrefs(prefs: LiteCodePrefs) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(prefs));
  } catch {
    // ignore storage errors
  }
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

  useEffect(() => {
    applyTheme(prefs.theme);
    if (prefs.theme !== 'system') return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => applyTheme('system');
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, [prefs.theme]);

  const update = useCallback((patch: Partial<LiteCodePrefs>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      savePrefs(next);
      return next;
    });
  }, []);

  const toggleId = useCallback((key: 'pinnedIds' | 'archivedIds', id: string) => {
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
