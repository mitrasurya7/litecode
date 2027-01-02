import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Activity, Bell, Blocks, Check, Copy, Download, ExternalLink, GitBranch, Image, Info, Keyboard, Loader2, Mic, Monitor, Moon, Plug, RefreshCw, Smartphone, Sparkles, Sun, Trash2 } from 'lucide-react';
import { encode as encodeQR } from 'uqr';
import { api } from '../api';
import { LiteCodeLogo } from '../components/LiteCodeLogo';
import { MarkdownMessage } from '../components/MarkdownMessage';
import { buildLaunchModels, ProviderMark } from '../components/ModelPickerPopover';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input, Kbd } from '../components/ui/input';
import { Select } from '../components/ui/select';
import { buildThemePrompt, sanitizeBgImageUrl, sanitizeCustomThemeCss, THEME_PRESETS, type LiteCodePrefs, type ThemeMode, type UIFont, type UIRadius } from '../lib/prefs';
import { cn } from '../lib/utils';
import type { ACPOption, ACPStatus, BrowserMCPDepsStatus, MCPKeyValue, MCPServer, MCPTransport, PairedDevice, ProviderInfo, RemoteHost, RemotePairingInfo, Skill, TTSModelId, TTSStatus, UpdateStatus, UsageOverview, UsagePeriod, VoiceLanguage, VoiceStatus, WorktreeStats } from '../types/api';

export type SettingsSection = 'general' | 'remote' | 'voice' | 'skills' | 'mcp' | 'providers' | 'usage' | 'worktrees' | 'keybindings' | 'about';

interface SettingsDialogProps {
  acpStatus: ACPStatus | null;
  acpModels: ACPOption[];
  codexModels?: ACPOption[];
  providerModels?: Record<string, ACPOption[]>;
  skills: Skill[];
  skillsDir: string;
  prefs: LiteCodePrefs;
  initialSection?: SettingsSection;
  updateStatus?: UpdateStatus | null;
  activeWorkingCount?: number;
  onUpdateStatusChange?: (status: UpdateStatus) => void;
  onBeforeRestart?: () => void;
  onUpdatePrefs: (patch: Partial<LiteCodePrefs>) => void;
  onClose: () => void;
  onOpenAccount: () => void;
  onOpenSkills: () => void;
}

type Section = SettingsSection;

const SECTIONS: { id: Section; label: string; icon: ReactNode }[] = [
  { id: 'general', label: 'General', icon: <Monitor className="size-3.5" /> },
  { id: 'remote', label: 'Mobile / Remote', icon: <Smartphone className="size-3.5" /> },
  { id: 'voice', label: 'Voice', icon: <Mic className="size-3.5" /> },
  { id: 'skills', label: 'Skills', icon: <Sparkles className="size-3.5" /> },
  { id: 'mcp', label: 'MCP Servers', icon: <Plug className="size-3.5" /> },
  { id: 'providers', label: 'Providers', icon: <Blocks className="size-3.5" /> },
  { id: 'usage', label: 'Usage', icon: <Activity className="size-3.5" /> },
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
  codexModels = [],
  providerModels = {},
  skills,
  skillsDir,
  prefs,
  initialSection = 'general',
  updateStatus,
  activeWorkingCount = 0,
  onUpdateStatusChange,
  onBeforeRestart,
  onUpdatePrefs,
  onClose,
  onOpenAccount,
  onOpenSkills,
}: SettingsDialogProps) {
  const [section, setSection] = useState<Section>(initialSection);
  useEffect(() => {
    setSection(initialSection);
  }, [initialSection]);
  const [notif, setNotif] = useState(
    typeof Notification === 'undefined' ? 'unsupported' : Notification.permission,
  );
  const [providers, setProviders] = useState<ProviderInfo[]>([]);
  const [themePromptText, setThemePromptText] = useState('');
  const [promptCopied, setPromptCopied] = useState(false);
  const [cssNotice, setCssNotice] = useState<string | null>(null);
  const [bgInput, setBgInput] = useState(() => (prefs.bgImage.startsWith('data:') ? '' : prefs.bgImage));
  const [bgError, setBgError] = useState<string | null>(null);
  const [maxToolSteps, setMaxToolSteps] = useState('20');
  const [savingMaxToolSteps, setSavingMaxToolSteps] = useState(false);
  const bgFileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    setBgInput(prefs.bgImage.startsWith('data:') ? '' : prefs.bgImage);
  }, [prefs.bgImage]);

  useEffect(() => {
    void api.getSettings().then((settings) => {
      const value = settings.openai_max_tool_steps;
      if (typeof value === 'number' && Number.isFinite(value)) setMaxToolSteps(String(value));
    }).catch(() => {});
  }, []);

  const saveMaxToolSteps = async () => {
    const value = Math.min(200, Math.max(1, Number.parseInt(maxToolSteps, 10) || 20));
    setMaxToolSteps(String(value));
    setSavingMaxToolSteps(true);
    try {
      await api.saveSettings({ openai_max_tool_steps: value });
    } finally {
      setSavingMaxToolSteps(false);
    }
  };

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
              <span className="flex-1 truncate">{s.label}</span>
              {s.id === 'about' && updateStatus?.update_available && (
                <span className="size-1.5 shrink-0 rounded-full bg-emerald-500" />
              )}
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
              <Field
                label="Maximum tool steps"
                hint="Per-turn limit for OpenAI-compatible providers such as DeepSeek (1–200)."
              >
                <Input
                  type="number"
                  min={1}
                  max={200}
                  value={maxToolSteps}
                  disabled={savingMaxToolSteps}
                  onChange={(event) => setMaxToolSteps(event.target.value)}
                  onBlur={() => void saveMaxToolSteps()}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') void saveMaxToolSteps();
                  }}
                  className="w-20"
                  aria-label="Maximum tool steps"
                />
              </Field>
              <div className="border-b border-border py-3">
                <div className="mb-2">
                  <div className="text-[13px]">Color preset</div>
                  <div className="mt-0.5 text-xs text-muted-foreground">Pick a built-in palette or override below.</div>
                </div>
                <div className="flex items-center gap-1.5 overflow-x-auto pb-1">
                  {THEME_PRESETS.map((p) => (
                    <button
                      key={p.id}
                      type="button"
                      onClick={() => onUpdatePrefs({ themePreset: p.id })}
                      className={cn(
                        'flex shrink-0 cursor-pointer items-center gap-1.5 whitespace-nowrap rounded-md border px-2 py-1 text-xs transition-colors',
                        prefs.themePreset === p.id
                          ? 'border-primary bg-accent text-foreground'
                          : 'border-border text-muted-foreground hover:bg-accent/60 hover:text-foreground',
                      )}
                    >
                      <span
                        className="size-2.5 shrink-0 rounded-full border border-black/15"
                        style={{ backgroundColor: p.swatch }}
                      />
                      {p.label}
                    </button>
                  ))}
                </div>
              </div>
              <Field label="Accent color" hint="Custom primary accent color (overrides preset).">
                <div className="flex items-center gap-1.5">
                  <input
                    type="color"
                    aria-label="Accent color"
                    value={prefs.customAccent || THEME_PRESETS.find((p) => p.id === prefs.themePreset)?.swatch || '#6366f1'}
                    onChange={(e) => onUpdatePrefs({ customAccent: e.target.value })}
                    className="h-7 w-9 cursor-pointer rounded border border-border bg-transparent p-0.5"
                  />
                  {prefs.customAccent && (
                    <Button
                      variant="ghost"
                      size="xs"
                      onClick={() => onUpdatePrefs({ customAccent: '' })}
                    >
                      Reset
                    </Button>
                  )}
                </div>
              </Field>
              <Field label="Corner radius" hint="Roundness for buttons, cards, and inputs.">
                <div className="flex rounded-md border border-border p-0.5">
                  {([
                    ['none', 'Sharp'],
                    ['sm', 'SM'],
                    ['md', 'MD'],
                    ['lg', 'LG'],
                  ] as [UIRadius, string][]).map(([id, label]) => (
                    <Button
                      key={id}
                      variant="ghost"
                      size="xs"
                      onClick={() => onUpdatePrefs({ uiRadius: id })}
                      className={cn(prefs.uiRadius === id && 'bg-accent text-foreground')}
                    >
                      {label}
                    </Button>
                  ))}
                </div>
              </Field>
              <Field label="UI font" hint="Font family used across the interface.">
                <div className="flex rounded-md border border-border p-0.5">
                  {([
                    ['inter', 'Inter'],
                    ['system', 'System'],
                    ['mono', 'Mono'],
                  ] as [UIFont, string][]).map(([id, label]) => (
                    <Button
                      key={id}
                      variant="ghost"
                      size="xs"
                      onClick={() => onUpdatePrefs({ uiFont: id })}
                      className={cn(prefs.uiFont === id && 'bg-accent text-foreground')}
                    >
                      {label}
                    </Button>
                  ))}
                </div>
              </Field>
              <div className="border-b border-border py-3 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <div className="text-[13px]">Background image</div>
                    <div className="mt-0.5 text-xs text-muted-foreground">
                      Set an optional wallpaper via https:// URL or local image (max 2 MB).
                    </div>
                  </div>
                  {prefs.bgImage && (
                    <Button
                      variant="ghost"
                      size="xs"
                      onClick={() => {
                        setBgError(null);
                        setBgInput('');
                        onUpdatePrefs({ bgImage: '' });
                      }}
                    >
                      <Trash2 className="size-3" />
                      Clear
                    </Button>
                  )}
                </div>
                <div className="flex items-center gap-1.5">
                  <Input
                    value={bgInput}
                    onChange={(e) => {
                      setBgError(null);
                      setBgInput(e.target.value);
                    }}
                    onKeyDown={(e) => {
                      if (e.key !== 'Enter') return;
                      const safe = sanitizeBgImageUrl(bgInput);
                      if (bgInput.trim() && !safe) {
                        setBgError('Use a valid http:// or https:// image URL.');
                        return;
                      }
                      onUpdatePrefs({ bgImage: safe });
                    }}
                    placeholder={prefs.bgImage.startsWith('data:') ? 'Local image active' : 'https://example.com/wallpaper.jpg'}
                    className="h-7 flex-1 text-xs"
                  />
                  <Button
                    variant="outline"
                    size="xs"
                    onClick={() => {
                      const safe = sanitizeBgImageUrl(bgInput);
                      if (bgInput.trim() && !safe) {
                        setBgError('Use a valid http:// or https:// image URL.');
                        return;
                      }
                      setBgError(null);
                      onUpdatePrefs({ bgImage: safe });
                    }}
                  >
                    Apply
                  </Button>
                  <input
                    ref={bgFileInputRef}
                    type="file"
                    accept="image/png,image/jpeg,image/webp,image/gif,image/avif"
                    className="hidden"
                    onChange={(e) => {
                      const file = e.target.files?.[0];
                      e.target.value = '';
                      if (!file) return;
                      if (file.size > 2 * 1024 * 1024) {
                        setBgError('Image must be 2 MB or smaller.');
                        return;
                      }
                      const reader = new FileReader();
                      reader.onload = () => {
                        const result = typeof reader.result === 'string' ? sanitizeBgImageUrl(reader.result) : '';
                        if (!result) {
                          setBgError('Unsupported image format.');
                          return;
                        }
                        setBgError(null);
                        setBgInput('');
                        onUpdatePrefs({ bgImage: result });
                      };
                      reader.readAsDataURL(file);
                    }}
                  />
                  <Button
                    variant="outline"
                    size="xs"
                    onClick={() => bgFileInputRef.current?.click()}
                  >
                    <Image className="size-3" />
                    Upload
                  </Button>
                </div>
                {bgError && <div className="text-[11px] text-destructive">{bgError}</div>}
                {prefs.bgImage && (
                  <div className="grid grid-cols-2 gap-3 pt-1">
                    <label className="space-y-1 text-[11px] text-muted-foreground">
                      <div className="flex items-center justify-between">
                        <span>Overlay dim</span>
                        <span className="tabular-nums text-foreground">{prefs.bgDim}%</span>
                      </div>
                      <input
                        type="range"
                        min={0}
                        max={95}
                        value={prefs.bgDim}
                        onChange={(e) => onUpdatePrefs({ bgDim: Number(e.target.value) })}
                        className="w-full accent-primary"
                      />
                    </label>
                    <label className="space-y-1 text-[11px] text-muted-foreground">
                      <div className="flex items-center justify-between">
                        <span>Blur</span>
                        <span className="tabular-nums text-foreground">{prefs.bgBlur}px</span>
                      </div>
                      <input
                        type="range"
                        min={0}
                        max={24}
                        value={prefs.bgBlur}
                        onChange={(e) => onUpdatePrefs({ bgBlur: Number(e.target.value) })}
                        className="w-full accent-primary"
                      />
                    </label>
                  </div>
                )}
              </div>
              <div className="border-b border-border/60 py-3">
                <div className="mb-1.5 flex items-center justify-between gap-2">
                  <div>
                    <div className="text-[13px] font-medium text-foreground">Custom CSS</div>
                    <div className="text-xs text-muted-foreground">
                      Optional CSS overrides applied live (e.g. <code>:root &#123; --sidebar: #0d1117; &#125;</code>).
                    </div>
                  </div>
                  {(prefs.customCss || prefs.themePreset !== 'neutral' || prefs.customAccent || prefs.uiRadius !== 'md' || prefs.uiFont !== 'inter' || prefs.bgImage) && (
                    <Button
                      variant="ghost"
                      size="xs"
                      onClick={() =>
                        onUpdatePrefs({
                          themePreset: 'neutral',
                          customAccent: '',
                          uiRadius: 'md',
                          uiFont: 'inter',
                          customCss: '',
                          bgImage: '',
                          bgDim: 78,
                          bgBlur: 0,
                        })
                      }
                    >
                      Reset Style
                    </Button>
                  )}
                </div>
                <textarea
                  value={prefs.customCss}
                  onChange={(e) => {
                    setCssNotice(null);
                    onUpdatePrefs({ customCss: e.target.value });
                  }}
                  placeholder={`:root {\n  --background: #0d1117;\n  --primary: #58a6ff;\n}`}
                  rows={3}
                  spellCheck={false}
                  className="w-full rounded-md border border-border bg-background px-2.5 py-1.5 font-mono text-xs text-foreground focus:outline-none focus:ring-1 focus:ring-ring"
                />
                <div className="mt-2 rounded-md border border-border/70 bg-muted/20 p-2.5 space-y-2">
                  <div className="text-[11px] font-medium text-foreground">
                    Custom via AI Prompt
                  </div>
                  <div className="text-[11px] text-muted-foreground">
                    Describe your theme, copy the guarded prompt (restricted to safe CSS color &amp; radius tokens only), paste it into any AI, then paste the CSS result above.
                  </div>
                  <div className="flex items-center gap-1.5">
                    <Input
                      value={themePromptText}
                      onChange={(e) => setThemePromptText(e.target.value)}
                      placeholder="e.g. Cyberpunk dark blue-violet, soft borders"
                      className="h-7 flex-1 text-xs"
                    />
                    <Button
                      variant="outline"
                      size="xs"
                      onClick={() => {
                        const prompt = buildThemePrompt(themePromptText, prefs.theme);
                        void navigator.clipboard?.writeText(prompt).then(() => {
                          setPromptCopied(true);
                          setTimeout(() => setPromptCopied(false), 1800);
                        });
                      }}
                    >
                      {promptCopied ? <Check className="size-3 text-success" /> : <Copy className="size-3" />}
                      {promptCopied ? 'Copied' : 'Copy Prompt'}
                    </Button>
                    <Button
                      variant="ghost"
                      size="xs"
                      disabled={!prefs.customCss.trim()}
                      onClick={() => {
                        const { css, dropped } = sanitizeCustomThemeCss(prefs.customCss);
                        onUpdatePrefs({ customCss: css });
                        setCssNotice(
                          dropped.length > 0
                            ? `Filtered unsafe/unsupported entries: ${dropped.join(', ')}`
                            : 'CSS validated & applied safely.',
                        );
                      }}
                    >
                      Validate
                    </Button>
                  </div>
                  {cssNotice && (
                    <div className="text-[11px] text-muted-foreground">{cssNotice}</div>
                  )}
                </div>
              </div>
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
              <Field label="Notification sound" hint="Play a sound when a thread finishes, fails, or needs approval.">
                <Toggle
                  ariaLabel="Notification sound"
                  checked={prefs.notificationSound}
                  onChange={(v) => onUpdatePrefs({ notificationSound: v })}
                />
              </Field>
              <Field
                label="Automatic updates"
                hint="Automatically download and prepare updates in the background when available."
              >
                <Toggle
                  ariaLabel="Automatic updates"
                  checked={prefs.autoUpdate}
                  onChange={(v) => onUpdatePrefs({ autoUpdate: v })}
                />
              </Field>
              <Field label="Confirm before deleting threads" hint="Ask for confirmation before removing a worktree.">
                <Toggle
                  checked={prefs.confirmDelete}
                  onChange={(v) => onUpdatePrefs({ confirmDelete: v })}
                />
              </Field>
              <Field
                label="Allow file editing"
                hint="Enable editing text files directly in the file viewer (disabled by default)."
              >
                <Toggle
                  ariaLabel="Allow file editing"
                  checked={prefs.allowFileEditing}
                  onChange={(v) => onUpdatePrefs({ allowFileEditing: v })}
                />
              </Field>
              <Field label="Default model for new threads" hint="Pre-selected in the new thread composer.">
                <Select
                  ariaLabel="Default model for new threads"
                  size="default"
                  align="right"
                  value={prefs.defaultModelId}
                  onValueChange={(val) => onUpdatePrefs({ defaultModelId: val })}
                  className="max-w-[220px]"
                  contentClassName="max-w-[280px]"
                  options={[
                    { value: '', label: 'Auto (first available)' },
                    ...buildLaunchModels(acpModels, providers, codexModels, providerModels)
                      .filter((m) => m.installed !== false)
                      .map((m) => ({
                        value: m.id,
                        label: m.name,
                        hint: m.provider === 'cli' ? 'CLI' : m.provider === 'terminal' ? 'Terminal' : undefined,
                      })),
                  ]}
                />
              </Field>
            </>
          )}

          {section === 'voice' && (
            <VoiceSection prefs={prefs} onUpdatePrefs={onUpdatePrefs} />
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

          {section === 'mcp' && <MCPServersSection />}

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

          {section === 'remote' && <RemotePairingSection />}

          {section === 'usage' && <UsageSection />}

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
              <WorktreeCleanupSection />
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
            <AboutSection
              updateStatus={updateStatus ?? null}
              activeWorkingCount={activeWorkingCount}
              autoUpdate={prefs.autoUpdate}
              onToggleAutoUpdate={(v) => onUpdatePrefs({ autoUpdate: v })}
              onUpdateStatusChange={onUpdateStatusChange}
              onBeforeRestart={onBeforeRestart}
            />
          )}
        </div>
      </div>
    </Dialog>
  );
}

function formatDiskBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let val = bytes / 1024;
  let i = 0;
  while (val >= 1024 && i < units.length - 1) {
    val /= 1024;
    i++;
  }
  return `${val.toFixed(val >= 100 ? 0 : 1)} ${units[i]}`;
}

function formatCompactTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

const USAGE_PERIODS: { id: UsagePeriod; label: string }[] = [
  { id: 'day', label: 'Daily' },
  { id: 'month', label: 'Monthly' },
  { id: 'year', label: 'Yearly' },
  { id: 'all', label: 'All Time' },
];

function UsageSection() {
  const [period, setPeriod] = useState<UsagePeriod>('month');
  const [data, setData] = useState<UsageOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [resetting, setResetting] = useState<string | null>(null);
  const [confirmAll, setConfirmAll] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadUsage = async (p: UsagePeriod) => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getUsageOverview(p);
      setData(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load usage');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    api
      .getUsageOverview(period)
      .then((res) => {
        if (!cancelled) setData(res);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : 'Failed to load usage');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [period]);

  const handleReset = async (workspaceId?: string) => {
    const key = workspaceId ?? '__all__';
    setResetting(key);
    setError(null);
    try {
      await api.resetUsage(workspaceId);
      setConfirmAll(false);
      await loadUsage(period);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to reset usage');
    } finally {
      setResetting(null);
    }
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex rounded-md border border-border p-0.5">
          {USAGE_PERIODS.map((p) => (
            <Button
              key={p.id}
              variant="ghost"
              size="xs"
              onClick={() => {
                setConfirmAll(false);
                setPeriod(p.id);
              }}
              className={cn(period === p.id && 'bg-accent text-foreground')}
            >
              {p.label}
            </Button>
          ))}
        </div>
        <div className="flex items-center gap-1.5">
          <Button
            variant="outline"
            size="xs"
            disabled={loading}
            onClick={() => void loadUsage(period)}
            title="Refresh usage"
          >
            <RefreshCw className={cn('size-3', loading && 'animate-spin')} />
          </Button>
          {confirmAll ? (
            <div className="flex items-center gap-1">
              <Button
                variant="destructive"
                size="xs"
                disabled={resetting !== null}
                onClick={() => void handleReset()}
              >
                {resetting === '__all__' ? <Loader2 className="size-3 animate-spin" /> : 'Confirm Reset'}
              </Button>
              <Button variant="ghost" size="xs" onClick={() => setConfirmAll(false)}>
                Cancel
              </Button>
            </div>
          ) : (
            <Button
              variant="outline"
              size="xs"
              disabled={loading || !data || data.total_tokens === 0}
              onClick={() => setConfirmAll(true)}
            >
              <Trash2 className="size-3" />
              Reset All
            </Button>
          )}
        </div>
      </div>

      {error && <p className="text-xs text-destructive">{error}</p>}

      {loading && !data ? (
        <div className="flex items-center gap-2 py-8 text-xs text-muted-foreground">
          <Loader2 className="size-3.5 animate-spin" />
          Loading usage…
        </div>
      ) : !data || data.total_tokens === 0 ? (
        <div className="rounded-md border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
          No token usage recorded for this period yet.
        </div>
      ) : (
        <>
          <div className="grid grid-cols-3 gap-2">
            <div className="rounded-md border border-border bg-muted/20 p-2.5">
              <div className="text-[11px] text-muted-foreground">Total Tokens</div>
              <div className="mt-0.5 font-mono text-sm font-semibold text-foreground">
                {data.total_tokens.toLocaleString()}
              </div>
              {data.cached_tokens > 0 && (
                <div className="mt-0.5 font-mono text-[10px] text-muted-foreground">
                  {formatCompactTokens(data.cached_tokens)} cached
                </div>
              )}
            </div>
            <div className="rounded-md border border-border bg-muted/20 p-2.5">
              <div className="text-[11px] text-muted-foreground">Input / Output</div>
              <div className="mt-0.5 font-mono text-sm font-semibold text-foreground">
                {formatCompactTokens(data.input_tokens)} / {formatCompactTokens(data.output_tokens)}
              </div>
            </div>
            <div className="rounded-md border border-border bg-muted/20 p-2.5">
              <div className="text-[11px] text-muted-foreground">Turns / Sessions</div>
              <div className="mt-0.5 font-mono text-sm font-semibold text-foreground">
                {data.turns} / {data.sessions}
              </div>
            </div>
          </div>

          {data.series && data.series.length > 0 && (() => {
            const maxVal = Math.max(1, ...data.series.map((pt) => pt.total_tokens));
            const labelOf = (bucket: string) =>
              period === 'day' ? bucket.slice(11, 16) : period === 'month' ? bucket.slice(5, 10) : bucket;
            return (
              <div className="space-y-1.5">
                <div className="flex items-center justify-between text-xs">
                  <span className="font-medium text-foreground">Usage Trend</span>
                  <span className="font-mono text-[10.5px] text-muted-foreground">
                    Peak {formatCompactTokens(maxVal)}
                  </span>
                </div>
                <div className="flex h-24 items-end gap-1 rounded-md border border-border bg-muted/15 px-2.5 pt-3 pb-2">
                  {data.series.map((pt) => {
                    const pct = Math.max(6, Math.round((pt.total_tokens / maxVal) * 100));
                    return (
                      <div
                        key={pt.bucket}
                        className="group flex h-full min-w-[10px] flex-1 flex-col items-center justify-end gap-1"
                        title={`${pt.bucket} · ${pt.total_tokens.toLocaleString()} tokens · ${pt.turns} turns`}
                      >
                        <div className="flex w-full flex-1 items-end justify-center">
                          <div
                            className="w-full max-w-[28px] rounded-t-sm bg-primary/70 transition-colors group-hover:bg-primary"
                            style={{ height: `${pct}%` }}
                          />
                        </div>
                        <span className="truncate font-mono text-[9px] text-muted-foreground">
                          {labelOf(pt.bucket)}
                        </span>
                      </div>
                    );
                  })}
                </div>
              </div>
            );
          })()}

          <div className="space-y-1.5">
            <div className="text-xs font-medium text-foreground">By Workspace</div>
            <div className="divide-y divide-border rounded-md border border-border">
              {data.by_workspace.map((ws) => {
                const pct = data.total_tokens > 0 ? Math.min(100, Math.round((ws.total_tokens / data.total_tokens) * 100)) : 0;
                return (
                  <div key={ws.workspace_id} className="space-y-1 px-3 py-2 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <div className="truncate font-medium text-foreground">{ws.workspace_name}</div>
                        <div className="font-mono text-[11px] text-muted-foreground">
                          {formatCompactTokens(ws.input_tokens)} in · {formatCompactTokens(ws.output_tokens)} out · {ws.turns} turns · {ws.sessions} sessions
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        <span className="font-mono text-xs font-medium text-foreground">
                          {formatCompactTokens(ws.total_tokens)}
                        </span>
                        <Button
                          variant="ghost"
                          size="icon-xs"
                          title={`Reset usage for ${ws.workspace_name}`}
                          disabled={resetting !== null}
                          onClick={() => void handleReset(ws.workspace_id)}
                        >
                          {resetting === ws.workspace_id ? (
                            <Loader2 className="size-3 animate-spin" />
                          ) : (
                            <Trash2 className="size-3 text-muted-foreground hover:text-destructive" />
                          )}
                        </Button>
                      </div>
                    </div>
                    <div className="h-1 w-full overflow-hidden rounded-full bg-muted/60">
                      <div className="h-full rounded-full bg-primary/70" style={{ width: `${pct}%` }} />
                    </div>
                  </div>
                );
              })}
            </div>
          </div>

          {data.by_model.length > 0 && (
            <div className="space-y-1.5">
              <div className="text-xs font-medium text-foreground">By Model</div>
              <div className="divide-y divide-border rounded-md border border-border">
                {data.by_model.map((m) => {
                  const pct = data.total_tokens > 0 ? Math.min(100, Math.round((m.total_tokens / data.total_tokens) * 100)) : 0;
                  return (
                    <div key={m.model_id || 'default'} className="space-y-1 px-3 py-1.5 text-xs">
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate font-mono text-muted-foreground">{m.model_id || 'default'}</span>
                        <span className="shrink-0 font-mono text-foreground">
                          {formatCompactTokens(m.total_tokens)}{' '}
                          <span className="text-muted-foreground">({m.turns}t · {pct}%)</span>
                        </span>
                      </div>
                      <div className="h-1 w-full overflow-hidden rounded-full bg-muted/60">
                        <div className="h-full rounded-full bg-primary/60" style={{ width: `${pct}%` }} />
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function WorktreeCleanupSection() {
  const [stats, setStats] = useState<WorktreeStats | null>(null);
  const [loading, setLoading] = useState(true);
  const [pruning, setPruning] = useState(false);
  const [resultMsg, setResultMsg] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadStats = async () => {
    setLoading(true);
    setError(null);
    try {
      setStats(await api.getWorktreeStats());
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to inspect worktrees');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadStats();
  }, []);

  const handlePrune = async () => {
    setPruning(true);
    setError(null);
    setResultMsg(null);
    try {
      const res = await api.pruneWorktrees();
      const total = res.pruned_orphans + res.pruned_completed;
      if (total > 0) {
        setResultMsg(
          `Cleaned ${total} worktree${total === 1 ? '' : 's'} (${res.pruned_orphans} orphan, ${res.pruned_completed} completed) · freed ${formatDiskBytes(res.freed_bytes)}`,
        );
      } else {
        setResultMsg('No inactive worktrees to clean.');
      }
      if (res.errors && res.errors.length > 0) {
        setError(res.errors.join('; '));
      }
      await loadStats();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to clean up worktrees');
    } finally {
      setPruning(false);
    }
  };

  const reclaimableCount = (stats?.orphan_count ?? 0) + (stats?.completed_count ?? 0);

  return (
    <div className="space-y-3 border-t border-border pt-4">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <div className="text-[13px] font-medium">Worktree storage</div>
          <div className="text-[11px] text-muted-foreground">
            Removes orphan worktree folders and completed (merged) sessions. Active sessions are kept.
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <Button
            variant="ghost"
            size="xs"
            onClick={() => void loadStats()}
            disabled={loading || pruning}
            title="Refresh storage usage"
          >
            <RefreshCw className={cn('size-3', loading && 'animate-spin')} />
          </Button>
          <Button
            variant="outline"
            size="xs"
            onClick={() => void handlePrune()}
            disabled={loading || pruning || reclaimableCount === 0}
          >
            {pruning ? <Loader2 className="size-3 animate-spin" /> : <Trash2 className="size-3" />}
            Clean Up Worktrees
          </Button>
        </div>
      </div>

      {stats && (
        <div className="rounded-md border border-border bg-muted/30 px-3 py-2 text-xs">
          <div className="flex items-center justify-between">
            <span className="text-muted-foreground">Total disk usage</span>
            <span className="font-mono font-medium">
              {formatDiskBytes(stats.total_bytes)} ({stats.total_count} worktree{stats.total_count === 1 ? '' : 's'})
            </span>
          </div>
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
            <Badge variant={stats.orphan_count > 0 ? 'outline' : 'secondary'}>
              {stats.orphan_count} orphan
            </Badge>
            <Badge variant={stats.completed_count > 0 ? 'outline' : 'secondary'}>
              {stats.completed_count} completed
            </Badge>
            <Badge variant="secondary">{stats.active_count} active</Badge>
            {stats.reclaimable_bytes > 0 && (
              <span className="ml-auto font-mono text-[11px] text-muted-foreground">
                Reclaimable: {formatDiskBytes(stats.reclaimable_bytes)}
              </span>
            )}
          </div>
        </div>
      )}

      {resultMsg && <div className="text-xs text-emerald-500">{resultMsg}</div>}
      {error && <div className="text-xs text-destructive">{error}</div>}
    </div>
  );
}

function AboutSection({
  updateStatus,
  activeWorkingCount,
  autoUpdate,
  onToggleAutoUpdate,
  onUpdateStatusChange,
  onBeforeRestart,
}: {
  updateStatus: UpdateStatus | null;
  activeWorkingCount: number;
  autoUpdate: boolean;
  onToggleAutoUpdate: (enabled: boolean) => void;
  onUpdateStatusChange?: (status: UpdateStatus) => void;
  onBeforeRestart?: () => void;
}) {
  const [status, setStatus] = useState<UpdateStatus | null>(updateStatus);
  const [checking, setChecking] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [doneMsg, setDoneMsg] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (updateStatus) setStatus(updateStatus);
  }, [updateStatus]);

  useEffect(() => {
    if (status) return;
    let cancelled = false;
    setChecking(true);
    void api
      .getUpdateStatus(false)
      .then((res) => {
        if (cancelled) return;
        setStatus(res);
        onUpdateStatusChange?.(res);
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Failed to check for updates');
        }
      })
      .finally(() => {
        if (!cancelled) setChecking(false);
      });
    return () => {
      cancelled = true;
    };
  }, [status, onUpdateStatusChange]);

  const handleCheck = async () => {
    setChecking(true);
    setError(null);
    setDoneMsg(null);
    try {
      const res = await api.getUpdateStatus(true);
      setStatus(res);
      onUpdateStatusChange?.(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to check for updates');
    } finally {
      setChecking(false);
    }
  };

  const handleApply = async () => {
    setUpdating(true);
    setError(null);
    setDoneMsg(null);
    try {
      const res = await api.applyUpdate();
      if (!res.updated) {
        setDoneMsg(`Already on the latest version (v${res.version}).`);
        setUpdating(false);
        return;
      }
      if (!res.restarting) {
        setDoneMsg(`Updated to v${res.version}. Restart LiteCode to load the new version.`);
        setUpdating(false);
        return;
      }

      onBeforeRestart?.();
      setRestarting(true);
      const targetVersion = res.version;
      const startedAt = Date.now();
      let sawDisconnect = false;
      const poll = async () => {
        while (Date.now() - startedAt < 30000) {
          await new Promise((r) => window.setTimeout(r, 600));
          try {
            const health = await api.getHealth();
            if (health.status === 'ok' && (health.version === targetVersion || sawDisconnect)) {
              window.location.reload();
              return;
            }
          } catch {
            sawDisconnect = true;
          }
        }
        window.location.reload();
      };
      void poll();
    } catch (err) {
      setUpdating(false);
      setRestarting(false);
      setError(err instanceof Error ? err.message : 'Update failed');
    }
  };

  const currentVersion = status?.current_version || '0.3.3';

  return (
    <div className="space-y-4 text-[13px]">
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <LiteCodeLogo className="size-7" />
          <div>
            <p className="font-medium">
              LiteCode <span className="font-mono text-xs text-muted-foreground">v{currentVersion}</span>
            </p>
            <p className="text-xs text-muted-foreground">
              Single-binary local orchestrator for coding agents.
            </p>
          </div>
        </div>
        <Button
          variant="outline"
          size="xs"
          disabled={checking || updating || restarting}
          onClick={() => void handleCheck()}
        >
          <RefreshCw className={cn('size-3.5', checking && 'animate-spin')} />
          {checking ? 'Checking…' : 'Check for updates'}
        </Button>
      </div>

      {error && (
        <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
          {error}
        </div>
      )}

      {doneMsg && (
        <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-400">
          {doneMsg}
        </div>
      )}

      {status && !status.update_available && !error && (
        <div className="flex items-center justify-between rounded-lg border border-border bg-muted/20 px-3.5 py-3 text-xs">
          <div className="flex items-center gap-2 text-foreground">
            <Check className="size-4 text-emerald-500" />
            <span>LiteCode is up to date (v{currentVersion}).</span>
          </div>
          {status.release_url && (
            <a
              href={status.release_url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-muted-foreground hover:text-foreground"
            >
              Release notes
              <ExternalLink className="size-3" />
            </a>
          )}
        </div>
      )}

      {status?.update_available && (
        <div className="space-y-3 rounded-lg border border-emerald-500/30 bg-emerald-500/8 p-3.5 text-xs">
          <div className="flex items-start justify-between gap-3">
            <div>
              <div className="flex items-center gap-2 font-medium text-foreground">
                <span>
                  {status.pending_restart_version
                    ? `LiteCode v${status.pending_restart_version} is ready to launch`
                    : `LiteCode v${status.latest_version} is available`}
                </span>
                <Badge variant="outline" className="border-emerald-500/40 text-emerald-400">
                  {status.pending_restart_version ? 'Ready' : 'New'}
                </Badge>
              </div>
              {status.asset_size ? (
                <p className="mt-0.5 text-[11px] text-muted-foreground">
                  {status.asset_name} · {formatBytes(status.asset_size)} · SHA-256 verified
                </p>
              ) : null}
            </div>
            {status.release_url && (
              <a
                href={status.release_url}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex shrink-0 items-center gap-1 text-muted-foreground hover:text-foreground"
              >
                Changelog
                <ExternalLink className="size-3" />
              </a>
            )}
          </div>

          {status.release_notes && (
            <div className="max-h-36 overflow-y-auto rounded-md border border-border/60 bg-background/60 p-2.5 text-xs [&_h3]:text-xs [&_li]:text-xs [&_p]:text-xs">
              <MarkdownMessage text={status.release_notes} />
            </div>
          )}

          {status.can_self_update ? (
            <div className="space-y-2 pt-0.5">
              {activeWorkingCount > 0 && (
                <p className="text-[11px] text-amber-300">
                  Note: {activeWorkingCount} active {activeWorkingCount === 1 ? 'session' : 'sessions'} will stop when LiteCode restarts.
                </p>
              )}
              <div className="flex flex-wrap items-center gap-2.5">
                <Button
                  size="xs"
                  disabled={updating || restarting}
                  onClick={() => void handleApply()}
                  className="bg-emerald-600 text-white hover:bg-emerald-500"
                >
                  {updating || restarting ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : status.pending_restart_version ? (
                    <RefreshCw className="size-3.5" />
                  ) : (
                    <Download className="size-3.5" />
                  )}
                  {restarting
                    ? 'Restarting LiteCode…'
                    : updating
                      ? status.requires_elevation
                        ? 'Downloading & awaiting authentication…'
                        : 'Downloading & verifying…'
                      : status.pending_restart_version
                        ? `Restart to apply v${status.pending_restart_version}`
                        : `Update to v${status.latest_version} & Restart`}
                </Button>
                {status.requires_elevation && !status.pending_restart_version && (
                  <span className="text-[11px] text-muted-foreground">
                    Prompts for system password to upgrade package.
                  </span>
                )}
              </div>
              {status.requires_elevation && status.deb_url && (
                <details className="pt-1 text-[11px] text-muted-foreground">
                  <summary className="cursor-pointer select-none hover:text-foreground">
                    Or update manually via terminal (.deb)
                  </summary>
                  <div className="mt-1.5">
                    <CopyCommand
                      command={`curl -fL '${status.deb_url.replace(/'/g, "'\\''")}' -o /tmp/litecode-desktop.deb && sudo dpkg -i /tmp/litecode-desktop.deb`}
                    />
                  </div>
                </details>
              )}
            </div>
          ) : (
            <div className="space-y-2 pt-0.5">
              {status.read_only_reason && (
                <p className="text-[11px] text-muted-foreground">{status.read_only_reason}</p>
              )}
              {status.deb_url ? (
                <div className="space-y-1.5">
                  <p className="text-[11px] text-foreground">Update via terminal (.deb package):</p>
                  <CopyCommand
                    command={`curl -fL '${status.deb_url.replace(/'/g, "'\\''")}' -o /tmp/litecode-desktop.deb && sudo dpkg -i /tmp/litecode-desktop.deb`}
                  />
                </div>
              ) : (
                status.release_url && (
                  <a
                    href={status.release_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1.5 font-medium text-emerald-400 hover:underline"
                  >
                    Download v{status.latest_version} from GitHub Releases
                    <ExternalLink className="size-3" />
                  </a>
                )
              )}
            </div>
          )}
        </div>
      )}

      <div className="flex items-center justify-between gap-4 rounded-lg border border-border px-3.5 py-2.5 text-xs">
        <div className="min-w-0">
          <div className="font-medium text-foreground">Automatic updates</div>
          <p className="mt-0.5 text-[11px] text-muted-foreground">
            {status?.requires_elevation
              ? 'System package installs notify you automatically and update in 1 click.'
              : 'Automatically download and prepare updates in the background.'}
          </p>
        </div>
        <Toggle
          ariaLabel="Automatic updates"
          checked={autoUpdate}
          onChange={onToggleAutoUpdate}
        />
      </div>

      <div className="space-y-1.5 border-t border-border pt-3 text-xs text-muted-foreground">
        <div className="font-medium text-foreground">CLI Self-Update</div>
        <p className="text-[11px]">
          You can also update a standalone CLI or desktop installation anytime from your terminal:
        </p>
        <CopyCommand command="litecode -update" />
        <CopyCommand command="litecode-desktop -update" />
      </div>
    </div>
  );
}

function Toggle({
  checked,
  onChange,
  ariaLabel,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  ariaLabel?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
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

function parseKeyValueLines(raw: string): MCPKeyValue[] {
  return raw
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => {
      const idx = line.indexOf('=');
      if (idx === -1) return { name: line, value: '' };
      return { name: line.slice(0, idx).trim(), value: line.slice(idx + 1).trim() };
    })
    .filter((kv) => kv.name.length > 0);
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '';
  if (bytes >= 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
  return `${Math.round(bytes / (1024 * 1024))} MB`;
}

function CopyCommand({ command }: { command: string }) {
  const [copied, setCopied] = useState(false);
  const copy = () => {
    void navigator.clipboard?.writeText(command).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    });
  };
  return (
    <div className="flex items-start gap-2 rounded-md bg-muted/50 p-2 text-[11px] text-muted-foreground">
      <code className="min-w-0 flex-1 break-all font-mono">{command}</code>
      <Button
        variant="ghost"
        size="icon-xs"
        className="shrink-0"
        title={copied ? 'Copied' : 'Copy command'}
        aria-label={copied ? 'Copied' : 'Copy command'}
        onClick={copy}
      >
        {copied ? <Check className="size-3 text-emerald-500" /> : <Copy className="size-3" />}
      </Button>
    </div>
  );
}

function VoiceSection({
  prefs,
  onUpdatePrefs,
}: {
  prefs: LiteCodePrefs;
  onUpdatePrefs: (patch: Partial<LiteCodePrefs>) => void;
}) {
  const [status, setStatus] = useState<VoiceStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [ttsStatus, setTTSStatus] = useState<TTSStatus | null>(null);
  const [ttsLoading, setTTSLoading] = useState(false);
  const [ttsError, setTTSError] = useState<string | null>(null);

  const refresh = async () => {
    setLoading(true);
    setError(null);
    try {
      setStatus(await api.getVoiceStatus());
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to check voice status');
    } finally {
      setLoading(false);
    }
  };

  const refreshTTS = async () => {
    setTTSLoading(true);
    setTTSError(null);
    try {
      setTTSStatus(await api.getTTSStatus(prefs.voiceLanguage));
    } catch (e) {
      setTTSError(e instanceof Error ? e.message : 'Failed to check TTS status');
    } finally {
      setTTSLoading(false);
    }
  };

  useEffect(() => {
    void refresh();
    void refreshTTS();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!status?.downloading) return;
    const timer = window.setInterval(() => {
      void api
        .getVoiceStatus()
        .then(setStatus)
        .catch(() => {});
    }, 1000);
    return () => window.clearInterval(timer);
  }, [status?.downloading]);

  useEffect(() => {
    if (!ttsStatus?.downloading) return;
    const timer = window.setInterval(() => {
      void api
        .getTTSStatus(prefs.voiceLanguage)
        .then(setTTSStatus)
        .catch(() => {});
    }, 1000);
    return () => window.clearInterval(timer);
  }, [ttsStatus?.downloading, prefs.voiceLanguage]);

  const startDownload = async (model: 'base' | 'small' | 'large-v3-turbo') => {
    setError(null);
    try {
      setStatus(await api.downloadVoiceModel(model));
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to start download');
    }
  };

  const startTTSDownload = async (model: TTSModelId) => {
    setTTSError(null);
    try {
      setTTSStatus(await api.downloadTTSModel(model));
    } catch (e) {
      setTTSError(e instanceof Error ? e.message : 'Failed to start download');
    }
  };

  const whisperReady = Boolean(status?.ffmpeg_installed && status?.whisper_installed && status?.model_path);
  const piperReady = Boolean(ttsStatus?.piper_installed && ttsStatus?.model_path);
  const whisperCmd = `git clone https://github.com/ggml-org/whisper.cpp && cmake -B whisper.cpp/build whisper.cpp && cmake --build whisper.cpp/build -j && cp whisper.cpp/build/bin/whisper-cli ${status?.model_dir || '~/.litecode/whisper'}/`;

  return (
    <div className="space-y-4">
      <Field label="Language" hint="Used for both dictation (Whisper) and read aloud (Piper / browser).">
        <Select
          ariaLabel="Voice language"
          size="default"
          align="right"
          value={prefs.voiceLanguage}
          onValueChange={(v) => onUpdatePrefs({ voiceLanguage: v as VoiceLanguage })}
          options={[
            { value: 'auto', label: 'Auto detect' },
            { value: 'id', label: 'Bahasa Indonesia (id)' },
            { value: 'en', label: 'English (en)' },
          ]}
        />
      </Field>

      {/* Section 1: Dictation (Speech -> Text) */}
      <div className="space-y-2 border-t border-border pt-3">
        <div className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
          Dictation (Speech → Text)
        </div>
        <Field
          label="Enable voice input"
          hint="Shows the mic button in composers. Off by default."
        >
          <Toggle
            ariaLabel="Enable voice input"
            checked={prefs.voiceEnabled}
            onChange={(v) => onUpdatePrefs({ voiceEnabled: v })}
          />
        </Field>

        {prefs.voiceEnabled && (
          <div className="space-y-3 rounded-lg border border-border p-3">
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-[13px] font-medium">Local Whisper (optional)</span>
                  <Badge variant={whisperReady ? 'success' : 'outline'}>
                    {whisperReady ? 'Active' : 'Using browser fallback'}
                  </Badge>
                </div>
                <div className="mt-0.5 text-xs text-muted-foreground">
                  More accurate for Indonesian and coding terms. Requires both steps below.
                </div>
              </div>
              <Button variant="ghost" size="icon-xs" title="Refresh status" disabled={loading} onClick={() => void refresh()}>
                <RefreshCw className={cn('size-3.5', loading && 'animate-spin')} />
              </Button>
            </div>

            {status && (
              <div className="space-y-2 text-xs">
                <div className="flex items-center justify-between">
                  <span className="text-muted-foreground">
                    1. Engine: <code className="font-mono">whisper-cli</code> + <code className="font-mono">ffmpeg</code>
                  </span>
                  <Badge variant={status.whisper_installed && status.ffmpeg_installed ? 'success' : 'warning'}>
                    {status.whisper_installed && status.ffmpeg_installed
                      ? 'Installed'
                      : !status.ffmpeg_installed && !status.whisper_installed
                        ? 'Both missing'
                        : !status.whisper_installed
                          ? 'whisper-cli missing'
                          : 'ffmpeg missing'}
                  </Badge>
                </div>
                {!status.whisper_installed && (
                  <div className="space-y-1">
                    <div className="text-[11px] text-muted-foreground">
                      Run in your terminal, then click Refresh above:
                    </div>
                    <CopyCommand command={whisperCmd} />
                  </div>
                )}

                <div className="flex items-center justify-between gap-2 pt-1">
                  <span className="truncate text-muted-foreground">
                    2. Model:{' '}
                    <code className="font-mono">
                      {status.model_name ? `${status.model_name} (${formatBytes(status.model_size_bytes)})` : 'none yet'}
                    </code>
                  </span>
                  <Badge variant={status.model_path ? 'success' : 'warning'}>
                    {status.model_path ? 'Downloaded' : 'Missing'}
                  </Badge>
                </div>
              </div>
            )}

            <div className="flex flex-wrap gap-1.5">
              {(
                [
                  ['base', 'base (~142 MB)'],
                  ['small', 'small (~466 MB)'],
                  ['large-v3-turbo', 'large-v3-turbo (~1.6 GB)'],
                ] as const
              ).map(([id, label]) => {
                const isCurrent = Boolean(status?.model_name?.includes(id));
                return (
                  <Button
                    key={id}
                    variant={isCurrent ? 'secondary' : 'outline'}
                    size="xs"
                    disabled={Boolean(status?.downloading)}
                    onClick={() => void startDownload(id)}
                  >
                    {status?.downloading && status.download_model === id ? (
                      <Loader2 className="size-3 animate-spin" />
                    ) : isCurrent ? (
                      <Check className="size-3 text-emerald-500" />
                    ) : (
                      <Download className="size-3" />
                    )}
                    {label}
                  </Button>
                );
              })}
            </div>

            {status?.model_path && !status.whisper_installed && (
              <p className="text-[11px] text-amber-500">
                Model downloaded — finish step 1 above, then click Refresh to activate local Whisper.
              </p>
            )}

            {status?.downloading && (
              <div className="space-y-1">
                <div className="flex justify-between text-[11px] text-muted-foreground">
                  <span>Downloading {status.download_model}…</span>
                  <span>{status.download_progress}%</span>
                </div>
                <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                  <div
                    className="h-full bg-primary transition-all"
                    style={{ width: `${Math.max(2, status.download_progress)}%` }}
                  />
                </div>
              </div>
            )}
            {(error || status?.download_error) && (
              <p className="text-xs text-destructive">{error || status?.download_error}</p>
            )}
          </div>
        )}
      </div>

      {/* Section 2: Read Aloud (Text -> Speech) */}
      <div className="space-y-2 border-t border-border pt-3">
        <div className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
          Read Aloud (Text → Speech)
        </div>
        <Field
          label="Enable voice output"
          hint={
            typeof window !== 'undefined' && 'speechSynthesis' in window
              ? 'Read agent replies aloud. Works immediately with browser voice (0 download).'
              : 'Speech synthesis is not supported in this browser.'
          }
        >
          <Toggle
            ariaLabel="Enable voice output"
            checked={prefs.voiceOutputEnabled}
            onChange={(v) => onUpdatePrefs({ voiceOutputEnabled: v })}
          />
        </Field>
        {prefs.voiceOutputEnabled && (
          <>
            <Field
              label="Auto-read replies"
              hint="Automatically read the latest assistant reply when a turn finishes."
            >
              <Toggle
                ariaLabel="Auto-read replies"
                checked={prefs.voiceOutputAutoRead}
                onChange={(v) => onUpdatePrefs({ voiceOutputAutoRead: v })}
              />
            </Field>
            <Field label="Speech speed" hint="Playback rate for read-aloud replies.">
              <Select
                ariaLabel="Speech speed"
                size="default"
                align="right"
                value={String(prefs.voiceOutputRate)}
                onValueChange={(v) => onUpdatePrefs({ voiceOutputRate: Number(v) || 1 })}
                options={[
                  { value: '0.75', label: '0.75×' },
                  { value: '1', label: '1×' },
                  { value: '1.25', label: '1.25×' },
                  { value: '1.5', label: '1.5×' },
                ]}
              />
            </Field>

            <div className="space-y-3 rounded-lg border border-border p-3">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[13px] font-medium">Natural voice via Piper (optional)</span>
                    <Badge variant={piperReady ? 'success' : 'outline'}>
                      {piperReady ? 'Active' : 'Using browser voice'}
                    </Badge>
                  </div>
                  <div className="mt-0.5 text-xs text-muted-foreground">
                    Replaces robotic browser voice with offline neural speech. Requires both steps below.
                  </div>
                </div>
                <Button variant="ghost" size="icon-xs" title="Refresh TTS status" disabled={ttsLoading} onClick={() => void refreshTTS()}>
                  <RefreshCw className={cn('size-3.5', ttsLoading && 'animate-spin')} />
                </Button>
              </div>

              {ttsStatus && (
                <div className="space-y-2 text-xs">
                  <div className="flex items-center justify-between">
                    <span className="text-muted-foreground">
                      1. Engine: <code className="font-mono">piper</code>
                    </span>
                    <Badge variant={ttsStatus.piper_installed ? 'success' : 'warning'}>
                      {ttsStatus.piper_installed ? 'Installed' : 'Missing'}
                    </Badge>
                  </div>
                  {!ttsStatus.piper_installed && (
                    <div className="space-y-1">
                      <div className="text-[11px] text-muted-foreground">
                        Run in your terminal, then click Refresh above:
                      </div>
                      <CopyCommand command="pip install --user piper-tts" />
                    </div>
                  )}

                  <div className="flex items-center justify-between gap-2 pt-1">
                    <span className="truncate text-muted-foreground">
                      2. Voice model:{' '}
                      <code className="font-mono">
                        {ttsStatus.model_name ? `${ttsStatus.model_name} (${formatBytes(ttsStatus.model_size_bytes)})` : 'none yet'}
                      </code>
                    </span>
                    <Badge variant={ttsStatus.model_path ? 'success' : 'warning'}>
                      {ttsStatus.model_path ? 'Downloaded' : 'Missing'}
                    </Badge>
                  </div>
                </div>
              )}

              <div className="flex flex-wrap gap-1.5">
                {(
                  [
                    ['id_ID-news_tts-medium', 'Indonesian (~63 MB)'],
                    ['en_US-lessac-medium', 'English US (~63 MB)'],
                  ] as const
                ).map(([id, label]) => {
                  const isCurrent = Boolean(ttsStatus?.model_name?.startsWith(id));
                  return (
                    <Button
                      key={id}
                      variant={isCurrent ? 'secondary' : 'outline'}
                      size="xs"
                      disabled={Boolean(ttsStatus?.downloading)}
                      onClick={() => void startTTSDownload(id)}
                    >
                      {ttsStatus?.downloading && ttsStatus.download_model === id ? (
                        <Loader2 className="size-3 animate-spin" />
                      ) : isCurrent ? (
                        <Check className="size-3 text-emerald-500" />
                      ) : (
                        <Download className="size-3" />
                      )}
                      {label}
                    </Button>
                  );
                })}
              </div>

              {ttsStatus?.model_path && !ttsStatus.piper_installed && (
                <p className="text-[11px] text-amber-500">
                  Model downloaded — finish step 1 above, then click Refresh to switch from browser voice.
                </p>
              )}

              {ttsStatus?.downloading && (
                <div className="space-y-1">
                  <div className="flex justify-between text-[11px] text-muted-foreground">
                    <span>Downloading {ttsStatus.download_model}…</span>
                    <span>{ttsStatus.download_progress}%</span>
                  </div>
                  <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                    <div
                      className="h-full bg-primary transition-all"
                      style={{ width: `${Math.max(2, ttsStatus.download_progress)}%` }}
                    />
                  </div>
                </div>
              )}
              {(ttsError || ttsStatus?.download_error) && (
                <p className="text-xs text-destructive">{ttsError || ttsStatus?.download_error}</p>
              )}
            </div>
          </>
        )}
      </div>
    </div>
  );
}

const BROWSER_MCP_PRESETS = [
  {
    name: 'playwright',
    label: '+ Playwright MCP',
    command: 'npx',
    args: ['-y', '@playwright/mcp@latest', '--headless'],
  },
  {
    name: 'chrome-devtools',
    label: '+ Chrome DevTools MCP',
    command: 'npx',
    args: ['-y', 'chrome-devtools-mcp@latest'],
  },
] as const;

function MCPServersSection() {
  const [servers, setServers] = useState<MCPServer[]>([]);
  const [name, setName] = useState('');
  const [transport, setTransport] = useState<MCPTransport>('stdio');
  const [command, setCommand] = useState('');
  const [args, setArgs] = useState('');
  const [url, setUrl] = useState('');
  const [kvText, setKvText] = useState('');
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [browserDeps, setBrowserDeps] = useState<BrowserMCPDepsStatus | null>(null);

  useEffect(() => {
    let cancelled = false;
    void api
      .listMCPServers()
      .then((res) => {
        if (!cancelled) setServers(res.servers ?? []);
      })
      .catch(() => {});
    void api
      .getBrowserMCPDeps()
      .then((res) => {
        if (!cancelled) setBrowserDeps(res);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    if (!browserDeps?.installing) return;
    const timer = window.setInterval(() => {
      void api
        .getBrowserMCPDeps()
        .then((res) => setBrowserDeps(res))
        .catch(() => {});
    }, 2000);
    return () => window.clearInterval(timer);
  }, [browserDeps?.installing]);

  const handleInstallChromium = async () => {
    setError('');
    try {
      const status = await api.installPlaywrightChromium();
      setBrowserDeps(status);
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to install Chromium');
    }
  };

  const handleAdd = async () => {
    setError('');
    setSaving(true);
    try {
      const kvs = parseKeyValueLines(kvText);
      const created = await api.createMCPServer(
        transport === 'stdio'
          ? {
              name: name.trim(),
              transport,
              command: command.trim(),
              args: args.trim() ? args.trim().split(/\s+/) : [],
              env: kvs,
            }
          : {
              name: name.trim(),
              transport,
              url: url.trim(),
              headers: kvs,
            },
      );
      setServers((prev) => [created, ...prev]);
      setName('');
      setCommand('');
      setArgs('');
      setUrl('');
      setKvText('');
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to add MCP server');
    } finally {
      setSaving(false);
    }
  };

  const handleToggle = async (s: MCPServer, enabled: boolean) => {
    try {
      const updated = await api.toggleMCPServer(s.id, enabled);
      setServers((prev) => prev.map((item) => (item.id === s.id ? updated : item)));
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to toggle MCP server');
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await api.deleteMCPServer(id);
      setServers((prev) => prev.filter((item) => item.id !== id));
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to delete MCP server');
    }
  };

  const handleAddPreset = async (preset: (typeof BROWSER_MCP_PRESETS)[number]) => {
    setError('');
    setSaving(true);
    try {
      const created = await api.createMCPServer({
        name: preset.name,
        transport: 'stdio',
        command: preset.command,
        args: [...preset.args],
        env: [],
      });
      setServers((prev) => [created, ...prev]);
    } catch (e) {
      setError(e instanceof Error ? e.message : `Failed to add ${preset.name}`);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="space-y-4">
      <p className="text-xs text-muted-foreground">
        Passed to ACP agent sessions via <code className="font-mono">session/new</code>. Changes apply to newly started
        or resumed sessions. Secret values are stored in SQLite and never returned here.
      </p>

      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-[11px] text-muted-foreground">Browser presets:</span>
        {BROWSER_MCP_PRESETS.map((preset) => {
          const exists = servers.some((s) => s.name === preset.name);
          return (
            <Button
              key={preset.name}
              variant="outline"
              size="xs"
              disabled={saving || exists}
              title={exists ? `${preset.name} already configured` : `${preset.command} ${preset.args.join(' ')}`}
              onClick={() => void handleAddPreset(preset)}
            >
              {exists ? `${preset.name} added` : preset.label}
            </Button>
          );
        })}
      </div>

      {browserDeps && (() => {
        const showNPXWarning = !browserDeps.npx_installed;
        const showPlaywrightNotice =
          browserDeps.npx_installed &&
          (!browserDeps.playwright_chromium_installed || browserDeps.installing || Boolean(browserDeps.install_error));
        const showChromeWarning =
          !browserDeps.chrome_installed && servers.some((s) => s.name === 'chrome-devtools');
        if (!showNPXWarning && !showPlaywrightNotice && !showChromeWarning) return null;
        return (
          <div className="space-y-1.5 rounded-md border border-border bg-muted/30 px-3 py-2 text-[11px] text-muted-foreground">
            {showNPXWarning && (
              <p className="text-amber-600 dark:text-amber-400">
                Node.js (<code className="font-mono">npx</code>) is required to run browser MCP presets.
              </p>
            )}
            {showPlaywrightNotice && (
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span>
                  {browserDeps.installing
                    ? 'Installing Chromium for Playwright MCP...'
                    : browserDeps.playwright_chromium_installed
                      ? 'Playwright Chromium is ready.'
                      : 'Playwright MCP requires Chromium if you want to enable it.'}
                </span>
                {!browserDeps.playwright_chromium_installed && (
                  <Button
                    variant="outline"
                    size="xs"
                    disabled={browserDeps.installing}
                    onClick={() => void handleInstallChromium()}
                  >
                    {browserDeps.installing ? 'Installing...' : 'Install Chromium'}
                  </Button>
                )}
              </div>
            )}
            {browserDeps.install_error && (
              <p className="text-destructive">{browserDeps.install_error}</p>
            )}
            {showChromeWarning && (
              <p className="text-amber-600 dark:text-amber-400">
                Chrome DevTools MCP requires Google Chrome or Chromium installed on this system.
              </p>
            )}
          </div>
        );
      })()}

      <div className="space-y-2 rounded-md border border-border p-3">
        <div className="grid grid-cols-2 gap-2">
          <Input
            placeholder="Name (e.g. github)"
            value={name}
            onChange={(e) => setName(e.target.value)}
            className="h-8 text-xs"
          />
          <Select
            ariaLabel="MCP transport"
            size="default"
            value={transport}
            onValueChange={(v) => setTransport(v as MCPTransport)}
            options={[
              { value: 'stdio', label: 'stdio' },
              { value: 'http', label: 'http' },
              { value: 'sse', label: 'sse' },
            ]}
          />
        </div>
        {transport === 'stdio' ? (
          <div className="grid grid-cols-2 gap-2">
            <Input
              placeholder="Command (e.g. npx)"
              value={command}
              onChange={(e) => setCommand(e.target.value)}
              className="h-8 font-mono text-xs"
            />
            <Input
              placeholder="Args (e.g. -y @pkg/server)"
              value={args}
              onChange={(e) => setArgs(e.target.value)}
              className="h-8 font-mono text-xs"
            />
          </div>
        ) : (
          <Input
            placeholder="https://example.com/mcp"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            className="h-8 font-mono text-xs"
          />
        )}
        <textarea
          rows={2}
          placeholder={
            transport === 'stdio'
              ? 'Env vars (optional, KEY=VALUE per line)'
              : 'Headers (optional, Authorization=Bearer ... per line)'
          }
          value={kvText}
          onChange={(e) => setKvText(e.target.value)}
          className="w-full rounded-md border border-input bg-transparent px-2.5 py-1.5 font-mono text-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring"
        />
        {error && <p className="text-xs text-destructive">{error}</p>}
        <div className="flex justify-end">
          <Button size="xs" disabled={saving || !name.trim()} onClick={() => void handleAdd()}>
            {saving ? 'Adding...' : 'Add server'}
          </Button>
        </div>
      </div>

      <div>
        {servers.length === 0 ? (
          <p className="py-4 text-center text-xs text-muted-foreground">No MCP servers configured.</p>
        ) : (
          servers.map((s) => (
            <Field
              key={s.id}
              label={
                <span className="flex items-center gap-2">
                  <span>{s.name}</span>
                  <Badge variant="outline">{s.transport}</Badge>
                </span>
              }
              hint={
                <span className="font-mono">
                  {s.transport === 'stdio'
                    ? [s.command, ...(s.args ?? [])].filter(Boolean).join(' ')
                    : s.url}
                  {s.env_keys.length > 0 ? ` · env: ${s.env_keys.join(', ')}` : ''}
                  {s.header_keys.length > 0 ? ` · headers: ${s.header_keys.join(', ')}` : ''}
                </span>
              }
            >
              <div className="flex items-center gap-2">
                <Toggle
                  ariaLabel={`Toggle ${s.name}`}
                  checked={s.enabled}
                  onChange={(v) => void handleToggle(s, v)}
                />
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`Delete ${s.name}`}
                  onClick={() => void handleDelete(s.id)}
                >
                  <Trash2 className="size-3.5 text-muted-foreground hover:text-destructive" />
                </Button>
              </div>
            </Field>
          ))
        )}
      </div>
    </div>
  );
}

function QrSvg({ value, size = 168 }: { value: string; size?: number }) {
  const { modules, path } = useMemo(() => {
    const qr = encodeQR(value, { border: 2, ecc: 'M' });
    const parts: string[] = [];
    for (let y = 0; y < qr.size; y++) {
      for (let x = 0; x < qr.size; x++) {
        if (qr.data[y][x]) {
          parts.push(`M${x},${y}h1v1h-1z`);
        }
      }
    }
    return { modules: qr.size, path: parts.join('') };
  }, [value]);

  return (
    <svg
      width={size}
      height={size}
      viewBox={`0 0 ${modules} ${modules}`}
      shapeRendering="crispEdges"
      className="rounded-md bg-white p-1"
      role="img"
      aria-label="Mobile pairing QR code"
    >
      <rect width={modules} height={modules} fill="#ffffff" />
      <path d={path} fill="#000000" />
    </svg>
  );
}

function RemotePairingSection() {
  const [info, setInfo] = useState<RemotePairingInfo | null>(null);
  const [urlInput, setUrlInput] = useState('');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [tsBusy, setTsBusy] = useState(false);
  const [copied, setCopied] = useState<'token' | 'payload' | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [devices, setDevices] = useState<PairedDevice[]>([]);
  const [deviceName, setDeviceName] = useState('');
  const [deviceBusy, setDeviceBusy] = useState(false);
  const [newDeviceToken, setNewDeviceToken] = useState<{ name: string; token: string } | null>(null);

  const load = async () => {
    setLoading(true);
    setError(null);
    try {
      const [data, list] = await Promise.all([
        api.getRemotePairing(),
        api.listPairedDevices().catch(() => [] as PairedDevice[]),
      ]);
      setInfo(data);
      setDevices(list);
      setUrlInput(data.url ?? data.lan_url ?? data.tailscale_url ?? '');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load remote pairing status');
    } finally {
      setLoading(false);
    }
  };

  const handleAddDevice = async () => {
    setDeviceBusy(true);
    setError(null);
    try {
      const res = await api.createPairedDevice(deviceName.trim() || 'Phone / Tablet');
      setDevices((prev) => [res.device, ...prev]);
      setNewDeviceToken({ name: res.device.name, token: res.token });
      setDeviceName('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create paired device');
    } finally {
      setDeviceBusy(false);
    }
  };

  const handleRevokeDevice = async (id: string) => {
    setDeviceBusy(true);
    setError(null);
    try {
      await api.deletePairedDevice(id);
      setDevices((prev) => prev.filter((d) => d.id !== id));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to revoke device');
    } finally {
      setDeviceBusy(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleGenerate = async () => {
    setBusy(true);
    setError(null);
    try {
      const data = await api.generateRemoteToken(urlInput.trim());
      setInfo(data);
      setUrlInput(data.url ?? data.lan_url ?? data.tailscale_url ?? '');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to generate token');
    } finally {
      setBusy(false);
    }
  };

  const handleRevoke = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.deleteRemoteToken();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to revoke token');
    } finally {
      setBusy(false);
    }
  };

  const handleStartTailscale = async () => {
    setTsBusy(true);
    setError(null);
    try {
      const data = await api.startRemoteTailscale();
      setInfo(data);
      setUrlInput((prev) => prev.trim() || data.url || data.tailscale_url || '');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to start Tailscale Serve');
    } finally {
      setTsBusy(false);
    }
  };

  const copyText = async (kind: 'token' | 'payload', text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(kind);
      window.setTimeout(() => setCopied((c) => (c === kind ? null : c)), 1500);
    } catch {
      // ignore clipboard errors
    }
  };

  if (loading) {
    return (
      <div className="flex items-center gap-2 py-6 text-xs text-muted-foreground">
        <Loader2 className="size-3.5 animate-spin" />
        Loading remote pairing status...
      </div>
    );
  }

  const managedByFlag = info?.source === 'flag';
  const ts = info?.tailscale;

  return (
    <div className="space-y-4">
      <Field
        label="Remote Bearer Auth"
        hint="Allow the LiteCode Android app to connect over local Wi-Fi (LAN) or Tailscale using a Bearer token."
      >
        <Badge variant={info?.enabled ? 'success' : 'outline'}>
          {info?.enabled ? (managedByFlag ? 'Enabled (CLI flag)' : 'Enabled') : 'Disabled'}
        </Badge>
      </Field>

      <div className="space-y-1.5 rounded-lg border border-border p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[13px] font-medium">Local Wi-Fi / LAN</span>
            {info?.lan_accessible ? (
              <Badge variant="success">Ready</Badge>
            ) : (
              <Badge variant="warning">Loopback only</Badge>
            )}
          </div>
          {info?.lan_url && urlInput.trim() !== info.lan_url && !managedByFlag && (
            <Button
              variant="ghost"
              size="xs"
              disabled={busy}
              onClick={() => setUrlInput(info.lan_url ?? '')}
            >
              Use LAN URL
            </Button>
          )}
        </div>
        <p className="text-xs text-muted-foreground">
          {info?.lan_accessible
            ? info.lan_url
              ? `Reachable on the same Wi-Fi at ${info.lan_url} (Bearer token required, no Tailscale needed).`
              : 'Listening on LAN interfaces (Bearer token required). Enter your machine LAN IP below.'
            : 'Started with a loopback-only -addr flag. Restart with -addr :27480 to allow local Wi-Fi connections.'}
        </p>
      </div>

      {ts && (
        <div className="space-y-2.5 rounded-lg border border-border p-3">
          <div className="flex items-start justify-between gap-2">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-[13px] font-medium">Tailscale Auto-Tunnel (optional)</span>
                {!ts.installed ? (
                  <Badge variant="outline">Not installed</Badge>
                ) : !ts.running ? (
                  <Badge variant="warning">Not connected</Badge>
                ) : ts.serving ? (
                  <Badge variant="success">Auto-active</Badge>
                ) : ts.needs_setup === 'needs_operator' ? (
                  <Badge variant="warning">One-time permission needed</Badge>
                ) : (
                  <Badge variant="outline">{info?.enabled ? 'Inactive' : 'Ready'}</Badge>
                )}
              </div>
              <p className="mt-0.5 text-xs text-muted-foreground">
                {!ts.installed
                  ? 'Tailscale is not installed on this machine. Install it if you want automatic HTTPS remote access from outside your Wi-Fi — or skip it and connect over local Wi-Fi.'
                  : !ts.running
                    ? 'Tailscale is installed, but not signed in or running yet.'
                    : ts.serving
                      ? `Automatically exposing LiteCode on your tailnet at ${ts.url || 'Tailscale HTTPS'}.`
                      : ts.needs_setup === 'needs_operator'
                        ? 'Allow LiteCode to start Tailscale Serve automatically without sudo.'
                        : info?.enabled
                          ? 'Tailscale is connected, but Serve is not active for this port yet.'
                          : 'Tailscale is connected and will auto-start when you enable Remote Access below.'}
              </p>
            </div>
            <Button
              variant="ghost"
              size="icon-xs"
              title="Refresh Tailscale status"
              aria-label="Refresh Tailscale status"
              disabled={busy || tsBusy}
              onClick={() => void load()}
            >
              <RefreshCw className={cn('size-3.5', (loading || tsBusy) && 'animate-spin')} />
            </Button>
          </div>

          {!ts.installed && (
            <div className="space-y-2 pt-0.5">
              <div className="flex flex-wrap items-center gap-2">
                <a
                  href="https://tailscale.com/download"
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-xs font-medium text-foreground transition-colors hover:bg-accent"
                >
                  <ExternalLink className="size-3" />
                  Install Tailscale
                </a>
                <span className="text-[11px] text-muted-foreground">
                  After installing & signing in, click Refresh above.
                </span>
              </div>
              <CopyCommand command="curl -fsSL https://tailscale.com/install.sh | sh" />
            </div>
          )}

          {ts.installed && !ts.running && (
            <div className="space-y-1.5 pt-0.5">
              <div className="text-[11px] text-muted-foreground">
                Start & sign in to Tailscale, then click Refresh above:
              </div>
              <CopyCommand command="tailscale up" />
            </div>
          )}

          {ts.installed && ts.running && ts.needs_setup === 'needs_operator' && (
            <div className="space-y-2 pt-0.5">
              {ts.operator_cmd && <CopyCommand command={ts.operator_cmd} />}
              <div className="flex items-center gap-2">
                <Button
                  variant="outline"
                  size="xs"
                  disabled={tsBusy || !info?.enabled}
                  onClick={() => void handleStartTailscale()}
                >
                  <RefreshCw className={cn('size-3', tsBusy && 'animate-spin')} />
                  Retry auto-start
                </Button>
                <span className="text-[11px] text-muted-foreground">
                  Run the command once, then click Retry.
                </span>
              </div>
            </div>
          )}

          {ts.installed && ts.running && !ts.serving && ts.needs_setup !== 'needs_operator' && info?.enabled && (
            <div className="space-y-1.5 pt-0.5">
              {ts.error && <p className="text-[11px] text-amber-500">{ts.error}</p>}
              <Button variant="outline" size="xs" disabled={tsBusy} onClick={() => void handleStartTailscale()}>
                <RefreshCw className={cn('size-3', tsBusy && 'animate-spin')} />
                Start Tailscale Serve
              </Button>
            </div>
          )}
        </div>
      )}

      <div className="space-y-2 rounded-lg border border-border p-3">
        <div className="text-[12px] font-medium">Server URL (LAN or Tailscale)</div>
        <Input
          placeholder={info?.lan_url || (ts?.installed ? 'https://my-laptop.tail1234.ts.net' : 'http://192.168.1.10:27480')}
          value={urlInput}
          disabled={managedByFlag || busy}
          onChange={(e) => setUrlInput(e.target.value)}
          className="h-8 font-mono text-xs"
        />
        <p className="text-[11px] text-muted-foreground">
          Leave blank to auto-detect your local Wi-Fi URL (or Tailscale URL when Serve is active), or enter a custom URL.
        </p>

        {error && <p className="text-xs text-destructive">{error}</p>}

        <div className="flex flex-wrap items-center gap-2 pt-1">
          <Button size="xs" disabled={managedByFlag || busy} onClick={() => void handleGenerate()}>
            <RefreshCw className={cn('size-3.5', busy && 'animate-spin')} />
            {info?.enabled ? 'Rotate token & save URL' : 'Enable & generate QR'}
          </Button>
          {info?.enabled && !managedByFlag && (
            <Button variant="outline" size="xs" disabled={busy} onClick={() => void handleRevoke()}>
              <Trash2 className="size-3.5" />
              Revoke access
            </Button>
          )}
        </div>
      </div>

      {info?.enabled && info.qr_payload && (
        <div className="flex flex-col items-center gap-3 rounded-lg border border-border bg-muted/20 p-4 sm:flex-row sm:items-start">
          <QrSvg value={info.qr_payload} />
          <div className="min-w-0 flex-1 space-y-2 text-xs">
            <div className="font-medium text-foreground">Scan with LiteCode Mobile</div>
            <p className="text-muted-foreground">
              Open the Android app and tap <strong>Scan Pairing QR</strong>. Keep this token private.
            </p>
            {info.token && (
              <div className="flex flex-wrap gap-2 pt-1">
                <Button
                  variant="outline"
                  size="xs"
                  onClick={() => void copyText('token', info.token ?? '')}
                >
                  {copied === 'token' ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                  {copied === 'token' ? 'Token copied' : 'Copy token'}
                </Button>
                <Button
                  variant="outline"
                  size="xs"
                  onClick={() => void copyText('payload', info.qr_payload ?? '')}
                >
                  {copied === 'payload' ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                  {copied === 'payload' ? 'JSON copied' : 'Copy pairing JSON'}
                </Button>
              </div>
            )}
          </div>
        </div>
      )}

      <div className="space-y-3 rounded-lg border border-border bg-secondary/20 p-4">
        <div>
          <p className="text-[13px] font-medium">Paired Devices</p>
          <p className="text-xs text-muted-foreground">
            Issue per-device Bearer tokens stored as SHA-256 hashes and revoke them individually.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Input
            value={deviceName}
            onChange={(e) => setDeviceName(e.target.value)}
            placeholder="Device name (e.g. Pixel 9)"
            className="h-8 max-w-xs text-xs"
          />
          <Button size="sm" variant="outline" onClick={() => void handleAddDevice()} disabled={deviceBusy}>
            {deviceBusy ? <Loader2 className="size-3.5 animate-spin" /> : null}
            Add device
          </Button>
        </div>
        {newDeviceToken && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-info/40 bg-info/10 px-3 py-2 text-xs">
            <span className="truncate font-mono">
              <strong>{newDeviceToken.name}:</strong> {newDeviceToken.token}
            </span>
            <Button
              size="xs"
              variant="outline"
              onClick={() => void copyText('token', newDeviceToken.token)}
            >
              {copied === 'token' ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
              Copy
            </Button>
          </div>
        )}
        {devices.length === 0 ? (
          <p className="text-xs text-muted-foreground">No per-device tokens paired yet.</p>
        ) : (
          <div className="divide-y divide-border rounded-md border border-border bg-background/60">
            {devices.map((dev) => (
              <div key={dev.id} className="flex items-center justify-between gap-2 px-3 py-2 text-xs">
                <div className="min-w-0">
                  <p className="truncate font-medium">{dev.name}</p>
                  <p className="text-[11px] text-muted-foreground">
                    Added {new Date(dev.created_at).toLocaleDateString()}
                    {dev.last_seen_at ? ` · Last seen ${new Date(dev.last_seen_at).toLocaleString()}` : ''}
                  </p>
                </div>
                <Button
                  size="xs"
                  variant="outline"
                  className="hover:text-destructive"
                  disabled={deviceBusy}
                  onClick={() => void handleRevokeDevice(dev.id)}
                >
                  Revoke
                </Button>
              </div>
            ))}
          </div>
        )}
      </div>

      <RemoteSSHSection />
    </div>
  );
}

function RemoteSSHSection() {
  const [hosts, setHosts] = useState<RemoteHost[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [testNote, setTestNote] = useState<Record<string, { ok: boolean; text: string }>>({});

  const [name, setName] = useState('');
  const [host, setHost] = useState('');
  const [user, setUser] = useState('');
  const [port, setPort] = useState('22');
  const [remotePort, setRemotePort] = useState('27480');
  const [identityFile, setIdentityFile] = useState('');

  const load = async () => {
    try {
      const list = await api.listRemoteHosts();
      setHosts(list);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load SSH hosts');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !host.trim()) {
      setError('Name and host are required.');
      return;
    }
    setBusyId('create');
    setError(null);
    try {
      const created = await api.createRemoteHost({
        name: name.trim(),
        host: host.trim(),
        user: user.trim() || undefined,
        port: Number(port) || 22,
        remote_port: Number(remotePort) || 27480,
        identity_file: identityFile.trim() || undefined,
      });
      setHosts((prev) => [created, ...prev]);
      setName('');
      setHost('');
      setUser('');
      setPort('22');
      setRemotePort('27480');
      setIdentityFile('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to add SSH host');
    } finally {
      setBusyId(null);
    }
  };

  const handleTest = async (id: string) => {
    setBusyId(id);
    setError(null);
    try {
      const res = await api.testRemoteHost(id);
      setTestNote((prev) => ({
        ...prev,
        [id]: res.ok
          ? {
              ok: true,
              text: [
                res.system ? `SSH OK · ${res.system}` : 'SSH OK',
                res.binary_path ? `litecode: ${res.binary_path}` : 'litecode binary not found yet',
              ].join(' · '),
            }
          : { ok: false, text: res.error || 'SSH test failed' },
      }));
    } catch (err) {
      setTestNote((prev) => ({
        ...prev,
        [id]: { ok: false, text: err instanceof Error ? err.message : 'SSH test failed' },
      }));
    } finally {
      setBusyId(null);
    }
  };

  const handleBootstrap = async (id: string) => {
    setBusyId(id);
    setError(null);
    try {
      const res = await api.bootstrapRemoteHost(id);
      setHosts((prev) => prev.map((h) => (h.id === id ? res.host : h)));
      setTestNote((prev) => ({
        ...prev,
        [id]: { ok: true, text: `Remote server ready · ${res.status}` },
      }));
    } catch (err) {
      setTestNote((prev) => ({
        ...prev,
        [id]: { ok: false, text: err instanceof Error ? err.message : 'Failed to start remote server' },
      }));
    } finally {
      setBusyId(null);
    }
  };

  const handleToggleConnect = async (id: string, currentlyConnected: boolean) => {
    setBusyId(id);
    setError(null);
    try {
      if (currentlyConnected) {
        await api.disconnectRemoteHost(id);
        setHosts((prev) =>
          prev.map((h) => (h.id === id ? { ...h, connected: false, active: false } : h)),
        );
        setTestNote((prev) => ({ ...prev, [id]: { ok: true, text: 'Disconnected' } }));
      } else {
        const res = await api.connectRemoteHost(id);
        setHosts((prev) => prev.map((h) => (h.id === id ? res.host : { ...h, active: false })));
        setTestNote((prev) => ({
          ...prev,
          [id]: { ok: true, text: `Connected via SSH tunnel (127.0.0.1:${res.local_port})` },
        }));
      }
    } catch (err) {
      setTestNote((prev) => ({
        ...prev,
        [id]: { ok: false, text: err instanceof Error ? err.message : 'Tunnel failed' },
      }));
    } finally {
      setBusyId(null);
    }
  };

  const handleDelete = async (id: string) => {
    setBusyId(id);
    setError(null);
    try {
      await api.deleteRemoteHost(id);
      setHosts((prev) => prev.filter((h) => h.id !== id));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete SSH host');
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="space-y-3 rounded-lg border border-border bg-secondary/20 p-4">
      <div>
        <p className="text-[13px] font-medium">Remote SSH Environments</p>
        <p className="text-xs text-muted-foreground">
          Connect to a remote Linux/macOS host running LiteCode over SSH tunnel (T3-style).
          Agents, git worktrees, and workspaces run directly on the remote host.
          Tip: enable <code className="font-mono text-[11px]">ControlMaster</code> in{' '}
          <code className="font-mono text-[11px]">~/.ssh/config</code> for instant reconnects.
        </p>
      </div>

      {error && (
        <div className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
          {error}
        </div>
      )}

      <form onSubmit={(e) => void handleAdd(e)} className="grid grid-cols-1 gap-2 sm:grid-cols-3">
        <Input
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Label (e.g. Prod VPS)"
          className="h-8 text-xs"
        />
        <Input
          value={host}
          onChange={(e) => setHost(e.target.value)}
          placeholder="Host or ssh config alias"
          className="h-8 text-xs"
        />
        <Input
          value={user}
          onChange={(e) => setUser(e.target.value)}
          placeholder="User (optional)"
          className="h-8 text-xs"
        />
        <Input
          value={port}
          onChange={(e) => setPort(e.target.value)}
          placeholder="SSH port (22)"
          className="h-8 text-xs"
        />
        <Input
          value={remotePort}
          onChange={(e) => setRemotePort(e.target.value)}
          placeholder="Remote LiteCode port (27480)"
          className="h-8 text-xs"
        />
        <Input
          value={identityFile}
          onChange={(e) => setIdentityFile(e.target.value)}
          placeholder="Identity file (optional)"
          className="h-8 text-xs"
        />
        <div className="sm:col-span-3">
          <Button type="submit" size="sm" variant="outline" disabled={busyId === 'create'}>
            {busyId === 'create' ? <Loader2 className="size-3.5 animate-spin" /> : null}
            Add SSH Environment
          </Button>
        </div>
      </form>

      {loading ? (
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <Loader2 className="size-3.5 animate-spin" /> Loading SSH environments...
        </div>
      ) : hosts.length === 0 ? (
        <p className="text-xs text-muted-foreground">No remote SSH environments configured yet.</p>
      ) : (
        <div className="divide-y divide-border rounded-md border border-border bg-background/60">
          {hosts.map((item) => {
            const note = testNote[item.id];
            return (
              <div key={item.id} className="space-y-1.5 px-3 py-2.5 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <span className="truncate font-medium">{item.name}</span>
                      <Badge
                        variant="outline"
                        className={cn(
                          'text-[10px]',
                          item.connected
                            ? 'border-emerald-500/40 text-emerald-500'
                            : 'text-muted-foreground',
                        )}
                      >
                        {item.connected ? 'Connected' : 'Disconnected'}
                      </Badge>
                    </div>
                    <p className="truncate font-mono text-[11px] text-muted-foreground">
                      {item.user ? `${item.user}@` : ''}
                      {item.host}:{item.port} → 127.0.0.1:{item.remote_port}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Button
                      size="xs"
                      variant="outline"
                      disabled={busyId === item.id}
                      onClick={() => void handleTest(item.id)}
                    >
                      Test
                    </Button>
                    <Button
                      size="xs"
                      variant="outline"
                      disabled={busyId === item.id}
                      onClick={() => void handleBootstrap(item.id)}
                    >
                      Start Server
                    </Button>
                    <Button
                      size="xs"
                      variant="outline"
                      disabled={busyId === item.id}
                      onClick={() => void handleToggleConnect(item.id, item.connected)}
                    >
                      {item.connected ? 'Disconnect' : 'Connect'}
                    </Button>
                    <Button
                      size="xs"
                      variant="outline"
                      className="hover:text-destructive"
                      disabled={busyId === item.id}
                      onClick={() => void handleDelete(item.id)}
                      aria-label={`Delete ${item.name}`}
                    >
                      <Trash2 className="size-3" />
                    </Button>
                  </div>
                </div>
                {note && (
                  <p className={cn('text-[11px]', note.ok ? 'text-emerald-500' : 'text-destructive')}>
                    {note.text}
                  </p>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
