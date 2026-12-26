import { useEffect, useState, type ReactNode } from 'react';
import { Bell, Blocks, GitBranch, Info, Keyboard, Monitor, Moon, Plug, Sparkles, Sun, Trash2 } from 'lucide-react';
import { api } from '../api';
import { LiteCodeLogo } from '../components/LiteCodeLogo';
import { buildLaunchModels, ProviderMark } from '../components/ModelPickerPopover';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input, Kbd } from '../components/ui/input';
import { Select } from '../components/ui/select';
import type { LiteCodePrefs, ThemeMode } from '../lib/prefs';
import { cn } from '../lib/utils';
import type { ACPOption, ACPStatus, MCPKeyValue, MCPServer, MCPTransport, ProviderInfo, Skill } from '../types/api';

interface SettingsDialogProps {
  acpStatus: ACPStatus | null;
  acpModels: ACPOption[];
  codexModels?: ACPOption[];
  skills: Skill[];
  skillsDir: string;
  prefs: LiteCodePrefs;
  onUpdatePrefs: (patch: Partial<LiteCodePrefs>) => void;
  onClose: () => void;
  onOpenAccount: () => void;
  onOpenSkills: () => void;
}

type Section = 'general' | 'skills' | 'mcp' | 'providers' | 'worktrees' | 'keybindings' | 'about';

const SECTIONS: { id: Section; label: string; icon: ReactNode }[] = [
  { id: 'general', label: 'General', icon: <Monitor className="size-3.5" /> },
  { id: 'skills', label: 'Skills', icon: <Sparkles className="size-3.5" /> },
  { id: 'mcp', label: 'MCP Servers', icon: <Plug className="size-3.5" /> },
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
  codexModels = [],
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
              <Field label="Notification sound" hint="Play a sound when a thread finishes, fails, or needs approval.">
                <Toggle
                  ariaLabel="Notification sound"
                  checked={prefs.notificationSound}
                  onChange={(v) => onUpdatePrefs({ notificationSound: v })}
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
                    ...buildLaunchModels(acpModels, providers, codexModels)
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
                  LiteCode <span className="font-mono text-xs text-muted-foreground">v0.1.3 · alpha</span>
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

  useEffect(() => {
    let cancelled = false;
    void api
      .listMCPServers()
      .then((res) => {
        if (!cancelled) setServers(res.servers ?? []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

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

  return (
    <div className="space-y-4">
      <p className="text-xs text-muted-foreground">
        Passed to ACP agent sessions via <code className="font-mono">session/new</code>. Changes apply to newly started
        or resumed sessions. Secret values are stored in SQLite and never returned here.
      </p>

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
