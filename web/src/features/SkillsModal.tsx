import { useMemo, useState } from 'react';
import {
  Check,
  Code2,
  Download,
  Eye,
  FolderGit2,
  Globe,
  Link2,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
} from 'lucide-react';
import { api } from '../api';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input } from '../components/ui/input';
import { cn } from '../lib/utils';
import type { Skill, SkillTemplate } from '../types/api';

interface SkillsModalProps {
  skills: Skill[];
  templates: SkillTemplate[];
  globalDir: string;
  loading?: boolean;
  onRefresh: () => Promise<void>;
  onClose: () => void;
}

type Tab = 'installed' | 'library' | 'add';

export function SkillsModal({
  skills,
  templates,
  globalDir,
  loading = false,
  onRefresh,
  onClose,
}: SkillsModalProps) {
  const [tab, setTab] = useState<Tab>(skills.length > 0 ? 'installed' : 'library');
  const [query, setQuery] = useState('');
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // Editing / viewing an installed skill's SKILL.md
  const [editingSkill, setEditingSkill] = useState<Skill | null>(null);
  const [editContent, setEditContent] = useState('');
  const [savingEdit, setSavingEdit] = useState(false);

  // Previewing a template's SKILL.md
  const [previewTemplateId, setPreviewTemplateId] = useState<string | null>(null);

  // Import from GitHub / URL
  const [importSource, setImportSource] = useState('');
  const [importId, setImportId] = useState('');
  const [importEnabled, setImportEnabled] = useState(true);
  const [importing, setImporting] = useState(false);

  // Create custom skill
  const [newName, setNewName] = useState('');
  const [newDesc, setNewDesc] = useState('');
  const [newHint, setNewHint] = useState('');
  const [newBody, setNewBody] = useState('');
  const [newEnabled, setNewEnabled] = useState(true);
  const [creating, setCreating] = useState(false);

  const installedById = useMemo(
    () => new Map(skills.map((s) => [s.id, s])),
    [skills],
  );

  const activeCount = useMemo(
    () => skills.filter((s) => s.enabled).length,
    [skills],
  );

  const filteredSkills = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return skills;
    return skills.filter(
      (s) =>
        s.id.toLowerCase().includes(q) ||
        s.name.toLowerCase().includes(q) ||
        s.description.toLowerCase().includes(q) ||
        s.source.toLowerCase().includes(q),
    );
  }, [skills, query]);

  const filteredTemplates = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return templates;
    return templates.filter(
      (t) =>
        t.id.toLowerCase().includes(q) ||
        t.name.toLowerCase().includes(q) ||
        t.description.toLowerCase().includes(q) ||
        t.category.toLowerCase().includes(q) ||
        (t.tags ?? []).some((tag) => tag.toLowerCase().includes(q)),
    );
  }, [templates, query]);

  async function handleToggle(skill: Skill) {
    setBusyId(skill.id);
    setError(null);
    setNotice(null);
    try {
      await api.toggleSkill(skill.id, !skill.enabled);
      await onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to toggle skill');
    } finally {
      setBusyId(null);
    }
  }

  async function handleDelete(skill: Skill) {
    setBusyId(skill.id);
    setError(null);
    setNotice(null);
    try {
      await api.deleteSkill(skill.id);
      if (editingSkill?.id === skill.id) setEditingSkill(null);
      await onRefresh();
      setNotice(`Removed @${skill.id}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete skill');
    } finally {
      setBusyId(null);
    }
  }

  async function handleInstallTemplate(tpl: SkillTemplate, enableNow: boolean) {
    setBusyId(`tpl:${tpl.id}`);
    setError(null);
    setNotice(null);
    try {
      await api.installSkillTemplate(tpl.id, enableNow);
      await onRefresh();
      setNotice(
        enableNow
          ? `Installed @${tpl.id} and enabled globally.`
          : `Installed @${tpl.id} (use @${tpl.id} in chat or enable globally).`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to install skill');
    } finally {
      setBusyId(null);
    }
  }

  async function handleSaveEdit() {
    if (!editingSkill) return;
    setSavingEdit(true);
    setError(null);
    setNotice(null);
    try {
      await api.updateSkill(editingSkill.id, editContent);
      await onRefresh();
      setNotice(`Saved @${editingSkill.id}/SKILL.md`);
      setEditingSkill(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save SKILL.md');
    } finally {
      setSavingEdit(false);
    }
  }

  async function handleImport(e: React.FormEvent) {
    e.preventDefault();
    if (!importSource.trim()) return;
    setImporting(true);
    setError(null);
    setNotice(null);
    try {
      const res = await api.importSkill(importSource.trim(), {
        id: importId.trim() || undefined,
        enabled: importEnabled,
      });
      await onRefresh();
      setImportSource('');
      setImportId('');
      setNotice(`Imported @${res.skill.id} from ${res.fetched_url}`);
      setTab('installed');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to import skill');
    } finally {
      setImporting(false);
    }
  }

  async function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    if (!newName.trim() || !newBody.trim()) return;
    setCreating(true);
    setError(null);
    setNotice(null);
    try {
      const created = await api.createSkill({
        name: newName.trim(),
        description: newDesc.trim(),
        argument_hint: newHint.trim(),
        body: newBody.trim(),
        enabled: newEnabled,
      });
      await onRefresh();
      setNewName('');
      setNewDesc('');
      setNewHint('');
      setNewBody('');
      setNotice(`Created global skill @${created.id}`);
      setTab('installed');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create skill');
    } finally {
      setCreating(false);
    }
  }

  return (
    <Dialog
      title="Global & Workspace Skills"
      description={
        <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
          <span>
            Enable a skill to auto-inject its <code className="font-mono">SKILL.md</code> into every session, or invoke any skill on demand with <code className="font-mono">@skill-name</code>.
          </span>
        </span>
      }
      onClose={onClose}
      className="max-w-[780px]"
    >
      <div className="flex h-[540px] flex-col">
        {/* Top Tabs & Search */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-5 py-2.5">
          <div className="flex items-center gap-1">
            <TabButton active={tab === 'installed'} onClick={() => { setTab('installed'); setEditingSkill(null); }}>
              <Sparkles className="size-3.5" />
              Installed
              <span className="rounded bg-muted px-1.5 py-px font-mono text-[10px]">
                {skills.length}
              </span>
            </TabButton>
            <TabButton active={tab === 'library'} onClick={() => { setTab('library'); setEditingSkill(null); }}>
              <Download className="size-3.5" />
              Library
              <span className="rounded bg-muted px-1.5 py-px font-mono text-[10px]">
                {templates.length}
              </span>
            </TabButton>
            <TabButton active={tab === 'add'} onClick={() => { setTab('add'); setEditingSkill(null); }}>
              <Plus className="size-3.5" />
              Import / Create
            </TabButton>
          </div>

          <div className="flex items-center gap-1.5">
            {tab !== 'add' && !editingSkill && (
              <label className="flex h-7 w-48 items-center gap-1.5 rounded-md border border-input bg-card px-2 text-xs text-muted-foreground focus-within:border-ring">
                <Search className="size-3 shrink-0" />
                <input
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="Filter skills…"
                  className="min-w-0 flex-1 bg-transparent text-xs text-foreground outline-none placeholder:text-muted-foreground"
                />
              </label>
            )}
            <Button
              variant="ghost"
              size="icon-xs"
              title="Rescan SKILL.md folders"
              disabled={loading}
              onClick={() => void onRefresh()}
            >
              <RefreshCw className={cn('size-3.5', loading && 'animate-spin')} />
            </Button>
          </div>
        </div>

        {(error || notice) && (
          <div className="border-b border-border px-5 py-2 text-xs">
            {error && <p className="text-destructive">{error}</p>}
            {notice && <p className="text-success">{notice}</p>}
          </div>
        )}

        {/* Body */}
        <div className="min-h-0 flex-1 overflow-y-auto p-5">
          {editingSkill ? (
            <div className="flex h-full flex-col gap-3">
              <div className="flex items-center justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="font-mono text-sm font-semibold">@{editingSkill.id}</span>
                    <Badge variant={editingSkill.editable ? 'info' : 'outline'}>
                      {editingSkill.editable ? 'Editable SKILL.md' : 'Read-only'}
                    </Badge>
                  </div>
                  <p className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground">
                    {editingSkill.path}
                  </p>
                </div>
                <div className="flex items-center gap-1.5">
                  <Button variant="ghost" size="xs" onClick={() => setEditingSkill(null)}>
                    Back
                  </Button>
                  {editingSkill.editable && (
                    <Button
                      size="xs"
                      disabled={savingEdit || !editContent.trim()}
                      onClick={() => void handleSaveEdit()}
                    >
                      {savingEdit && <Loader2 className="size-3 animate-spin" />}
                      Save SKILL.md
                    </Button>
                  )}
                </div>
              </div>
              <textarea
                value={editContent}
                readOnly={!editingSkill.editable}
                onChange={(e) => setEditContent(e.target.value)}
                spellCheck={false}
                className="min-h-[340px] flex-1 resize-none rounded-lg border border-input bg-card p-3 font-mono text-xs leading-relaxed text-foreground outline-none focus:border-ring"
              />
            </div>
          ) : tab === 'installed' ? (
            filteredSkills.length === 0 ? (
              <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
                <div className="flex size-10 items-center justify-center rounded-xl border border-border bg-muted/40">
                  <Sparkles className="size-5 text-amber-400" />
                </div>
                <div className="max-w-sm space-y-1">
                  <p className="text-sm font-medium">
                    {skills.length === 0 ? 'No global or workspace skills installed yet' : 'No matching skills'}
                  </p>
                  <p className="text-xs text-muted-foreground">
                    {skills.length === 0
                      ? 'Install Ponytail or other starter skills from the Library, import any GitHub SKILL.md repo, or create your own.'
                      : 'Try a different search query.'}
                  </p>
                </div>
                {skills.length === 0 && (
                  <div className="mt-1 flex flex-wrap items-center justify-center gap-2">
                    {templates[0] && (
                      <Button
                        size="sm"
                        disabled={busyId !== null}
                        onClick={() => void handleInstallTemplate(templates[0], true)}
                      >
                        {busyId === `tpl:${templates[0].id}` ? (
                          <Loader2 className="size-3.5 animate-spin" />
                        ) : (
                          <Sparkles className="size-3.5" />
                        )}
                        Install Ponytail & Enable
                      </Button>
                    )}
                    <Button variant="outline" size="sm" onClick={() => setTab('library')}>
                      Browse Library
                    </Button>
                  </div>
                )}
              </div>
            ) : (
              <div className="space-y-2.5">
                {filteredSkills.map((sk) => {
                  const isBusy = busyId === sk.id;
                  return (
                    <div
                      key={`${sk.scope}:${sk.id}`}
                      className={cn(
                        'rounded-xl border p-3.5 transition-colors',
                        sk.enabled
                          ? 'border-amber-500/35 bg-amber-500/[0.04]'
                          : 'border-border bg-card/60',
                      )}
                    >
                      <div className="flex items-start justify-between gap-3">
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-mono text-[13px] font-semibold text-foreground">
                              @{sk.id}
                            </span>
                            {sk.name && sk.name.toLowerCase() !== sk.id.toLowerCase() && (
                              <span className="text-xs text-muted-foreground">· {sk.name}</span>
                            )}
                            {sk.enabled && (
                              <Badge variant="warning">Always On</Badge>
                            )}
                            <Badge variant="outline">
                              {sk.scope === 'workspace' ? (
                                <>
                                  <FolderGit2 className="size-2.5" />
                                  Project
                                </>
                              ) : (
                                <>
                                  <Globe className="size-2.5" />
                                  {sk.source === 'litecode' ? 'Global' : `Global (${sk.source})`}
                                </>
                              )}
                            </Badge>
                            {sk.argument_hint && (
                              <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                                {sk.argument_hint}
                              </code>
                            )}
                          </div>
                          {sk.description && (
                            <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                              {sk.description}
                            </p>
                          )}
                          <p className="mt-1.5 truncate font-mono text-[10.5px] text-muted-foreground/75">
                            {sk.path}
                          </p>
                        </div>

                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            role="switch"
                            aria-checked={sk.enabled}
                            disabled={isBusy}
                            title={
                              sk.enabled
                                ? 'Always-on globally (click to switch to @mention only)'
                                : 'On-demand via @mention (click to auto-enable globally)'
                            }
                            onClick={() => void handleToggle(sk)}
                            className={cn(
                              'relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border border-transparent transition-colors disabled:opacity-50',
                              sk.enabled ? 'bg-amber-500' : 'bg-muted',
                            )}
                          >
                            <span
                              className={cn(
                                'size-4 rounded-full bg-background shadow-xs transition-transform',
                                sk.enabled ? 'translate-x-4' : 'translate-x-0.5',
                              )}
                            />
                          </button>
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            title={sk.editable ? 'Edit SKILL.md' : 'View SKILL.md'}
                            onClick={() => {
                              setEditingSkill(sk);
                              setEditContent(sk.content);
                            }}
                          >
                            {sk.editable ? <Pencil className="size-3.5" /> : <Eye className="size-3.5" />}
                          </Button>
                          {sk.editable && (
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              title="Delete global skill"
                              disabled={isBusy}
                              onClick={() => void handleDelete(sk)}
                              className="hover:text-destructive"
                            >
                              <Trash2 className="size-3.5" />
                            </Button>
                          )}
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            )
          ) : tab === 'library' ? (
            <div className="space-y-3">
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                {filteredTemplates.map((tpl) => {
                  const installed = installedById.get(tpl.id);
                  const isBusy = busyId === `tpl:${tpl.id}` || busyId === tpl.id;
                  const previewOpen = previewTemplateId === tpl.id;
                  return (
                    <div
                      key={tpl.id}
                      className={cn(
                        'flex flex-col rounded-xl border p-3.5 transition-colors',
                        installed?.enabled
                          ? 'border-amber-500/35 bg-amber-500/[0.04]'
                          : 'border-border bg-card/60',
                      )}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-mono text-[13px] font-semibold">@{tpl.id}</span>
                            <Badge variant="outline">{tpl.category}</Badge>
                          </div>
                          <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                            {tpl.description}
                          </p>
                        </div>
                      </div>

                      <div className="mt-2 flex flex-wrap items-center gap-1">
                        {tpl.argument_hint && (
                          <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                            {tpl.argument_hint}
                          </code>
                        )}
                        {tpl.source_repo && (
                          <span className="font-mono text-[10px] text-muted-foreground/80">
                            {tpl.source_repo}
                          </span>
                        )}
                      </div>

                      {previewOpen && (
                        <pre className="mt-2.5 max-h-40 overflow-y-auto whitespace-pre-wrap rounded-lg border border-border bg-background/80 p-2.5 font-mono text-[10.5px] leading-relaxed text-muted-foreground">
                          {tpl.content.trim()}
                        </pre>
                      )}

                      <div className="mt-auto flex items-center justify-between gap-2 pt-3">
                        <Button
                          variant="ghost"
                          size="xs"
                          onClick={() => setPreviewTemplateId(previewOpen ? null : tpl.id)}
                          className="h-7 px-2 text-[11px] text-muted-foreground"
                        >
                          <Code2 className="size-3" />
                          {previewOpen ? 'Hide SKILL.md' : 'Preview'}
                        </Button>

                        {installed ? (
                          <div className="flex items-center gap-1.5">
                            <Badge variant={installed.enabled ? 'success' : 'secondary'}>
                              <Check className="size-3" />
                              {installed.enabled ? 'Active' : 'Installed'}
                            </Badge>
                            <Button
                              variant="outline"
                              size="xs"
                              disabled={isBusy}
                              onClick={() => void handleToggle(installed)}
                              className="h-7 text-[11px]"
                            >
                              {installed.enabled ? 'Disable' : 'Enable'}
                            </Button>
                          </div>
                        ) : (
                          <div className="flex items-center gap-1">
                            <Button
                              variant="outline"
                              size="xs"
                              disabled={isBusy}
                              onClick={() => void handleInstallTemplate(tpl, false)}
                              title="Install for on-demand @mention"
                              className="h-7 text-[11px]"
                            >
                              Install
                            </Button>
                            <Button
                              size="xs"
                              disabled={isBusy}
                              onClick={() => void handleInstallTemplate(tpl, true)}
                              title="Install and enable globally for all threads"
                              className="h-7 text-[11px]"
                            >
                              {isBusy ? <Loader2 className="size-3 animate-spin" /> : <Sparkles className="size-3" />}
                              Enable
                            </Button>
                          </div>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          ) : (
            <div className="space-y-5">
              {/* Import from GitHub / URL */}
              <form
                onSubmit={(e) => void handleImport(e)}
                className="space-y-3 rounded-xl border border-border bg-card/60 p-4"
              >
                <div className="flex items-center gap-2">
                  <Link2 className="size-4 text-info" />
                  <div>
                    <h3 className="text-[13px] font-semibold">Import from GitHub or URL</h3>
                    <p className="text-xs text-muted-foreground">
                      Paste a GitHub repo (e.g. <code className="font-mono">DietrichGebert/ponytail</code>) or any raw <code className="font-mono">SKILL.md</code> URL.
                    </p>
                  </div>
                </div>
                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                  <div className="sm:col-span-2">
                    <Input
                      value={importSource}
                      onChange={(e) => setImportSource(e.target.value)}
                      placeholder="DietrichGebert/ponytail or https://github.com/owner/repo"
                      className="h-8 font-mono text-xs"
                    />
                  </div>
                  <Input
                    value={importId}
                    onChange={(e) => setImportId(e.target.value)}
                    placeholder="Custom @slug (optional)"
                    className="h-8 font-mono text-xs"
                  />
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
                    <input
                      type="checkbox"
                      checked={importEnabled}
                      onChange={(e) => setImportEnabled(e.target.checked)}
                      className="rounded border-input"
                    />
                    Enable globally (Always On) after import
                  </label>
                  <Button type="submit" size="xs" disabled={importing || !importSource.trim()}>
                    {importing ? <Loader2 className="size-3.5 animate-spin" /> : <Download className="size-3.5" />}
                    {importing ? 'Fetching SKILL.md…' : 'Import Skill'}
                  </Button>
                </div>
              </form>

              {/* Create Custom Skill */}
              <form
                onSubmit={(e) => void handleCreate(e)}
                className="space-y-3 rounded-xl border border-border bg-card/60 p-4"
              >
                <div className="flex items-center gap-2">
                  <Plus className="size-4 text-amber-400" />
                  <div>
                    <h3 className="text-[13px] font-semibold">Create Custom Global Skill</h3>
                    <p className="text-xs text-muted-foreground">
                      Saves as <code className="font-mono">{globalDir || '~/.litecode/skills'}/&lt;slug&gt;/SKILL.md</code>.
                    </p>
                  </div>
                </div>
                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                  <Input
                    value={newName}
                    onChange={(e) => setNewName(e.target.value)}
                    placeholder="Skill name (e.g. go-clean)"
                    className="h-8 text-xs"
                  />
                  <Input
                    value={newDesc}
                    onChange={(e) => setNewDesc(e.target.value)}
                    placeholder="Short description"
                    className="h-8 text-xs"
                  />
                  <Input
                    value={newHint}
                    onChange={(e) => setNewHint(e.target.value)}
                    placeholder="Arg hint (optional, e.g. [strict])"
                    className="h-8 font-mono text-xs"
                  />
                </div>
                <textarea
                  rows={5}
                  value={newBody}
                  onChange={(e) => setNewBody(e.target.value)}
                  placeholder="# My Skill&#10;&#10;Write clear instructions for the AI agent to follow whenever this skill is active or @mentioned..."
                  className="w-full resize-y rounded-lg border border-input bg-background/70 p-2.5 font-mono text-xs leading-relaxed text-foreground outline-none placeholder:text-muted-foreground focus:border-ring"
                />
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
                    <input
                      type="checkbox"
                      checked={newEnabled}
                      onChange={(e) => setNewEnabled(e.target.checked)}
                      className="rounded border-input"
                    />
                    Enable globally (Always On)
                  </label>
                  <Button
                    type="submit"
                    size="xs"
                    disabled={creating || !newName.trim() || !newBody.trim()}
                  >
                    {creating ? <Loader2 className="size-3.5 animate-spin" /> : <Plus className="size-3.5" />}
                    Create Global Skill
                  </Button>
                </div>
              </form>
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex items-center justify-between gap-3 border-t border-border px-5 py-2.5 text-[11px] text-muted-foreground">
          <span className="truncate font-mono" title={globalDir}>
            {globalDir || '~/.litecode/skills'}
          </span>
          <span className="shrink-0">
            {activeCount} always-on · {skills.length} installed
          </span>
        </div>
      </div>
    </Dialog>
  );
}

function TabButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors',
        active
          ? 'bg-accent text-accent-foreground'
          : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground',
      )}
    >
      {children}
    </button>
  );
}
