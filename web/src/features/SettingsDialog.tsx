import { useEffect, useState, type ReactNode } from 'react';
import { Bell, Blocks, GitBranch, Info, Keyboard, Monitor, Moon, Sparkles, Sun } from 'lucide-react';
import { api } from '../api';
import { LiteCodeLogo } from '../components/LiteCodeLogo';
import { ProviderMark } from '../components/ModelPickerPopover';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input, Kbd } from '../components/ui/input';
import type { LiteCodePrefs, ThemeMode } from '../lib/prefs';
import { cn } from '../lib/utils';
import type { ACPOption, ACPStatus, ProviderInfo, Skill } from '../types/api';

interface SettingsDialogProps {
  acpStatus: ACPStatus | null;
  acpModels: ACPOption[];
  skills: Skill[];
  skillsDir: string;
  prefs: LiteCodePrefs;
  onUpdatePrefs: (patch: Partial<LiteCodePrefs>) => void;
  onClose: () => void;
  onOpenAccount: () => void;
  onOpenSkills: () => void;
}

type Section = 'general' | 'skills' | 'providers' | 'worktrees' | 'keybindings' | 'about';

const SECTIONS: { id: Section; label: string; icon: ReactNode }[] = [
  { id: 'general', label: 'General', icon: <Monitor className="size-3.5" /> },
  { id: 'skills', label: 'Skills', icon: <Sparkles className="size-3.5" /> },
  { id: 'providers', label: 'Providers', icon: <Blocks className="size-3.5" /> },
  { id: 'worktrees', label: 'Worktrees', icon: <GitBranch className="size-3.5" /> },
  { id: 'keybindings', label: 'Keybindings', icon: <Keyboard className="size-3.5" /> },
  { id: 'about', label: 'About', icon: <Info className="size-3.5" /> },
];

const SHORTCUTS: [string, string[]][] = [
  ['Search threads', ['Ctrl', 'K']],
  ['Send message', ['Enter']],
  ['New line', ['Shift', 'Enter']],
  ['Slash commands / skills', ['/ or @']],
  ['Pick model 1–8 (picker open)', ['Ctrl', '1…8']],
  ['Close popover / dialog', ['Esc']],
];

export function SettingsDialog({
  acpStatus,
  acpModels,
  skills,
  skillsDir,
  prefs,
  onUpdatePrefs,
  onClose,
  onOpenAccount,
  onOpenSkills,
}: SettingsDialogProps) {
  const [section, setSection] = useState<Section>('general');
  const [notif, setNotif] = useState(
    typeof Notification === 'undefined' ? 'unsupported' : Notification.permission,
  );
  const [providers, setProviders] = useState<ProviderInfo[]>([]);

  useEffect(() => {
    let cancelled = false;
    void api
      .listProviders()
      .then((res) => {
        if (!cancelled) setProviders(res.providers ?? []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  const themeBtn = (mode: ThemeMode, label: string, icon: ReactNode) => (
    <Button
      variant="ghost"
      size="xs"
      onClick={() => onUpdatePrefs({ theme: mode })}
      className={cn(prefs.theme === mode && 'bg-accent text-foreground')}
    >
      {icon}
      {label}
    </Button>
  );

  return (
    <Dialog title="Settings" onClose={onClose} className="max-w-[720px]">
      <div className="flex h-[440px]">
        <nav className="w-44 shrink-0 space-y-px border-r border-border p-2">
          {SECTIONS.map((s) => (
            <button
              key={s.id}
              type="button"
              onClick={() => setSection(s.id)}
              className={cn(
                'flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-[13px]',
                section === s.id
                  ? 'bg-accent text-accent-foreground'
                  : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground',
              )}
            >
              {s.icon}
              {s.label}
            </button>
          ))}
        </nav>

        <div className="min-w-0 flex-1 overflow-y-auto p-5">
          {section === 'general' && (
            <>
              <Field label="Theme" hint="Choose how LiteCode looks on this device.">
                <div className="flex rounded-md border border-border p-0.5">
                  {themeBtn('dark', 'Dark', <Moon className="size-3.5" />)}
                  {themeBtn('light', 'Light', <Sun className="size-3.5" />)}
                  {themeBtn('system', 'System', <Monitor className="size-3.5" />)}
                </div>
              </Field>
              <Field label="Desktop notifications" hint="Notify when a running thread completes or fails.">
                {notif === 'granted' ? (
                  <Badge variant="success">Enabled</Badge>
                ) : notif === 'unsupported' ? (
                  <Badge variant="outline">Unsupported</Badge>
                ) : (
                  <Button
                    variant="outline"
                    size="xs"
                    disabled={notif === 'denied'}
                    onClick={() => void Notification.requestPermission().then(setNotif)}
                  >
                    <Bell className="size-3.5" />
                    {notif === 'denied' ? 'Blocked by browser' : 'Enable'}
                  </Button>
                )}
              </Field>
              <Field label="Confirm before deleting threads" hint="Ask for confirmation before removing a worktree.">
                <Toggle
                  checked={prefs.confirmDelete}
                  onChange={(v) => onUpdatePrefs({ confirmDelete: v })}
                />
              </Field>
              <Field label="Default model for new threads" hint="Pre-selected in the new thread composer.">
                <select
                  value={prefs.defaultModelId}
                  onChange={(e) => onUpdatePrefs({ defaultModelId: e.target.value })}
                  className="h-8 rounded-md border border-input bg-card px-2 text-xs text-foreground outline-none"
                >
                  <option value="">Auto (first available)</option>
                  {acpModels.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name}
                    </option>
                  ))}
                  <option value="agy-tui">agy Terminal</option>
                  <option value="shell">Shell (sh)</option>
                </select>
              </Field>
            </>
          )}

          {section === 'skills' && (
            <>
              <Field
                label="Global Skills Manager"
                hint="Install Ponytail & starter skills, import from GitHub, or create SKILL.md files."
              >
                <Button variant="outline" size="xs" onClick={onOpenSkills}>
                  <Sparkles className="size-3.5 text-amber-400" />
                  Manage Skills
                </Button>
              </Field>
              <Field
                label="Global skills folder"
                hint="Also auto-scans ~/.agents/skills, ~/.claude/skills, ~/.gemini/skills, ~/.codex/skills, and project skills."
              >
                <code className="font-mono text-xs text-muted-foreground">
                  {skillsDir || '~/.litecode/skills'}
                </code>
              </Field>
              <Field
                label="Active always-on skills"
                hint="Injected automatically into every session; other skills can be invoked with @skill-name."
              >
                <Badge variant={skills.some((s) => s.enabled) ? 'warning' : 'outline'}>
                  {skills.filter((s) => s.enabled).length} active / {skills.length} installed
                </Badge>
              </Field>
            </>
          )}

          {section === 'providers' && (
            <>
              <Field
                label={
                  <span className="flex items-center gap-2">
                    <ProviderMark /> Antigravity (agy)
                  </span>
                }
                hint={acpStatus?.installed ? acpStatus.acp_home : 'agy CLI not found on PATH'}
              >
                <div className="flex items-center gap-2">
                  <Badge variant={acpStatus?.authenticated ? 'success' : 'warning'}>
                    {acpStatus?.authenticated ? 'Signed in' : 'Not signed in'}
                  </Badge>
                  <Button variant="outline" size="xs" onClick={onOpenAccount}>
                    Manage
                  </Button>
                </div>
              </Field>
              {providers
                .filter((p) => p.id !== 'agy')
                .map((p) => (
                  <Field
                    key={p.id}
                    label={
                      <span className="flex items-center gap-2">
                        <ProviderMark mark={p.mark ?? p.id.slice(0, 2).toUpperCase()} />
                        {p.name}
                      </span>
                    }
                    hint={
                      <span className="font-mono">
                        {p.installed ? `${p.command} detected on PATH (run via terminal)` : `${p.command} not found on PATH`}
                      </span>
                    }
                  >
                    <div className="flex items-center gap-2">
                      <Badge variant={p.installed ? 'success' : 'outline'}>
                        {p.installed ? 'Installed' : 'Not installed'}
                      </Badge>
                      <Button variant="outline" size="xs" onClick={onOpenAccount}>
                        {p.installed ? 'Manage' : 'Install'}
                      </Button>
                    </div>
                  </Field>
                ))}
            </>
          )}

          {section === 'worktrees' && (
            <>
              <Field label="Worktree location" hint="Relative to each registered repository.">
                <code className="font-mono text-xs text-muted-foreground">.litecode/worktrees/&lt;session-id&gt;</code>
              </Field>
              <Field label="Default base branch" hint="Fallback branch label for new threads.">
                <Input
                  value={prefs.defaultBaseBranch}
                  onChange={(e) => onUpdatePrefs({ defaultBaseBranch: e.target.value || 'HEAD' })}
                  className="h-8 w-36 font-mono text-xs"
                />
              </Field>
              <Field label="Auto-prune merged worktrees" hint="Pre-check 'Remove worktree' when merging a diff.">
                <Toggle checked={prefs.autoPrune} onChange={(v) => onUpdatePrefs({ autoPrune: v })} />
              </Field>
            </>
          )}

          {section === 'keybindings' && (
            <>
              {SHORTCUTS.map(([label, keys]) => (
                <Field key={label} label={label}>
                  <span className="flex gap-1">
                    {keys.map((k) => (
                      <Kbd key={k}>{k}</Kbd>
                    ))}
                  </span>
                </Field>
              ))}
            </>
          )}

          {section === 'about' && (
            <div className="space-y-2 text-[13px]">
              <div className="flex items-center gap-2.5">
                <LiteCodeLogo className="size-7" />
                <p className="font-medium">
                  LiteCode <span className="font-mono text-xs text-muted-foreground">v0.1.0 · alpha</span>
                </p>
              </div>
              <p className="text-muted-foreground">
                Single-binary local orchestrator for coding agents. Each thread runs in its own git worktree.
              </p>
            </div>
          )}
        </div>
      </div>
    </Dialog>
  );
}

function Toggle({ checked, onChange }: { checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      onClick={() => onChange(!checked)}
      className={cn(
        'relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border border-transparent transition-colors',
        checked ? 'bg-primary' : 'bg-muted',
      )}
    >
      <span
        className={cn(
          'size-4 rounded-full bg-background shadow-xs transition-transform',
          checked ? 'translate-x-4' : 'translate-x-0.5',
        )}
      />
    </button>
  );
}

function Field({ label, hint, children }: { label: ReactNode; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4 border-b border-border py-3 first:pt-0 last:border-0">
      <div className="min-w-0">
        <div className="text-[13px]">{label}</div>
        {hint && <div className="mt-0.5 truncate text-xs text-muted-foreground">{hint}</div>}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}
