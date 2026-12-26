import { useCallback, useEffect, useRef, useState } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import { Download, Globe, Loader2, LogIn, LogOut, Pencil, Plus, Trash2, X, Zap } from 'lucide-react';
import { api } from '../api';
import { useSessionStream } from '../hooks/useSessionStream';
import { ProviderMark } from '../components/ModelPickerPopover';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Dialog } from '../components/ui/dialog';
import { Input } from '../components/ui/input';
import type { ACPStatus, CustomProvider, ProviderAccount } from '../types/api';

interface AcpAccountModalProps {
  status: ACPStatus | null;
  onClose: () => void;
  onRefresh: () => Promise<void>;
}

export function AcpAccountModal({ status, onClose, onRefresh }: AcpAccountModalProps) {
  const [accounts, setAccounts] = useState<ProviderAccount[]>([]);
  const [customProviders, setCustomProviders] = useState<CustomProvider[]>([]);
  const [loading, setLoading] = useState(true);
  const [showAddApi, setShowAddApi] = useState(false);
  const [editingApiId, setEditingApiId] = useState<string | null>(null);
  const [apiName, setApiName] = useState('');
  const [apiBaseUrl, setApiBaseUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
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
    setShowAddApi(false);
  }

  function startEditCustomProvider(cp: CustomProvider) {
    setEditingApiId(cp.id);
    setApiName(cp.name);
    setApiBaseUrl(cp.base_url);
    setApiKey('');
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
        const payload: { name: string; base_url: string; api_key?: string } = {
          name: apiName.trim(),
          base_url: apiBaseUrl.trim(),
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

  return (
    <Dialog
      title="Agent accounts"
      description="Manage sign-in scopes for each agent CLI."
      onClose={onClose}
      className="flex max-h-[85vh] max-w-[600px] flex-col"
    >
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto p-5 text-xs">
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

        {loading ? (
          <div className="flex items-center justify-center gap-2 py-8 text-muted-foreground">
            <Loader2 className="size-4 animate-spin" />
            Loading providers…
          </div>
        ) : (
          <div className="space-y-4">
            <div className="divide-y divide-border overflow-hidden rounded-lg border border-border bg-card/40">
              {accounts.map((acc) => {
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
                  className="flex flex-wrap items-center justify-between gap-3 px-3.5 py-2.5"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-2.5">
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-md border border-border bg-muted/40">
                      <ProviderMark mark={acc.mark} />
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="truncate text-[12.5px] font-medium text-foreground">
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
                      <div className="mt-0.5 truncate font-mono text-[10.5px] text-muted-foreground">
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
                            {busy ? (
                              <Loader2 className="size-3 animate-spin" />
                            ) : (
                              <LogOut className="size-3" />
                            )}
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
                              <LogOut className="size-3" />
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
            })}
            </div>

            <div className="border-t border-border pt-4">
              <div className="mb-2.5 flex items-center justify-between gap-2">
                <div>
                  <div className="text-[12px] font-medium text-foreground">
                    Custom API endpoints
                  </div>
                  <div className="text-[11px] text-muted-foreground">
                    OpenAI-compatible Base URL &amp; API key stored locally in SQLite.
                  </div>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    if (showAddApi) resetApiForm();
                    else {
                      setEditingApiId(null);
                      setApiName('');
                      setApiBaseUrl('');
                      setApiKey('');
                      setShowAddApi(true);
                    }
                  }}
                >
                  <Plus className="size-3.5" />
                  {showAddApi ? 'Close' : 'Add endpoint'}
                </Button>
              </div>

              {showAddApi && (
                <form
                  onSubmit={(e) => void handleSaveCustomProvider(e)}
                  className="mb-3 space-y-2.5 rounded-lg border border-border bg-card/50 p-3"
                >
                  <div className="space-y-1">
                    <label className="text-[11px] text-muted-foreground">Name</label>
                    <Input
                      placeholder="OpenRouter / Ollama"
                      value={apiName}
                      onChange={(e) => setApiName(e.target.value)}
                      required
                    />
                  </div>
                  <div className="space-y-1">
                    <label className="text-[11px] text-muted-foreground">Base URL</label>
                    <Input
                      placeholder="https://api.openai.com/v1"
                      value={apiBaseUrl}
                      onChange={(e) => setApiBaseUrl(e.target.value)}
                      required
                    />
                  </div>
                  <div className="space-y-1">
                    <label className="text-[11px] text-muted-foreground">
                      API Key{' '}
                      <span className="opacity-60">
                        {editingApiId
                          ? '(leave blank to keep current)'
                          : '(optional for local endpoints)'}
                      </span>
                    </label>
                    <Input
                      type="password"
                      placeholder={editingApiId ? '••••••••' : 'sk-...'}
                      value={apiKey}
                      onChange={(e) => setApiKey(e.target.value)}
                    />
                  </div>
                  <div className="flex items-center justify-end gap-2 pt-1">
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      onClick={() => resetApiForm()}
                    >
                      Cancel
                    </Button>
                    <Button type="submit" size="sm" disabled={savingApi}>
                      {savingApi && <Loader2 className="size-3.5 animate-spin" />}
                      {editingApiId ? 'Update endpoint' : 'Save endpoint'}
                    </Button>
                  </div>
                </form>
              )}

              {customProviders.length === 0 && !showAddApi ? (
                <div className="rounded-lg border border-dashed border-border px-3.5 py-4 text-center text-[11px] text-muted-foreground">
                  No custom API endpoints yet. Add OpenAI-compatible URLs (OpenRouter, Groq, Ollama, LiteLLM, etc.).
                </div>
              ) : (
                <div className="space-y-2">
                  {customProviders.map((cp) => {
                    const testRes = testResults[cp.id];
                    const confirming = confirmDeleteApiId === cp.id;
                    return (
                      <div
                        key={cp.id}
                        className="rounded-lg border border-border bg-card/40 px-3.5 py-2.5"
                      >
                        <div className="flex items-start justify-between gap-3">
                          <div className="flex min-w-0 items-start gap-2.5">
                            <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-md border border-border bg-muted/40 text-info">
                              <Globe className="size-3.5" />
                            </span>
                            <div className="min-w-0">
                              <div className="flex items-center gap-2">
                                <span className="text-[12.5px] font-medium text-foreground">
                                  {cp.name}
                                </span>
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
                            className={`mt-1.5 pl-8 text-[11px] ${
                              testRes.ok ? 'text-success' : 'text-destructive'
                            }`}
                          >
                            {testRes.message}
                          </div>
                        )}
                        <div className="mt-2 flex items-center gap-2 pl-8">
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={testingId === cp.id}
                            onClick={() => void handleTestCustomProvider(cp.id)}
                          >
                            {testingId === cp.id ? (
                              <Loader2 className="size-3.5 animate-spin" />
                            ) : (
                              <Zap className="size-3.5" />
                            )}
                            Test connection
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => startEditCustomProvider(cp)}
                          >
                            <Pencil className="size-3.5" />
                            Edit
                          </Button>
                          {confirming ? (
                            <>
                              <Button
                                size="sm"
                                variant="destructive"
                                disabled={busyId === cp.id}
                                onClick={() => void handleDeleteCustomProvider(cp.id)}
                              >
                                Confirm delete
                              </Button>
                              <Button
                                size="sm"
                                variant="ghost"
                                onClick={() => setConfirmDeleteApiId(null)}
                              >
                                Cancel
                              </Button>
                            </>
                          ) : (
                            <Button
                              size="sm"
                              variant="ghost"
                              className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                              onClick={() => setConfirmDeleteApiId(cp.id)}
                            >
                              <Trash2 className="size-3.5" />
                              Remove
                            </Button>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>
        )}
      </div>
    </Dialog>
  );
}
