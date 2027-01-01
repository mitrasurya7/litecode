import type {
  ACPEvent,
  ACPOption,
  ACPStatus,
  BtwMessage,
  CreateMCPServerRequest,
  BrowserMCPDepsStatus,
  CreateSessionRequest,
  CreateSkillRequest,
  CreateSubagentRequest,
  CreateWorkspaceRequest,
  IDEInfo,
  PairedDevice,
  MergeCheckResult,
  MCPServer,
  RemoteHost,
  RemoteHostRequest,
  RemoteHostTestResult,
  RemotePairingInfo,
  ReportToParentResponse,
  Session,
  SessionDiffResponse,
  SessionFileResponse,
  SessionFilesResponse,
  SessionGrepResponse,
  Skill,
  SkillsResponse,
  UpdateApplyResponse,
  UpdateStatus,
  UploadedAttachment,
  VoiceLanguage,
  VoiceStatus,
  Workspace,
  WorktreePruneResult,
  WorktreeStats,
} from './types/api';

let activeRemoteHostId: string | null = null;

export function setApiRemoteHost(hostId: string | null): void {
  activeRemoteHostId = hostId && hostId.trim() ? hostId.trim() : null;
}

export function getApiRemoteHost(): string | null {
  return activeRemoteHostId;
}

function isLocalOnlyApiPath(path: string): boolean {
  return (
    path.startsWith('/api/auth/csrf') ||
    path.startsWith('/api/remote/') ||
    path.startsWith('/api/app/quit') ||
    path.startsWith('/api/update/') ||
    path.startsWith('/api/dialog/folder') ||
    path.startsWith('/api/clipboard/') ||
    path.startsWith('/api/voice/')
  );
}

export function apiUrl(path: string): string {
  if (!activeRemoteHostId || !path.startsWith('/api/') || isLocalOnlyApiPath(path)) {
    return path;
  }
  return `/api/remote/hosts/${encodeURIComponent(activeRemoteHostId)}/proxy${path}`;
}

export function wsUrl(path: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}${apiUrl(path)}`;
}

let cachedCsrfToken: string | null = null;
let csrfInflight: Promise<string | null> | null = null;

async function getCsrfToken(forceRefresh = false): Promise<string | null> {
  if (!forceRefresh && cachedCsrfToken) {
    return cachedCsrfToken;
  }
  if (!forceRefresh && csrfInflight) {
    return csrfInflight;
  }
  const req = (async () => {
    try {
      const res = await fetch('/api/auth/csrf', { credentials: 'same-origin' });
      if (!res.ok) return null;
      const body = (await res.json()) as { csrf_token?: string };
      const tok = typeof body.csrf_token === 'string' && body.csrf_token ? body.csrf_token : null;
      if (tok) cachedCsrfToken = tok;
      return tok;
    } catch {
      return null;
    } finally {
      csrfInflight = null;
    }
  })();
  csrfInflight = req;
  return req;
}

function isMutatingMethod(method?: string): boolean {
  const m = (method ?? 'GET').toUpperCase();
  return m === 'POST' || m === 'PUT' || m === 'PATCH' || m === 'DELETE';
}

async function fetchWithCSRF(url: string, init?: RequestInit): Promise<Response> {
  const mutating = isMutatingMethod(init?.method);
  const buildInit = (token: string | null): RequestInit => {
    const headers = new Headers(init?.headers);
    if (mutating && token) {
      headers.set('X-LiteCode-CSRF', token);
    }
    return {
      credentials: 'same-origin',
      ...init,
      headers,
    };
  };

  const resolvedUrl = apiUrl(url);
  const token = mutating ? await getCsrfToken(false) : null;
  const res = await fetch(resolvedUrl, buildInit(token));
  if (mutating && res.status === 403) {
    try {
      const body = (await res.clone().json()) as { error?: string };
      if (body.error === 'csrf token required') {
        cachedCsrfToken = null;
        const freshToken = await getCsrfToken(true);
        if (freshToken) {
          return fetch(resolvedUrl, buildInit(freshToken));
        }
      }
    } catch {
      // ignore non-JSON 403 bodies
    }
  }
  return res;
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetchWithCSRF(url, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  });

  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`;
    try {
      const body = (await res.json()) as { error?: string };
      if (body.error) msg = body.error;
    } catch {
      // keep status text
    }
    throw new Error(msg);
  }

  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

export const api = {
  getSettings: () => request<Record<string, unknown>>('/api/settings'),
  getWorktreeStats: () => request<WorktreeStats>('/api/worktrees/stats'),
  pruneWorktrees: () => request<WorktreePruneResult>('/api/worktrees/prune', { method: 'POST' }),
  saveSettings: (patch: Record<string, unknown>) =>
    request<Record<string, unknown>>('/api/settings', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),
  getRemotePairing: () => request<RemotePairingInfo>('/api/remote/pairing'),
  generateRemoteToken: (url?: string) =>
    request<RemotePairingInfo>('/api/remote/token', {
      method: 'POST',
      body: JSON.stringify(url !== undefined ? { url } : {}),
    }),
  deleteRemoteToken: () =>
    request<{ enabled: boolean }>('/api/remote/token', {
      method: 'DELETE',
    }),
  startRemoteTailscale: () =>
    request<RemotePairingInfo>('/api/remote/tailscale', {
      method: 'POST',
    }),
  listPairedDevices: () => request<PairedDevice[]>('/api/remote/devices'),
  createPairedDevice: (name: string, expiresDays?: number) =>
    request<{ device: PairedDevice; token: string; qr_payload: string }>(
      '/api/remote/devices',
      {
        method: 'POST',
        body: JSON.stringify({ name, ...(expiresDays ? { expires_days: expiresDays } : {}) }),
      },
    ),
  deletePairedDevice: (id: string) =>
    request<void>(`/api/remote/devices/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listRemoteHosts: () => request<RemoteHost[]>('/api/remote/hosts'),
  createRemoteHost: (data: RemoteHostRequest) =>
    request<RemoteHost>('/api/remote/hosts', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  updateRemoteHost: (id: string, data: RemoteHostRequest) =>
    request<RemoteHost>(`/api/remote/hosts/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),
  deleteRemoteHost: (id: string) =>
    request<void>(`/api/remote/hosts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getActiveRemoteHost: () => request<{ host_id: string }>('/api/remote/hosts/active'),
  setActiveRemoteHost: (hostId: string | null) =>
    request<{ host_id: string }>('/api/remote/hosts/active', {
      method: 'PUT',
      body: JSON.stringify({ host_id: hostId ?? '' }),
    }),
  connectRemoteHost: (id: string) =>
    request<{ connected: boolean; local_port: number; host: RemoteHost }>(
      `/api/remote/hosts/${encodeURIComponent(id)}/connect`,
      { method: 'POST' },
    ),
  disconnectRemoteHost: (id: string) =>
    request<{ connected: boolean }>(
      `/api/remote/hosts/${encodeURIComponent(id)}/disconnect`,
      { method: 'POST' },
    ),
  bootstrapRemoteHost: (id: string) =>
    request<{ ok: boolean; status: string; host: RemoteHost }>(
      `/api/remote/hosts/${encodeURIComponent(id)}/bootstrap`,
      { method: 'POST' },
    ),
  listRemoteDirs: (id: string, dirPath?: string, showHidden = false) => {
    const params = new URLSearchParams();
    if (dirPath && dirPath.trim()) params.set('path', dirPath.trim());
    if (showHidden) params.set('hidden', '1');
    const q = params.toString() ? `?${params.toString()}` : '';
    return request<{ path: string; parent: string; dirs: string[]; hidden_count?: number }>(
      `/api/remote/hosts/${encodeURIComponent(id)}/ls${q}`,
    );
  },
  testRemoteHost: (id: string) =>
    request<RemoteHostTestResult>(`/api/remote/hosts/${encodeURIComponent(id)}/test`, { method: 'POST' }),
  getACPStatus: () => request<ACPStatus>('/api/acp/status'),
  getACPModels: () =>
    request<{
      models: ACPOption[];
      modes: ACPOption[];
      codex_models?: ACPOption[];
      provider_models?: Record<string, ACPOption[]>;
      source: string;
    }>('/api/acp/models'),
  startACPLogin: () =>
    request<{ session_id: string; acp_home: string }>('/api/acp/login', {
      method: 'POST',
    }),
  logoutACP: () =>
    request<{ status: string }>('/api/acp/logout', {
      method: 'POST',
    }),
  pickFolder: () =>
    request<{ path: string; cancelled: boolean }>('/api/dialog/folder', {
      method: 'POST',
    }),
  quitApp: () =>
    request<void>('/api/app/quit', {
      method: 'POST',
    }),
  getHealth: () =>
    request<{ status: string; service: string; version?: string }>('/api/health'),
  getUpdateStatus: (force = false) =>
    request<UpdateStatus>(force ? '/api/update/status?force=1' : '/api/update/status'),
  applyUpdate: (restart = true) =>
    request<UpdateApplyResponse>(restart ? '/api/update/apply' : '/api/update/apply?restart=0', {
      method: 'POST',
    }),
  uploadAttachment: async (file: File): Promise<UploadedAttachment> => {
    const form = new FormData();
    form.append('file', file);
    const res = await fetchWithCSRF('/api/attachments', { method: 'POST', body: form });
    if (!res.ok) {
      let msg = `${res.status} ${res.statusText}`;
      try {
        const body = (await res.json()) as { error?: string };
        if (body.error) msg = body.error;
      } catch {
        // keep status text
      }
      throw new Error(msg);
    }
    return (await res.json()) as UploadedAttachment;
  },
  pasteClipboardImage: async (): Promise<UploadedAttachment | null> => {
    const res = await fetchWithCSRF('/api/clipboard/image', { method: 'POST' });
    if (res.status === 204) return null;
    if (!res.ok) return null;
    return (await res.json()) as UploadedAttachment;
  },
  readClipboardText: async (): Promise<string | null> => {
    const res = await fetch('/api/clipboard/text');
    if (res.status === 204 || !res.ok) return null;
    const body = (await res.json()) as { text?: string };
    return typeof body.text === 'string' ? body.text : null;
  },
  listIDEs: () => request<{ ides: IDEInfo[] }>('/api/ides'),
  listProviders: () =>
    request<{ providers: import('./types/api').ProviderInfo[] }>('/api/providers'),
  listAccounts: () =>
    request<{ accounts: import('./types/api').ProviderAccount[] }>('/api/accounts'),
  startAccountLogin: (provider: string) =>
    request<{ provider: string; session_id: string; scope_dir: string; login_cmd: string }>(
      `/api/accounts/${encodeURIComponent(provider)}/login`,
      { method: 'POST' },
    ),
  installAccount: (provider: string) =>
    request<{ provider: string; session_id: string; install_cmd: string }>(
      `/api/accounts/${encodeURIComponent(provider)}/install`,
      { method: 'POST' },
    ),
  logoutAccount: (provider: string) =>
    request<{ status: string; provider: string }>(
      `/api/accounts/${encodeURIComponent(provider)}/logout`,
      { method: 'POST' },
    ),
  listCustomProviders: () =>
    request<{ providers: import('./types/api').CustomProvider[] }>('/api/custom-providers'),
  createCustomProvider: (data: import('./types/api').CreateCustomProviderRequest) =>
    request<import('./types/api').CustomProvider>('/api/custom-providers', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  updateCustomProvider: (
    id: string,
    data: Partial<import('./types/api').CreateCustomProviderRequest>,
  ) =>
    request<import('./types/api').CustomProvider>(
      `/api/custom-providers/${encodeURIComponent(id)}`,
      {
        method: 'PUT',
        body: JSON.stringify(data),
      },
    ),
  fetchCustomProviderModels: (baseUrl: string, apiKey?: string) =>
    request<{ ok: boolean; status?: number; message: string; models: string[] }>(
      '/api/custom-providers/fetch-models',
      {
        method: 'POST',
        body: JSON.stringify({ base_url: baseUrl, api_key: apiKey ?? '' }),
      },
    ),
  deleteCustomProvider: (id: string) =>
    request<void>(`/api/custom-providers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  testCustomProvider: (id: string) =>
    request<{ ok: boolean; status?: number; message: string; models?: string[] }>(
      `/api/custom-providers/${encodeURIComponent(id)}/test`,
      { method: 'POST' },
    ),
  listSkills: (opts?: { workspaceId?: string; sessionId?: string }) => {
    const params = new URLSearchParams();
    if (opts?.sessionId) params.set('session_id', opts.sessionId);
    else if (opts?.workspaceId) params.set('workspace_id', opts.workspaceId);
    const qs = params.toString();
    return request<SkillsResponse>(qs ? `/api/skills?${qs}` : '/api/skills');
  },
  createSkill: (data: CreateSkillRequest) =>
    request<Skill>('/api/skills', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  updateSkill: (id: string, content: string, enabled?: boolean) =>
    request<Skill>(`/api/skills/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify({ content, ...(enabled !== undefined ? { enabled } : {}) }),
    }),
  toggleSkill: (id: string, enabled: boolean) =>
    request<{ id: string; enabled: boolean }>(`/api/skills/${encodeURIComponent(id)}/toggle`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled }),
    }),
  deleteSkill: (id: string) =>
    request<void>(`/api/skills/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  installSkillTemplate: (templateId: string, enabled = true) =>
    request<Skill>('/api/skills/install-template', {
      method: 'POST',
      body: JSON.stringify({ template_id: templateId, enabled }),
    }),
  importSkill: (source: string, opts?: { id?: string; enabled?: boolean }) =>
    request<{ skill: Skill; fetched_url: string }>('/api/skills/import', {
      method: 'POST',
      body: JSON.stringify({
        source,
        ...(opts?.id ? { id: opts.id } : {}),
        enabled: opts?.enabled ?? true,
      }),
    }),
  listBranches: (workspaceId: string, subpath?: string) => {
    const qs = subpath ? `?subpath=${encodeURIComponent(subpath)}` : '';
    return request<{ branches: string[] }>(`/api/workspaces/${encodeURIComponent(workspaceId)}/branches${qs}`);
  },
  listWorkspaceRepos: (workspaceId: string) =>
    request<{ repos: import('./types/api').WorkspaceRepoInfo[] }>(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/repos`,
    ),
  searchWorkspaceFiles: (workspaceId: string, query: string, subpath?: string) => {
    const params = new URLSearchParams({ q: query });
    if (subpath) params.set('subpath', subpath);
    return request<SessionFilesResponse>(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/search-files?${params.toString()}`,
    );
  },
  listShells: () => request<{ shells: import('./types/api').ShellInfo[] }>('/api/shells'),
  listSessionShells: (id: string) =>
    request<{ shells: import('./types/api').SessionShell[] }>(
      `/api/sessions/${encodeURIComponent(id)}/shells`,
    ),
  startSessionShell: (
    id: string,
    opts?: { shell?: string; shell_id?: string; new?: boolean; restart?: boolean },
  ) =>
    request<import('./types/api').SessionShell>(`/api/sessions/${encodeURIComponent(id)}/shell`, {
      method: 'POST',
      body: JSON.stringify({
        ...(opts?.shell ? { shell: opts.shell } : {}),
        ...(opts?.shell_id ? { shell_id: opts.shell_id } : {}),
        ...(opts?.new ? { new: true } : {}),
        ...(opts?.restart ? { restart: true } : {}),
      }),
    }),
  stopSessionShell: (id: string, shellId: string) =>
    request<void>(
      `/api/sessions/${encodeURIComponent(id)}/shells/${encodeURIComponent(shellId)}`,
      { method: 'DELETE' },
    ),
  getGHStatus: (sessionId?: string) =>
    request<{
      installed: boolean;
      authenticated: boolean;
      provider?: 'github' | 'gitlab';
      cli?: 'gh' | 'glab';
    }>(
      sessionId
        ? `/api/gh/status?session_id=${encodeURIComponent(sessionId)}`
        : '/api/gh/status',
    ),
  createSessionPR: (id: string, title?: string, body?: string) =>
    request<{ status: string; url: string; provider?: 'github' | 'gitlab' }>(
      `/api/sessions/${encodeURIComponent(id)}/pr`,
      {
        method: 'POST',
        body: JSON.stringify({ title: title ?? '', body: body ?? '' }),
      },
    ),
  generateSessionPRTitle: (id: string) =>
    request<{ title: string }>(`/api/sessions/${encodeURIComponent(id)}/pr/generate-title`, {
      method: 'POST',
    }),
  openInIDE: (ideId: string, path: string) =>
    request<{ status: string; ide: string; path: string }>('/api/open', {
      method: 'POST',
      body: JSON.stringify({ ide_id: ideId, path }),
    }),
  listWorkspaces: () => request<Workspace[]>('/api/workspaces'),
  createWorkspace: (data: CreateWorkspaceRequest) =>
    request<Workspace>('/api/workspaces', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  updateWorkspace: (id: string, data: { verify_command?: string }) =>
    request<Workspace>(`/api/workspaces/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(data),
    }),
  deleteWorkspace: (id: string) =>
    request<void>(`/api/workspaces/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  listSessions: (workspaceId?: string) =>
    request<Session[]>(
      workspaceId
        ? `/api/sessions?workspace_id=${encodeURIComponent(workspaceId)}`
        : '/api/sessions',
    ),
  createSession: (data: CreateSessionRequest) =>
    request<Session>('/api/sessions', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  listSubagents: (parentId: string) =>
    request<Session[]>(`/api/sessions/${encodeURIComponent(parentId)}/subagents`),
  createSubagent: (parentId: string, data: CreateSubagentRequest) =>
    request<Session>(`/api/sessions/${encodeURIComponent(parentId)}/subagents`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  sendSessionPrompt: (sessionId: string, prompt: string) =>
    request<{ status: string; session_id: string }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/prompt`,
      {
        method: 'POST',
        body: JSON.stringify({ prompt }),
      },
    ),
  reportToParent: (subagentId: string, message?: string) =>
    request<ReportToParentResponse>(
      `/api/sessions/${encodeURIComponent(subagentId)}/report-to-parent`,
      {
        method: 'POST',
        body: JSON.stringify(message ? { message } : {}),
      },
    ),
  askBtwStream: async (
    sessionId: string,
    question: string,
    history: BtwMessage[],
    modelId: string | undefined,
    onChunk: (chunk: string) => void,
    signal?: AbortSignal,
  ): Promise<string> => {
    const res = await fetchWithCSRF(`/api/sessions/${encodeURIComponent(sessionId)}/btw`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'text/event-stream',
      },
      body: JSON.stringify({
        question,
        history,
        ...(modelId ? { model_id: modelId } : {}),
        stream: true,
      }),
      signal,
    });
    if (!res.ok) {
      let msg = `${res.status} ${res.statusText}`;
      try {
        const body = (await res.json()) as { error?: string };
        if (body.error) msg = body.error;
      } catch {
        // keep status text
      }
      throw new Error(msg);
    }
    const contentType = res.headers.get('content-type') ?? '';
    if (!contentType.includes('text/event-stream') || !res.body) {
      const data = (await res.json()) as { answer?: string };
      const answer = data.answer ?? '';
      if (answer) onChunk(answer);
      return answer;
    }

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let accumulated = '';
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const frames = buffer.split('\n\n');
      buffer = frames.pop() ?? '';
      for (const frame of frames) {
        for (const line of frame.split('\n')) {
          if (!line.startsWith('data:')) continue;
          const payload = line.slice(5).trim();
          if (!payload) continue;
          let parsed: { chunk?: string; done?: boolean; answer?: string; error?: string };
          try {
            parsed = JSON.parse(payload) as typeof parsed;
          } catch {
            continue;
          }
          if (parsed.error) {
            throw new Error(parsed.error);
          }
          if (parsed.chunk) {
            accumulated += parsed.chunk;
            onChunk(parsed.chunk);
          }
          if (parsed.done && parsed.answer && !accumulated) {
            accumulated = parsed.answer;
            onChunk(parsed.answer);
          }
        }
      }
    }
    return accumulated.trim();
  },
  resumeSession: (
    id: string,
    prompt?: string,
    permissionMode?: string,
    modelId?: string,
    modeId?: string,
    switchOpts?: {
      agentCommand?: string;
      fromMark?: string;
      fromLabel?: string;
      toMark?: string;
      toLabel?: string;
    },
  ) =>
    request<Session>(`/api/sessions/${encodeURIComponent(id)}/resume`, {
      method: 'POST',
      body: JSON.stringify({
        ...(prompt ? { prompt } : {}),
        ...(permissionMode ? { permission_mode: permissionMode } : {}),
        ...(modelId ? { model_id: modelId } : {}),
        ...(modeId ? { mode_id: modeId } : {}),
        ...(switchOpts?.agentCommand ? { agent_command: switchOpts.agentCommand } : {}),
        ...(switchOpts?.fromMark !== undefined ? { from_mark: switchOpts.fromMark } : {}),
        ...(switchOpts?.fromLabel ? { from_label: switchOpts.fromLabel } : {}),
        ...(switchOpts?.toMark !== undefined ? { to_mark: switchOpts.toMark } : {}),
        ...(switchOpts?.toLabel ? { to_label: switchOpts.toLabel } : {}),
      }),
    }),
  updateSessionModel: (id: string, modelId: string) =>
    request<Session>(`/api/sessions/${encodeURIComponent(id)}/model`, {
      method: 'PATCH',
      body: JSON.stringify({ model_id: modelId }),
    }),
  updateSessionTitle: (id: string, title: string) =>
    request<Session>(`/api/sessions/${encodeURIComponent(id)}/title`, {
      method: 'PATCH',
      body: JSON.stringify({ title }),
    }),
  regenerateSessionTitle: (id: string) =>
    request<Session>(`/api/sessions/${encodeURIComponent(id)}/generate-title`, {
      method: 'POST',
    }),
  stopSession: (id: string) =>
    request<Session>(`/api/sessions/${encodeURIComponent(id)}/stop`, {
      method: 'POST',
    }),
  getSessionEvents: (id: string) =>
    request<ACPEvent[]>(`/api/sessions/${encodeURIComponent(id)}/events`),
  getSpawnProposalStates: (id: string) =>
    request<Record<string, import('./types/api').SpawnProposalState>>(
      `/api/sessions/${encodeURIComponent(id)}/spawn-proposals`,
    ),
  setSpawnProposalState: (
    id: string,
    key: string,
    state: import('./types/api').SpawnProposalState,
  ) =>
    request<import('./types/api').SpawnProposalState>(
      `/api/sessions/${encodeURIComponent(id)}/spawn-proposals/${encodeURIComponent(key)}`,
      {
        method: 'PUT',
        body: JSON.stringify(state),
      },
    ),
  getSessionEventsPage: (
    id: string,
    opts?: { beforeId?: number; afterId?: number; limit?: number },
  ) => {
    const params = new URLSearchParams({ paged: '1' });
    if (opts?.beforeId && opts.beforeId > 0) params.set('before_id', String(opts.beforeId));
    if (opts?.afterId && opts.afterId > 0) params.set('after_id', String(opts.afterId));
    if (opts?.limit && opts.limit > 0) params.set('limit', String(opts.limit));
    return request<{
      events: Array<{ id: number; payload: ACPEvent; created_at: string }>;
      next_before_id: number;
      last_id: number;
      has_more: boolean;
    }>(`/api/sessions/${encodeURIComponent(id)}/events?${params.toString()}`);
  },
  getSessionExportUrl: (id: string, format: 'md' | 'json' = 'md', includeDiff = true) =>
    `/api/sessions/${encodeURIComponent(id)}/export?format=${format}${includeDiff ? '&include_diff=1' : ''}`,
  listPromptTemplates: () =>
    request<import('./types/api').PromptTemplate[]>('/api/prompt-templates'),
  createPromptTemplate: (title: string, content: string) =>
    request<import('./types/api').PromptTemplate>('/api/prompt-templates', {
      method: 'POST',
      body: JSON.stringify({ title, content }),
    }),
  updatePromptTemplate: (id: string, title: string, content: string) =>
    request<import('./types/api').PromptTemplate>(
      `/api/prompt-templates/${encodeURIComponent(id)}`,
      {
        method: 'PUT',
        body: JSON.stringify({ title, content }),
      },
    ),
  deletePromptTemplate: (id: string) =>
    request<{ deleted: boolean; id: string }>(
      `/api/prompt-templates/${encodeURIComponent(id)}`,
      { method: 'DELETE' },
    ),
  getSessionPRStatus: (id: string) =>
    request<import('./types/api').PRStatusResponse>(
      `/api/sessions/${encodeURIComponent(id)}/pr/status`,
    ),
  getSessionPRCILogs: (id: string, checkUrl?: string) =>
    request<{ provider: string; logs: string; truncated?: boolean }>(
      `/api/sessions/${encodeURIComponent(id)}/pr/ci-logs`,
      {
        method: 'POST',
        body: JSON.stringify(checkUrl ? { check_url: checkUrl } : {}),
      },
    ),
  getUsageOverview: (period: import('./types/api').UsagePeriod = 'month') =>
    request<import('./types/api').UsageOverview>(
      `/api/usage?period=${encodeURIComponent(period)}`,
    ),
  resetUsage: (workspaceId?: string) =>
    request<{ deleted: number }>(
      workspaceId
        ? `/api/workspaces/${encodeURIComponent(workspaceId)}/usage`
        : '/api/usage',
      { method: 'DELETE' },
    ),
  getWorkspaceUsage: (workspaceId: string) =>
    request<import('./types/api').UsageSummary>(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/usage`,
    ),
  getSessionUsage: (sessionId: string) =>
    request<import('./types/api').UsageSummary>(
      `/api/sessions/${encodeURIComponent(sessionId)}/usage`,
    ),
  getSessionDiff: (id: string) =>
    request<SessionDiffResponse>(`/api/sessions/${encodeURIComponent(id)}/diff`),
  listSessionFiles: (id: string, path = '') =>
    request<SessionFilesResponse>(
      path
        ? `/api/sessions/${encodeURIComponent(id)}/files?path=${encodeURIComponent(path)}`
        : `/api/sessions/${encodeURIComponent(id)}/files`,
    ),
  searchSessionFiles: (id: string, query: string) =>
    request<SessionFilesResponse>(
      `/api/sessions/${encodeURIComponent(id)}/search-files?q=${encodeURIComponent(query)}`,
    ),
  grepSessionFiles: (id: string, query: string, mode: 'text' | 'symbols' = 'text') =>
    request<SessionGrepResponse>(
      `/api/sessions/${encodeURIComponent(id)}/grep-files?q=${encodeURIComponent(query)}&mode=${mode}`,
    ),
  readSessionFile: (id: string, path: string) =>
    request<SessionFileResponse>(
      `/api/sessions/${encodeURIComponent(id)}/file?path=${encodeURIComponent(path)}`,
    ),
  writeSessionFile: (id: string, path: string, content: string) =>
    request<SessionFileResponse>(`/api/sessions/${encodeURIComponent(id)}/file`, {
      method: 'PUT',
      body: JSON.stringify({ path, content }),
    }),
  sessionFileRawUrl: (id: string, path: string) =>
    `/api/sessions/${encodeURIComponent(id)}/file/raw?path=${encodeURIComponent(path)}`,
  mergeSession: (id: string, message?: string, cleanup = false, target?: 'parent' | 'main') =>
    request<{ status: string; merged_into?: string }>(
      `/api/sessions/${encodeURIComponent(id)}/merge`,
      {
        method: 'POST',
        body: JSON.stringify({
          message: message ?? '',
          cleanup,
          ...(target ? { target } : {}),
        }),
      },
    ),
  checkSessionMerge: (id: string) =>
    request<MergeCheckResult>(`/api/sessions/${encodeURIComponent(id)}/merge-check`),
  verifySession: (id: string, command?: string) =>
    request<import('./types/api').VerifyResult>(
      `/api/sessions/${encodeURIComponent(id)}/verify`,
      {
        method: 'POST',
        body: JSON.stringify(command ? { command } : {}),
      },
    ),
  rebaseSession: (id: string, targetBranch?: string, abort = false) =>
    request<{ rebased?: boolean; aborted?: boolean; target_branch?: string; conflicts?: string[] }>(
      `/api/sessions/${encodeURIComponent(id)}/rebase`,
      {
        method: 'POST',
        body: JSON.stringify({ target_branch: targetBranch ?? '', abort }),
      },
    ),
  stageSessionFiles: (id: string, files: string[], unstage = false) =>
    request<{ ok: boolean; files: string[]; unstaged: boolean }>(
      `/api/sessions/${encodeURIComponent(id)}/stage`,
      {
        method: 'POST',
        body: JSON.stringify({ files, unstage }),
      },
    ),
  discardSessionFiles: (id: string, files: string[]) =>
    request<{ discarded: boolean; files: string[] }>(
      `/api/sessions/${encodeURIComponent(id)}/discard`,
      {
        method: 'POST',
        body: JSON.stringify({ files }),
      },
    ),
  createSessionCheckpoint: (id: string, turnId?: string) =>
    request<{ turn_id: string; tree_sha: string }>(
      `/api/sessions/${encodeURIComponent(id)}/checkpoint`,
      {
        method: 'POST',
        body: JSON.stringify(turnId ? { turn_id: turnId } : {}),
      },
    ),
  rewindSession: (id: string, turnId: string) =>
    request<{ rewound: boolean; turn_id: string }>(
      `/api/sessions/${encodeURIComponent(id)}/rewind`,
      {
        method: 'POST',
        body: JSON.stringify({ turn_id: turnId }),
      },
    ),
  deleteSession: (id: string) =>
    request<void>(`/api/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listMCPServers: () =>
    request<{ servers: MCPServer[] }>('/api/mcp-servers'),
  createMCPServer: (payload: CreateMCPServerRequest) =>
    request<MCPServer>('/api/mcp-servers', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  toggleMCPServer: (id: string, enabled: boolean) =>
    request<MCPServer>(`/api/mcp-servers/${encodeURIComponent(id)}/toggle`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled }),
    }),
  deleteMCPServer: (id: string) =>
    request<void>(`/api/mcp-servers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getBrowserMCPDeps: () =>
    request<BrowserMCPDepsStatus>('/api/mcp-servers/browser-deps'),
  installPlaywrightChromium: () =>
    request<BrowserMCPDepsStatus>('/api/mcp-servers/browser-deps/install', { method: 'POST' }),
  getLiveBrowserStatus: () =>
    request<import('./types/api').LiveBrowserStatus>('/api/browser/live/status'),
  startLiveBrowser: (url?: string) =>
    request<import('./types/api').LiveBrowserStatus>('/api/browser/live/start', {
      method: 'POST',
      body: JSON.stringify(url ? { url } : {}),
    }),
  stopLiveBrowser: () =>
    request<import('./types/api').LiveBrowserStatus>('/api/browser/live/stop', { method: 'POST' }),
  navigateLiveBrowser: (url: string) =>
    request<import('./types/api').LiveBrowserStatus>('/api/browser/live/navigate', {
      method: 'POST',
      body: JSON.stringify({ url }),
    }),
  liveBrowserStreamUrl: () => wsUrl('/api/browser/live/stream'),
  getVoiceStatus: () => request<VoiceStatus>('/api/voice/status'),
  downloadVoiceModel: (model: 'base' | 'small' | 'large-v3-turbo') =>
    request<VoiceStatus>('/api/voice/download-model', {
      method: 'POST',
      body: JSON.stringify({ model }),
    }),
  getTTSStatus: (lang?: VoiceLanguage) =>
    request<import('./types/api').TTSStatus>(
      lang ? `/api/voice/tts/status?lang=${encodeURIComponent(lang)}` : '/api/voice/tts/status',
    ),
  downloadTTSModel: (model: import('./types/api').TTSModelId) =>
    request<import('./types/api').TTSStatus>('/api/voice/tts/download-model', {
      method: 'POST',
      body: JSON.stringify({ model }),
    }),
  synthesizeSpeech: async (
    text: string,
    lang: VoiceLanguage,
    rate: number,
    signal?: AbortSignal,
  ): Promise<Blob> => {
    const res = await fetchWithCSRF('/api/voice/tts/speak', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text, lang, rate }),
      signal,
    });
    if (!res.ok) {
      let msg = `${res.status} ${res.statusText}`;
      try {
        const body = (await res.json()) as { error?: string };
        if (body.error) msg = body.error;
      } catch {
        // keep status text
      }
      throw new Error(msg);
    }
    return res.blob();
  },
  transcribeVoice: async (audio: Blob, lang: VoiceLanguage): Promise<{ text: string }> => {
    const form = new FormData();
    form.append('audio', audio, 'voice.webm');
    form.append('lang', lang);
    const res = await fetchWithCSRF('/api/voice/transcribe', { method: 'POST', body: form });
    if (!res.ok) {
      let msg = `${res.status} ${res.statusText}`;
      try {
        const body = (await res.json()) as { error?: string };
        if (body.error) msg = body.error;
      } catch {
        // keep status text
      }
      throw new Error(msg);
    }
    return (await res.json()) as { text: string };
  },
};
