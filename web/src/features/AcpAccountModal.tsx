import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import {
  ArrowUpDown,
  Box,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Code2,
  Download,
  Globe,
  Info,
  LayoutGrid,
  Loader2,
  LogIn,
  LogOut,
  Pencil,
  Plus,
  Search,
  ShieldCheck,
  Star,
  Trash2,
  Users,
  X,
  Zap,
} from 'lucide-react';
import { api } from '../api';
import { useSessionStream } from '../hooks/useSessionStream';
import { ProviderMark } from '../components/ModelPickerPopover';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input } from '../components/ui/input';
import { Select } from '../components/ui/select';
import { cn } from '../lib/utils';
import type { ACPStatus, CustomProvider, ProviderAccount } from '../types/api';

type FilterTab = 'all' | 'official' | 'community' | 'custom';
type SortMode = 'name' | 'status';
type SectionKey = 'official' | 'community' | 'custom' | 'other';

interface AcpAccountModalProps {
  status: ACPStatus | null;
  onClose: () => void;
  onRefresh: () => Promise<void>;
}

function accountStatusRank(acc: ProviderAccount): number {
  if (acc.installed && acc.authenticated) return 0;
  if (acc.installed) return 1;
  return 2;
}

function matchQuery(query: string, ...fields: (string | undefined)[]): boolean {
  if (!query) return true;
  return fields.some((f) => f?.toLowerCase().includes(query));
}

export function AcpAccountModal({ status, onClose, onRefresh }: AcpAccountModalProps) {
  const [accounts, setAccounts] = useState<ProviderAccount[]>([]);
  const [customProviders, setCustomProviders] = useState<CustomProvider[]>([]);
  const [loading, setLoading] = useState(true);
  const [filter, setFilter] = useState<FilterTab>('all');
  const [search, setSearch] = useState('');
  const [sortBy, setSortBy] = useState<SortMode>('name');
  const [collapsed, setCollapsed] = useState<Record<SectionKey, boolean>>({
    official: false,
    community: false,
    custom: false,
    other: false,
  });

  const [showAddApi, setShowAddApi] = useState(false);
  const [editingApiId, setEditingApiId] = useState<string | null>(null);
  const [apiName, setApiName] = useState('');
  const [apiBaseUrl, setApiBaseUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [apiModel, setApiModel] = useState('');
  const [apiCategory, setApiCategory] = useState<'custom' | 'other'>('custom');
  const [savingApi, setSavingApi] = useState(false);
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResults, setTestResults] = useState<Record<string, { ok: boolean; message: string }>>({});
  const [confirmDeleteApiId, setConfirmDeleteApiId] = useState<string | null>(null);

  const [activeTerm, setActiveTerm] = useState<{
    provider: string;
    sessionId: string;
    cmd: string;
    mode: 'login' | 'install';
    runId: number;
  } | null>(
    status?.login_running
      ? { provider: 'agy', sessionId: 'acp-login', cmd: 'agy acp --login', mode: 'login', runId: 1 }
      : null,
  );
  const [termClosed, setTermClosed] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [confirmLogoutId, setConfirmLogoutId] = useState<string | null>(null);
  const [loginInput, setLoginInput] = useState('');
  const [error, setError] = useState<string | null>(null);

  const termContainerRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const pendingChunksRef = useRef<string[]>([]);
  const activeTermRef = useRef(activeTerm);
  activeTermRef.current = activeTerm;

  const loadAccounts = useCallback(async () => {
    try {
      const [accRes, customRes] = await Promise.all([
        api.listAccounts(),
        api.listCustomProviders(),
      ]);
      setAccounts(accRes.accounts);
      setCustomProviders(customRes.providers);
      const running = accRes.accounts.find((a) => a.login_running || a.install_running);
      if (running) {
        const isInstall = Boolean(running.install_running);
        const mode: 'install' | 'login' = isInstall ? 'install' : 'login';
        setTermClosed(false);
        setActiveTerm((prev) =>
          prev?.provider === running.id && prev.mode === mode
            ? prev
            : {
                provider: running.id,
                sessionId: isInstall
                  ? `account-install-${running.id}`
                  : running.id === 'agy'
                    ? 'acp-login'
                    : `account-login-${running.id}`,
                cmd: isInstall ? (running.install_cmd ?? '') : running.login_cmd,
                mode,
                runId: Date.now(),
              },
        );
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load provider accounts');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAccounts();
  }, [loadAccounts]);

  const handleData = useCallback((data: string) => {
    if (termRef.current) {
      termRef.current.write(data);
    } else {
      pendingChunksRef.current.push(data);
    }
  }, []);

  const { state, sendInput, sendResize } = useSessionStream({
    sessionId: activeTerm && !termClosed ? activeTerm.sessionId : null,
    onData: handleData,
    onClose: () => {
      if (activeTermRef.current?.mode === 'install') {
        setTermClosed(true);
      } else {
        setActiveTerm(null);
        setTermClosed(false);
      }
      void loadAccounts();
      void onRefresh();
    },
  });

  const activeSessionId = activeTerm?.sessionId ?? null;
  const activeRunId = activeTerm?.runId ?? 0;

  useEffect(() => {
    if (!activeSessionId || !termContainerRef.current) return;
    const el = termContainerRef.current;
    const term = new Terminal({
      cursorBlink: true,
      fontSize: 12.5,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace',
      theme: { background: '#0a0a0a', foreground: '#fafafa', cursor: '#fafafa' },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    fit.fit();
    termRef.current = term;
    fitRef.current = fit;

    if (pendingChunksRef.current.length > 0) {
      for (const chunk of pendingChunksRef.current) {
        term.write(chunk);
      }
      pendingChunksRef.current = [];
    }

    const disposable = term.onData((d) => sendInput(d));
    let rafId = 0;
    const obs = new ResizeObserver(() => {
      cancelAnimationFrame(rafId);
      rafId = requestAnimationFrame(() => {
        fit.fit();
        sendResize(term.rows, term.cols);
      });
    });
    obs.observe(el);

    return () => {
      cancelAnimationFrame(rafId);
      obs.disconnect();
      disposable.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
      pendingChunksRef.current = [];
    };
  }, [activeSessionId, activeRunId, sendInput, sendResize]);

  useEffect(() => {
    if (state === 'open' && termRef.current && fitRef.current) {
      fitRef.current.fit();
      sendResize(termRef.current.rows, termRef.current.cols);
      termRef.current.focus();
    }
  }, [state, sendResize]);

  const query = search.trim().toLowerCase();

  const grouped = useMemo(() => {
    const sortAccounts = (list: ProviderAccount[]) =>
      [...list].sort((a, b) => {
        if (sortBy === 'status') {
          const diff = accountStatusRank(a) - accountStatusRank(b);
          if (diff !== 0) return diff;
        }
        return a.name.localeCompare(b.name);
      });

    const sortCustom = (list: CustomProvider[]) =>
      [...list].sort((a, b) => a.name.localeCompare(b.name));

    const officialAll = accounts.filter((a) => (a.category ?? 'official') === 'official');
    const communityAll = accounts.filter((a) => a.category === 'community');
    const customApiAll = customProviders.filter((c) => (c.category ?? 'custom') !== 'other');
    const otherAll = customProviders.filter((c) => c.category === 'other');

    return {
      counts: {
        all: accounts.length + customProviders.length,
        official: officialAll.length,
        community: communityAll.length,
        custom: customApiAll.length + otherAll.length,
      },
      configuredCount:
        accounts.filter((a) => a.installed && a.authenticated).length + customProviders.length,
      official: sortAccounts(
        officialAll.filter((a) => matchQuery(query, a.name, a.command, a.id, a.scope_dir)),
      ),
      community: sortAccounts(
        communityAll.filter((a) => matchQuery(query, a.name, a.command, a.id, a.scope_dir)),
      ),
      customApi: sortCustom(
        customApiAll.filter((c) => matchQuery(query, c.name, c.base_url, c.model)),
      ),
      other: sortCustom(
        otherAll.filter((c) => matchQuery(query, c.name, c.base_url, c.model)),
      ),
    };
  }, [accounts, customProviders, query, sortBy]);

  async function handleLogin(account: ProviderAccount) {
    setBusyId(account.id);
    setConfirmLogoutId(null);
    setError(null);
    try {
      const res = await api.startAccountLogin(account.id);
      pendingChunksRef.current = [];
      setTermClosed(false);
      setActiveTerm({
        provider: res.provider,
        sessionId: res.session_id,
        cmd: res.login_cmd,
        mode: 'login',
        runId: Date.now(),
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : `Failed to start ${account.name} login`);
    } finally {
      setBusyId(null);
    }
  }

  async function handleInstall(account: ProviderAccount) {
    setBusyId(account.id);
    setConfirmLogoutId(null);
    setError(null);
    try {
      const res = await api.installAccount(account.id);
      pendingChunksRef.current = [];
      setTermClosed(false);
      setActiveTerm({
        provider: res.provider,
        sessionId: res.session_id,
        cmd: res.install_cmd,
        mode: 'install',
        runId: Date.now(),
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : `Failed to install ${account.name}`);
    } finally {
      setBusyId(null);
    }
  }

  async function handleLogout(account: ProviderAccount) {
    setBusyId(account.id);
    setError(null);
    try {
      await api.logoutAccount(account.id);
      setConfirmLogoutId(null);
      if (activeTerm?.provider === account.id) {
        setActiveTerm(null);
      }
      await loadAccounts();
      await onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : `Failed to reset ${account.name} scope`);
    } finally {
      setBusyId(null);
    }
  }

  function resetApiForm() {
    setEditingApiId(null);
    setApiName('');
    setApiBaseUrl('');
    setApiKey('');
    setApiModel('');
    setApiCategory('custom');
    setShowAddApi(false);
  }

  function openAddForm(category: 'custom' | 'other' = 'custom') {
    setEditingApiId(null);
    setApiName('');
    setApiBaseUrl('');
    setApiKey('');
    setApiModel('');
    setApiCategory(category);
    setConfirmDeleteApiId(null);
    setError(null);
    setFilter((prev) => (prev === 'official' || prev === 'community' ? 'custom' : prev));
    setShowAddApi(true);
  }

  function startEditCustomProvider(cp: CustomProvider) {
    setEditingApiId(cp.id);
    setApiName(cp.name);
    setApiBaseUrl(cp.base_url);
    setApiKey('');
    setApiModel(cp.model);
    setApiCategory(cp.category === 'other' ? 'other' : 'custom');
    setConfirmDeleteApiId(null);
    setError(null);
    setShowAddApi(true);
  }

  async function handleSaveCustomProvider(e: React.FormEvent) {
    e.preventDefault();
    if (!apiName.trim() || !apiBaseUrl.trim()) return;
    setSavingApi(true);
    setError(null);
    try {
      if (editingApiId) {
        const payload: {
          name: string;
          base_url: string;
          api_key?: string;
          model?: string;
          category: 'custom' | 'other';
        } = {
          name: apiName.trim(),
          base_url: apiBaseUrl.trim(),
          model: apiModel.trim(),
          category: apiCategory,
        };
        if (apiKey.trim()) payload.api_key = apiKey.trim();
        await api.updateCustomProvider(editingApiId, payload);
        setTestResults((prev) => {
          const next = { ...prev };
          delete next[editingApiId];
          return next;
        });
      } else {
        await api.createCustomProvider({
          name: apiName.trim(),
          base_url: apiBaseUrl.trim(),
          api_key: apiKey.trim() || undefined,
          model: apiModel.trim() || undefined,
          category: apiCategory,
        });
      }
      resetApiForm();
      await loadAccounts();
      await onRefresh();
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : editingApiId
            ? 'Failed to update API provider'
            : 'Failed to add API provider',
      );
    } finally {
      setSavingApi(false);
    }
  }

  async function handleTestCustomProvider(id: string) {
    setTestingId(id);
    setError(null);
    try {
      const res = await api.testCustomProvider(id);
      setTestResults((prev) => ({ ...prev, [id]: { ok: res.ok, message: res.message } }));
    } catch (err) {
      setTestResults((prev) => ({
        ...prev,
        [id]: { ok: false, message: err instanceof Error ? err.message : 'Connection failed' },
      }));
    } finally {
      setTestingId(null);
    }
  }

  async function handleDeleteCustomProvider(id: string) {
    setBusyId(id);
    setError(null);
    try {
      await api.deleteCustomProvider(id);
      setConfirmDeleteApiId(null);
      setTestResults((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      await loadAccounts();
      await onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete API provider');
    } finally {
      setBusyId(null);
    }
  }

  function toggleSection(key: SectionKey) {
    setCollapsed((prev) => ({ ...prev, [key]: !prev[key] }));
  }

  function renderAccountRow(acc: ProviderAccount) {
    const busy = busyId === acc.id;
    const confirmingLogout = confirmLogoutId === acc.id;
    const isLoggingIn =
      activeTerm?.provider === acc.id && activeTerm.mode === 'login' && !termClosed;
    const isInstalling =
      activeTerm?.provider === acc.id && activeTerm.mode === 'install' && !termClosed;
    const isGlobal = acc.id === 'omp';

    return (
      <div
        key={acc.id}
        className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
      >
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-muted/40">
            <ProviderMark mark={acc.mark} />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <span className="truncate text-[13px] font-medium text-foreground">
                {acc.name}
              </span>
              <Badge
                variant={
                  !acc.installed ? 'outline' : acc.authenticated ? 'success' : 'warning'
                }
                className="shrink-0 px-1.5 py-0 text-[10px]"
              >
                {!acc.installed
                  ? 'Not installed'
                  : acc.authenticated
                    ? 'Signed in'
                    : 'Not signed in'}
              </Badge>
            </div>
            <div className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground">
              {!acc.installed
                ? `${acc.command} not found on PATH`
                : isGlobal
                  ? `Uses global ${acc.global_config}`
                  : acc.scope_dir}
            </div>
          </div>
        </div>

        {acc.installed ? (
          <div className="flex shrink-0 items-center gap-1.5">
            {confirmingLogout ? (
              <>
                <Button
                  size="xs"
                  variant="destructive"
                  disabled={busy}
                  onClick={() => void handleLogout(acc)}
                >
                  {busy ? <Loader2 className="size-3 animate-spin" /> : <LogOut className="size-3" />}
                  Confirm
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  disabled={busy}
                  onClick={() => setConfirmLogoutId(null)}
                >
                  Cancel
                </Button>
              </>
            ) : (
              <>
                <Button
                  size="xs"
                  variant={acc.authenticated ? 'outline' : 'default'}
                  disabled={busy || isLoggingIn}
                  onClick={() => void handleLogin(acc)}
                >
                  {busy || isLoggingIn ? (
                    <Loader2 className="size-3 animate-spin" />
                  ) : (
                    <LogIn className="size-3" />
                  )}
                  {acc.authenticated ? 'Re-auth' : 'Sign in'}
                </Button>
                {acc.authenticated && !isGlobal && (
                  <Button
                    size="xs"
                    variant="ghost"
                    className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                    disabled={busy}
                    title="Sign out"
                    onClick={() => setConfirmLogoutId(acc.id)}
                  >
                    <LogOut className="size-3.5" />
                  </Button>
                )}
              </>
            )}
          </div>
        ) : (
          acc.install_cmd && (
            <Button
              size="xs"
              variant="default"
              disabled={busy || isInstalling}
              onClick={() => void handleInstall(acc)}
              title={acc.install_cmd}
            >
              {busy || isInstalling ? (
                <Loader2 className="size-3 animate-spin" />
              ) : (
                <Download className="size-3" />
              )}
              {isInstalling ? 'Installing…' : 'Install'}
            </Button>
          )
        )}
      </div>
    );
  }

  function renderCustomRow(cp: CustomProvider) {
    const testRes = testResults[cp.id];
    const confirming = confirmDeleteApiId === cp.id;
    return (
      <div key={cp.id} className="px-4 py-3">
        <div className="flex items-start justify-between gap-3">
          <div className="flex min-w-0 items-start gap-3">
            <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-muted/40 text-info">
              <Globe className="size-4" />
            </span>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-[13px] font-medium text-foreground">{cp.name}</span>
                {cp.model && (
                  <span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                    {cp.model}
                  </span>
                )}
              </div>
              <div className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground">
                {cp.base_url}
                {cp.has_api_key ? ` · ${cp.api_key_hint}` : ' · no key'}
              </div>
            </div>
          </div>
          {testRes && (
            <Badge variant={testRes.ok ? 'success' : 'destructive'} className="shrink-0">
              {testRes.ok ? 'OK' : 'Failed'}
            </Badge>
          )}
        </div>
        {testRes && (
          <div
            className={cn(
              'mt-1.5 pl-11 text-[11px]',
              testRes.ok ? 'text-success' : 'text-destructive',
            )}
          >
            {testRes.message}
          </div>
        )}
        <div className="mt-2.5 flex flex-wrap items-center gap-2 pl-11">
          <Button
            size="xs"
            variant="outline"
            disabled={testingId === cp.id}
            onClick={() => void handleTestCustomProvider(cp.id)}
          >
            {testingId === cp.id ? (
              <Loader2 className="size-3 animate-spin" />
            ) : (
              <Zap className="size-3" />
            )}
            Test connection
          </Button>
          <Button
            size="xs"
            variant="outline"
            onClick={() => startEditCustomProvider(cp)}
          >
            <Pencil className="size-3" />
            Edit
          </Button>
          {confirming ? (
            <>
              <Button
                size="xs"
                variant="destructive"
                disabled={busyId === cp.id}
                onClick={() => void handleDeleteCustomProvider(cp.id)}
              >
                Confirm delete
              </Button>
              <Button
                size="xs"
                variant="ghost"
                onClick={() => setConfirmDeleteApiId(null)}
              >
                Cancel
              </Button>
            </>
          ) : (
            <Button
              size="xs"
              variant="ghost"
              className="text-destructive hover:bg-destructive/10 hover:text-destructive"
              onClick={() => setConfirmDeleteApiId(cp.id)}
            >
              <Trash2 className="size-3" />
              Remove
            </Button>
          )}
        </div>
      </div>
    );
  }

  const navItems: { id: FilterTab; label: string; count: number; icon: React.ReactNode }[] = [
    {
      id: 'all',
      label: 'All Providers',
      count: grouped.counts.all,
      icon: <LayoutGrid className="size-4 text-info" />,
    },
    {
      id: 'official',
      label: 'Official',
      count: grouped.counts.official,
      icon: <ShieldCheck className="size-4 text-success" />,
    },
    {
      id: 'community',
      label: 'Community',
      count: grouped.counts.community,
      icon: <Users className="size-4 text-muted-foreground" />,
    },
    {
      id: 'custom',
      label: 'Custom',
      count: grouped.counts.custom,
      icon: <Box className="size-4 text-indigo-400" />,
    },
  ];

  const showOfficial = (filter === 'all' || filter === 'official') && grouped.official.length > 0;
  const showCommunity =
    (filter === 'all' || filter === 'community') && grouped.community.length > 0;
  const showCustom =
    filter === 'all' || filter === 'custom'
      ? !query || grouped.customApi.length > 0
      : false;
  const showOther =
    (filter === 'all' || filter === 'custom') && grouped.other.length > 0;

  return (
    <Dialog
      title="Agent accounts"
      description="Manage sign-in scopes for each agent CLI."
      onClose={onClose}
      className="flex h-[min(86vh,700px)] max-w-[920px] flex-col"
    >
      <div className="flex min-h-0 flex-1 flex-col sm:flex-row">
        {/* Sidebar */}
        <aside className="flex shrink-0 flex-col justify-between border-b border-border bg-card/30 p-3 sm:w-52 sm:border-r sm:border-b-0">
          <nav className="flex gap-1 overflow-x-auto sm:flex-col sm:overflow-visible">
            {navItems.map((item) => {
              const active = filter === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => setFilter(item.id)}
                  className={cn(
                    'flex shrink-0 cursor-pointer items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-[12.5px] font-medium transition-colors',
                    active
                      ? 'border border-info/40 bg-info/15 text-foreground'
                      : 'border border-transparent text-muted-foreground hover:bg-muted/50 hover:text-foreground',
                  )}
                >
                  <span className="flex items-center gap-2">
                    {item.icon}
                    <span>{item.label}</span>
                  </span>
                  <span
                    className={cn(
                      'rounded-full px-1.5 py-0.5 text-[10.5px] tabular-nums',
                      active
                        ? 'bg-info/25 text-info'
                        : 'bg-muted text-muted-foreground',
                    )}
                  >
                    {item.count}
                  </span>
                </button>
              );
            })}
          </nav>

          <div className="mt-3 hidden space-y-2.5 sm:block">
            <Button
              size="sm"
              variant="outline"
              className="w-full justify-center"
              onClick={() => openAddForm('custom')}
            >
              <Plus className="size-3.5" />
              Add Provider
            </Button>
            <div className="rounded-lg border border-border/70 bg-muted/20 p-3 text-[11px] leading-relaxed text-muted-foreground">
              <div className="mb-1 flex items-center gap-1.5 font-medium text-foreground">
                <Info className="size-3.5 text-info" />
                More providers?
              </div>
              Add your own OpenAI-compatible endpoints or categorize experimental routers under
              Other.
            </div>
          </div>
        </aside>

        {/* Main Content */}
        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          {/* Toolbar */}
          <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3">
            <div className="relative min-w-[180px] flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search providers..."
                className="h-8 pl-8 text-xs"
              />
            </div>
            <div className="flex h-8 shrink-0 items-center rounded-md border border-input bg-background/80 pl-2.5 text-xs text-muted-foreground transition-colors hover:bg-accent/50">
              <ArrowUpDown className="mr-1.5 size-3 shrink-0" />
              <span className="hidden sm:inline">Sort by:</span>
              <Select
                value={sortBy}
                onValueChange={(v) => setSortBy(v as SortMode)}
                options={[
                  { value: 'name', label: 'Name' },
                  { value: 'status', label: 'Status' },
                ]}
                label="Sort by"
                ariaLabel="Sort providers by"
                align="right"
                size="sm"
                className="h-full border-0 bg-transparent pl-1.5 pr-2 shadow-none hover:bg-transparent focus-visible:ring-0"
                contentClassName="min-w-[140px]"
              />
            </div>
            <Button
              size="sm"
              variant="outline"
              className="sm:hidden"
              onClick={() => openAddForm('custom')}
            >
              <Plus className="size-3.5" />
              Add
            </Button>
          </div>

          {/* Scrollable body */}
          <div className="min-h-0 flex-1 space-y-3 overflow-y-auto p-4 text-xs">
            {error && (
              <div className="rounded-md border border-destructive/20 bg-destructive/10 px-3 py-2 text-destructive">
                {error}
              </div>
            )}

            {activeTerm && (
              <div className="overflow-hidden rounded-lg border border-border bg-[#0a0a0a]">
                <div className="flex items-center justify-between gap-2 border-b border-border px-3 py-1.5 text-[11px] text-muted-foreground">
                  <span className="truncate font-mono">
                    {activeTerm.cmd}{' '}
                    <span className="text-muted-foreground/70">
                      (
                      {activeTerm.mode === 'install'
                        ? termClosed
                          ? 'finished'
                          : 'installing'
                        : activeTerm.provider === 'omp'
                          ? 'global ~/.omp'
                          : 'isolated'}
                      )
                    </span>
                  </span>
                  <span className="flex shrink-0 items-center gap-2">
                    <span>{termClosed ? 'finished' : state}</span>
                    <button
                      type="button"
                      title="Close terminal"
                      onClick={() => {
                        setActiveTerm(null);
                        setTermClosed(false);
                      }}
                      className="cursor-pointer rounded p-0.5 text-muted-foreground hover:bg-muted/40 hover:text-foreground"
                    >
                      <X className="size-3.5" />
                    </button>
                  </span>
                </div>
                <div className="h-52 overflow-hidden p-2">
                  <div ref={termContainerRef} className="h-full w-full" />
                </div>
                {activeTerm.mode === 'login' && (
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      const trimmed = loginInput.trim();
                      if (!trimmed) return;
                      sendInput(trimmed + '\r');
                      setLoginInput('');
                    }}
                    className="flex items-center gap-2 border-t border-border bg-card/60 px-2.5 py-2"
                  >
                    <input
                      value={loginInput}
                      onChange={(e) => setLoginInput(e.target.value)}
                      placeholder="Paste authorization code or redirect URL…"
                      className="min-w-0 flex-1 rounded-md border border-input bg-background px-2.5 py-1 font-mono text-[11px] outline-none placeholder:text-muted-foreground focus:border-ring"
                    />
                    <Button type="submit" size="xs" disabled={!loginInput.trim() || state !== 'open'}>
                      Send
                    </Button>
                  </form>
                )}
              </div>
            )}

            {showAddApi && (
              <form
                onSubmit={(e) => void handleSaveCustomProvider(e)}
                className="space-y-2.5 rounded-lg border border-info/40 bg-card/60 p-3.5"
              >
                <div className="flex items-center justify-between">
                  <span className="text-[12.5px] font-medium text-foreground">
                    {editingApiId ? 'Edit custom provider' : 'Add custom provider'}
                  </span>
                  <button
                    type="button"
                    onClick={resetApiForm}
                    className="cursor-pointer rounded p-0.5 text-muted-foreground hover:text-foreground"
                  >
                    <X className="size-3.5" />
                  </button>
                </div>
                <div className="grid gap-2.5 sm:grid-cols-2">
                  <div className="space-y-1">
                    <label className="text-[11px] text-muted-foreground">Name</label>
                    <Input
                      placeholder="DeepSeek / OpenRouter"
                      value={apiName}
                      onChange={(e) => setApiName(e.target.value)}
                      required
                    />
                  </div>
                  <div className="space-y-1">
                    <label className="text-[11px] text-muted-foreground">Category</label>
                    <Select
                      value={apiCategory}
                      onValueChange={(v) => setApiCategory(v as 'custom' | 'other')}
                      options={[
                        { value: 'custom', label: 'Custom API Endpoint' },
                        { value: 'other', label: 'Other / Experimental' },
                      ]}
                      ariaLabel="Provider category"
                      align="left"
                      size="default"
                      wrapperClassName="w-full"
                      className="h-9 w-full px-3"
                    />
                  </div>
                </div>
                <div className="space-y-1">
                  <label className="text-[11px] text-muted-foreground">Base URL</label>
                  <Input
                    placeholder="https://api.deepseek.com/v1"
                    value={apiBaseUrl}
                    onChange={(e) => setApiBaseUrl(e.target.value)}
                    required
                  />
                </div>
                <div className="grid gap-2.5 sm:grid-cols-2">
                  <div className="space-y-1">
                    <label className="text-[11px] text-muted-foreground">
                      API Key{' '}
                      <span className="opacity-60">
                        {editingApiId ? '(blank keeps current)' : '(optional)'}
                      </span>
                    </label>
                    <Input
                      type="password"
                      placeholder={editingApiId ? '••••••••' : 'sk-...'}
                      value={apiKey}
                      onChange={(e) => setApiKey(e.target.value)}
                    />
                  </div>
                  <div className="space-y-1">
                    <label className="text-[11px] text-muted-foreground">
                      Default Model <span className="opacity-60">(optional)</span>
                    </label>
                    <Input
                      placeholder="deepseek-chat"
                      value={apiModel}
                      onChange={(e) => setApiModel(e.target.value)}
                    />
                  </div>
                </div>
                <div className="flex items-center justify-end gap-2 pt-1">
                  <Button type="button" size="sm" variant="ghost" onClick={resetApiForm}>
                    Cancel
                  </Button>
                  <Button type="submit" size="sm" disabled={savingApi}>
                    {savingApi && <Loader2 className="size-3.5 animate-spin" />}
                    {editingApiId ? 'Update endpoint' : 'Save endpoint'}
                  </Button>
                </div>
              </form>
            )}

            {loading ? (
              <div className="flex items-center justify-center gap-2 py-12 text-muted-foreground">
                <Loader2 className="size-4 animate-spin" />
                Loading providers…
              </div>
            ) : (
              <>
                {showOfficial && (
                  <section className="overflow-hidden rounded-lg border border-border bg-card/40">
                    <button
                      type="button"
                      onClick={() => toggleSection('official')}
                      className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-2.5 text-left hover:bg-muted/20"
                    >
                      <div className="flex items-start gap-2.5">
                        <Star className="mt-0.5 size-4 shrink-0 fill-amber-400 text-amber-400" />
                        <div>
                          <div className="flex items-center gap-2 text-[12.5px] font-semibold text-foreground">
                            Official Providers
                            <span className="rounded-full bg-muted px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-muted-foreground">
                              {grouped.official.length}
                            </span>
                          </div>
                          <div className="text-[11px] text-muted-foreground">
                            Trusted and officially supported agents.
                          </div>
                        </div>
                      </div>
                      {collapsed.official ? (
                        <ChevronDown className="size-4 shrink-0 text-muted-foreground" />
                      ) : (
                        <ChevronUp className="size-4 shrink-0 text-muted-foreground" />
                      )}
                    </button>
                    {!collapsed.official && (
                      <div className="divide-y divide-border border-t border-border">
                        {grouped.official.map(renderAccountRow)}
                      </div>
                    )}
                  </section>
                )}

                {showCommunity && (
                  <section className="overflow-hidden rounded-lg border border-border bg-card/40">
                    <button
                      type="button"
                      onClick={() => toggleSection('community')}
                      className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-2.5 text-left hover:bg-muted/20"
                    >
                      <div className="flex items-start gap-2.5">
                        <Box className="mt-0.5 size-4 shrink-0 text-indigo-400" />
                        <div>
                          <div className="flex items-center gap-2 text-[12.5px] font-semibold text-foreground">
                            Community Providers
                            <span className="rounded-full bg-muted px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-muted-foreground">
                              {grouped.community.length}
                            </span>
                          </div>
                          <div className="text-[11px] text-muted-foreground">
                            Community maintained and third-party agents.
                          </div>
                        </div>
                      </div>
                      {collapsed.community ? (
                        <ChevronDown className="size-4 shrink-0 text-muted-foreground" />
                      ) : (
                        <ChevronUp className="size-4 shrink-0 text-muted-foreground" />
                      )}
                    </button>
                    {!collapsed.community && (
                      <div className="divide-y divide-border border-t border-border">
                        {grouped.community.map(renderAccountRow)}
                      </div>
                    )}
                  </section>
                )}

                {showCustom && (
                  <section className="overflow-hidden rounded-lg border border-border bg-card/40">
                    <div className="flex items-center justify-between gap-3 px-4 py-2.5">
                      <button
                        type="button"
                        onClick={() => toggleSection('custom')}
                        className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5 text-left"
                      >
                        <Code2 className="mt-0.5 size-4 shrink-0 text-emerald-400" />
                        <div className="min-w-0">
                          <div className="flex items-center gap-2 text-[12.5px] font-semibold text-foreground">
                            Custom API Endpoints
                            <span className="rounded-full bg-muted px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-muted-foreground">
                              {grouped.customApi.length}
                            </span>
                          </div>
                          <div className="text-[11px] text-muted-foreground">
                            Your own API endpoints with OpenAI-compatible services.
                          </div>
                        </div>
                      </button>
                      <Button
                        size="xs"
                        variant="outline"
                        onClick={() => openAddForm('custom')}
                      >
                        <Plus className="size-3" />
                        Add endpoint
                      </Button>
                    </div>
                    {!collapsed.custom && (
                      <div className="divide-y divide-border border-t border-border">
                        {grouped.customApi.length === 0 ? (
                          <div className="px-4 py-5 text-center text-[11px] text-muted-foreground">
                            No custom API endpoints yet. Add OpenAI-compatible URLs (DeepSeek,
                            OpenRouter, Groq, Ollama, LiteLLM, etc.).
                          </div>
                        ) : (
                          grouped.customApi.map(renderCustomRow)
                        )}
                      </div>
                    )}
                  </section>
                )}

                {showOther && (
                  <section className="overflow-hidden rounded-lg border border-border bg-card/40">
                    <button
                      type="button"
                      onClick={() => toggleSection('other')}
                      className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-2.5 text-left hover:bg-muted/20"
                    >
                      <div className="flex items-start gap-2.5">
                        <Box className="mt-0.5 size-4 shrink-0 text-indigo-400" />
                        <div>
                          <div className="flex items-center gap-2 text-[12.5px] font-semibold text-foreground">
                            Other Providers
                            <span className="rounded-full bg-muted px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-muted-foreground">
                              {grouped.other.length}
                            </span>
                          </div>
                          <div className="text-[11px] text-muted-foreground">
                            Experimental or special providers.
                          </div>
                        </div>
                      </div>
                      {collapsed.other ? (
                        <ChevronDown className="size-4 shrink-0 text-muted-foreground" />
                      ) : (
                        <ChevronUp className="size-4 shrink-0 text-muted-foreground" />
                      )}
                    </button>
                    {!collapsed.other && (
                      <div className="divide-y divide-border border-t border-border">
                        {grouped.other.map(renderCustomRow)}
                      </div>
                    )}
                  </section>
                )}

                {!showOfficial && !showCommunity && !showCustom && !showOther && (
                  <div className="rounded-lg border border-dashed border-border px-4 py-10 text-center text-[12px] text-muted-foreground">
                    No providers match “{search.trim()}”.
                  </div>
                )}
              </>
            )}
          </div>
        </div>
      </div>

      {/* Footer */}
      <div className="flex items-center justify-between gap-3 border-t border-border bg-card/30 px-5 py-3">
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <CheckCircle2 className="size-4 text-success" />
          <span>
            {grouped.configuredCount}{' '}
            {grouped.configuredCount === 1 ? 'provider' : 'providers'} configured
          </span>
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="outline" onClick={onClose}>
            Close
          </Button>
          <Button size="sm" onClick={onClose}>
            <Check className="size-3.5" />
            Done
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
