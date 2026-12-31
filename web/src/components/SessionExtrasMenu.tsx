import { useEffect, useState } from 'react';
import {
  Activity,
  BookmarkPlus,
  CheckCircle2,
  CircleAlert,
  Clock,
  Download,
  ExternalLink,
  Loader2,
  Plus,
  Sparkles,
  Trash2,
} from 'lucide-react';
import { api } from '../api';
import { cn } from '../lib/utils';
import type { PRStatusResponse, PromptTemplate, Session, UsageSummary } from '../types/api';
import { Button } from './ui/button';
import { Dialog } from './ui/dialog';
import { Input } from './ui/input';
import { Tooltip } from './ui/tooltip';

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

interface SessionExtrasMenuProps {
  session: Session;
  isGit: boolean;
  onFixCI?: (prompt: string) => Promise<void> | void;
}

export function SessionExtrasMenu({ session, isGit, onFixCI }: SessionExtrasMenuProps) {
  const [openMenu, setOpenMenu] = useState<'export' | 'ci' | 'usage' | 'templates' | null>(null);
  const [prStatus, setPrStatus] = useState<PRStatusResponse | null>(null);
  const [ciLoading, setCiLoading] = useState(false);
  const [fixingCI, setFixingCI] = useState(false);
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [templates, setTemplates] = useState<PromptTemplate[]>([]);
  const [tplTitle, setTplTitle] = useState('');
  const [tplContent, setTplContent] = useState('');
  const [tplError, setTplError] = useState<string | null>(null);

  useEffect(() => {
    setPrStatus(null);
    if (!isGit) return;
    let cancelled = false;
    api
      .getSessionPRStatus(session.id)
      .then((res) => {
        if (!cancelled) setPrStatus(res);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [session.id, isGit]);

  useEffect(() => {
    let cancelled = false;
    api
      .getWorkspaceUsage(session.workspace_id)
      .then((res) => {
        if (!cancelled) setUsage(res);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [session.workspace_id, session.id]);

  async function refreshCI() {
    setCiLoading(true);
    try {
      const res = await api.getSessionPRStatus(session.id);
      setPrStatus(res);
    } finally {
      setCiLoading(false);
    }
  }

  async function handleFixFailingCI() {
    const failing = prStatus?.checks.find((c) => c.status === 'failing');
    setFixingCI(true);
    try {
      const res = await api.getSessionPRCILogs(session.id, failing?.url);
      const snippet = (res.logs || '').trim().slice(-8000);
      const prompt = [
        `CI check failed on this PR/MR${prStatus?.pr_number ? ` (#${prStatus.pr_number})` : ''}.`,
        failing ? `Failing check: ${failing.name}` : '',
        snippet ? `\n\`\`\`\n${snippet}\n\`\`\`` : '',
        `\nPlease diagnose and fix the failing CI check.`,
      ]
        .filter(Boolean)
        .join('\n');
      setOpenMenu(null);
      if (onFixCI) {
        await onFixCI(prompt);
      } else {
        await api.sendSessionPrompt(session.id, prompt);
      }
    } finally {
      setFixingCI(false);
    }
  }

  async function openTemplates() {
    setOpenMenu('templates');
    setTplError(null);
    try {
      setTemplates(await api.listPromptTemplates());
    } catch (err) {
      setTplError(err instanceof Error ? err.message : 'Failed to load templates');
    }
  }

  async function handleAddTemplate() {
    const title = tplTitle.trim();
    const content = tplContent.trim();
    if (!title || !content) return;
    setTplError(null);
    try {
      const created = await api.createPromptTemplate(title, content);
      setTemplates((prev) => [created, ...prev]);
      setTplTitle('');
      setTplContent('');
    } catch (err) {
      setTplError(err instanceof Error ? err.message : 'Failed to create template');
    }
  }

  async function handleDeleteTemplate(id: string) {
    try {
      await api.deletePromptTemplate(id);
      setTemplates((prev) => prev.filter((t) => t.id !== id));
    } catch (err) {
      setTplError(err instanceof Error ? err.message : 'Failed to delete template');
    }
  }

  function triggerExport(format: 'md' | 'json') {
    const a = document.createElement('a');
    a.href = api.getSessionExportUrl(session.id, format, true);
    a.download = `litecode-${session.id}.${format}`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setOpenMenu(null);
  }

  return (
    <div className="relative flex items-center gap-0.5">
      {/* PR CI Status pill */}
      {isGit && prStatus?.has_pr && (
        <div className="relative">
          <Tooltip content={`PR #${prStatus.pr_number ?? ''} CI status: ${prStatus.overall}`} side="bottom" triggerClassName="inline-flex shrink-0">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                const next = openMenu === 'ci' ? null : 'ci';
                setOpenMenu(next);
                if (next === 'ci') void refreshCI();
              }}
              className="gap-1 px-2 text-xs"
            >
            {prStatus.overall === 'passing' ? (
              <CheckCircle2 className="size-3.5 text-success" />
            ) : prStatus.overall === 'failing' ? (
              <CircleAlert className="size-3.5 text-destructive" />
            ) : (
              <Clock className="size-3.5 text-warning" />
            )}
            <span className="hidden lg:inline">
              {prStatus.pr_number ? `#${prStatus.pr_number}` : 'CI'}
            </span>
          </Button>
          </Tooltip>
          {openMenu === 'ci' && (
            <div className="absolute right-0 top-full z-50 mt-1 w-72 rounded-md border border-border bg-popover p-2.5 text-xs shadow-lg">
              <div className="mb-2 flex items-center justify-between gap-2">
                <div className="truncate font-medium text-foreground">
                  {prStatus.pr_number ? `PR #${prStatus.pr_number}` : 'Pull Request'} · {prStatus.overall}
                </div>
                <div className="flex items-center gap-1">
                  {ciLoading && <Loader2 className="size-3 animate-spin text-muted-foreground" />}
                  {prStatus.pr_url && (
                    <a
                      href={prStatus.pr_url}
                      target="_blank"
                      rel="noreferrer"
                      className="text-muted-foreground hover:text-foreground"
                      title="Open PR/MR"
                    >
                      <ExternalLink className="size-3.5" />
                    </a>
                  )}
                </div>
              </div>
              {prStatus.checks.length === 0 ? (
                <p className="text-muted-foreground">No CI checks reported yet.</p>
              ) : (
                <ul className="mb-2 max-h-48 space-y-1 overflow-auto">
                  {prStatus.checks.map((c, idx) => (
                    <li key={`${c.name}-${idx}`} className="flex items-center gap-1.5">
                      {c.status === 'passing' ? (
                        <CheckCircle2 className="size-3 shrink-0 text-success" />
                      ) : c.status === 'failing' ? (
                        <CircleAlert className="size-3 shrink-0 text-destructive" />
                      ) : (
                        <Clock className="size-3 shrink-0 text-warning" />
                      )}
                      <span className="truncate text-foreground">{c.name}</span>
                    </li>
                  ))}
                </ul>
              )}
              {prStatus.overall === 'failing' && (
                <Button
                  size="xs"
                  variant="destructive"
                  className="w-full"
                  disabled={fixingCI}
                  onClick={() => void handleFixFailingCI()}
                >
                  {fixingCI ? (
                    <Loader2 className="size-3 animate-spin" />
                  ) : (
                    <Sparkles className="size-3" />
                  )}
                  Fix Failing CI
                </Button>
              )}
            </div>
          )}
        </div>
      )}

      {/* Workspace Usage pill */}
      {usage && usage.total_tokens > 0 && (
        <div className="relative">
          <Tooltip content="Workspace token usage summary" side="bottom" triggerClassName="inline-flex shrink-0">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setOpenMenu((m) => (m === 'usage' ? null : 'usage'))}
              className="gap-1 px-2 text-xs text-muted-foreground"
            >
              <Activity className="size-3.5" />
              <span className="hidden lg:inline font-mono">{formatTokens(usage.total_tokens)}</span>
            </Button>
          </Tooltip>
          {openMenu === 'usage' && (
            <div className="absolute right-0 top-full z-50 mt-1 w-64 rounded-md border border-border bg-popover p-2.5 text-xs shadow-lg">
              <div className="mb-1.5 font-medium text-foreground">Workspace Usage</div>
              <div className="mb-2 grid grid-cols-2 gap-1 text-muted-foreground">
                <span>Total:</span>
                <span className="text-right font-mono text-foreground">
                  {usage.total_tokens.toLocaleString()}
                </span>
                <span>Input / Output:</span>
                <span className="text-right font-mono text-foreground">
                  {formatTokens(usage.input_tokens)} / {formatTokens(usage.output_tokens)}
                </span>
                <span>Turns / Sessions:</span>
                <span className="text-right font-mono text-foreground">
                  {usage.turns} / {usage.sessions ?? 0}
                </span>
              </div>
              {usage.by_model && usage.by_model.length > 0 && (
                <div className="border-t border-border pt-1.5">
                  {usage.by_model.map((m) => (
                    <div key={m.model_id || 'default'} className="flex items-center justify-between gap-2 py-0.5">
                      <span className="truncate text-muted-foreground">{m.model_id || 'default'}</span>
                      <span className="font-mono text-foreground">{formatTokens(m.total_tokens)}</span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {/* Prompt Templates manager button */}
      <Tooltip content="Manage prompt templates (used in / menu)" side="bottom" triggerClassName="inline-flex shrink-0">
        <Button
          variant="ghost"
          size="icon-sm"
          onClick={() => void openTemplates()}
          className={cn(openMenu === 'templates' && 'bg-accent text-foreground')}
        >
          <BookmarkPlus className="size-4" />
        </Button>
      </Tooltip>

      {/* Export Thread button */}
      <div className="relative">
        <Tooltip content="Export thread (Markdown / JSON)" side="bottom" triggerClassName="inline-flex shrink-0">
          <Button
            variant="ghost"
            size="icon-sm"
            onClick={() => setOpenMenu((m) => (m === 'export' ? null : 'export'))}
            className={cn(openMenu === 'export' && 'bg-accent text-foreground')}
          >
            <Download className="size-4" />
          </Button>
        </Tooltip>
        {openMenu === 'export' && (
          <div className="absolute right-0 top-full z-50 mt-1 flex w-44 flex-col rounded-md border border-border bg-popover p-1 text-xs shadow-lg">
            <button
              type="button"
              onClick={() => triggerExport('md')}
              className="cursor-pointer rounded px-2 py-1.5 text-left hover:bg-accent"
            >
              Export Markdown (.md)
            </button>
            <button
              type="button"
              onClick={() => triggerExport('json')}
              className="cursor-pointer rounded px-2 py-1.5 text-left hover:bg-accent"
            >
              Export JSON (.json)
            </button>
          </div>
        )}
      </div>

      {/* Prompt Templates Dialog */}
      {openMenu === 'templates' && (
        <Dialog
          onClose={() => setOpenMenu(null)}
          title="Prompt Templates"
          description="Save reusable prompts and insert them anytime with / in the composer."
        >
        <div className="space-y-3">
          {tplError && <p className="text-xs text-destructive">{tplError}</p>}
          <div className="space-y-2 rounded-md border border-border p-2.5">
            <Input
              value={tplTitle}
              onChange={(e) => setTplTitle(e.target.value)}
              placeholder="Shortcut title (e.g. review-pr)"
              className="h-8 text-xs"
            />
            <textarea
              value={tplContent}
              onChange={(e) => setTplContent(e.target.value)}
              placeholder="Prompt content..."
              rows={3}
              className="w-full rounded-md border border-border bg-background px-2.5 py-1.5 text-xs focus:outline-none focus:ring-1 focus:ring-ring"
            />
            <div className="flex justify-end">
              <Button
                size="xs"
                disabled={!tplTitle.trim() || !tplContent.trim()}
                onClick={() => void handleAddTemplate()}
              >
                <Plus className="size-3" />
                Add Template
              </Button>
            </div>
          </div>
          {templates.length === 0 ? (
            <p className="py-2 text-center text-xs text-muted-foreground">
              No saved templates yet.
            </p>
          ) : (
            <ul className="max-h-60 space-y-1.5 overflow-auto">
              {templates.map((t) => (
                <li
                  key={t.id}
                  className="flex items-start justify-between gap-2 rounded-md border border-border px-2.5 py-2 text-xs"
                >
                  <div className="min-w-0 flex-1">
                    <div className="font-mono font-medium text-foreground">/{t.title}</div>
                    <p className="mt-0.5 line-clamp-2 text-muted-foreground">{t.content}</p>
                  </div>
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    title="Delete template"
                    onClick={() => void handleDeleteTemplate(t.id)}
                    className="hover:text-destructive"
                  >
                    <Trash2 className="size-3.5" />
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </div>
      </Dialog>
      )}
    </div>
  );
}
