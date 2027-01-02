export const RESEARCH_WORKSPACE_ID = '__research__';

export function isResearchWorkspace(workspaceId?: string | null): boolean {
  return workspaceId === RESEARCH_WORKSPACE_ID;
}

export type SessionStatus = 'running' | 'idle' | 'completed' | 'error';

export type PermissionMode =
  | 'approval-required'
  | 'auto-accept-edits'
  | 'auto'
  | 'full-access';

export interface Workspace {
  id: string;
  name: string;
  repo_path: string;
  verify_command?: string;
  is_git_repo?: boolean;
  sub_repos?: string[];
  created_at: string;
}

export interface VerifyResult {
  ok: boolean;
  command: string;
  exit_code: number;
  duration_ms: number;
  output: string;
  truncated?: boolean;
  timed_out?: boolean;
}

export interface PromptTemplate {
  id: string;
  title: string;
  content: string;
  created_at: string;
}

export interface PRCheckItem {
  name: string;
  status: 'passing' | 'failing' | 'pending';
  conclusion?: string;
  url?: string;
}

export interface PRStatusResponse {
  provider: string;
  has_pr: boolean;
  pr_url?: string;
  pr_title?: string;
  pr_number?: number;
  pr_state?: string;
  overall: 'passing' | 'failing' | 'pending' | 'none' | 'unknown';
  checks: PRCheckItem[];
  error?: string;
}

export interface ModelUsageSummary {
  model_id: string;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  total_tokens: number;
  turns: number;
}

export type UsagePeriod = 'day' | 'month' | 'year' | 'all';

export interface WorkspaceUsageItem {
  workspace_id: string;
  workspace_name: string;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  total_tokens: number;
  turns: number;
  sessions: number;
}

export interface UsageSeriesPoint {
  bucket: string;
  total_tokens: number;
  turns: number;
}

export interface UsageOverview {
  period: UsagePeriod;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  total_tokens: number;
  turns: number;
  sessions: number;
  by_workspace: WorkspaceUsageItem[];
  by_model: ModelUsageSummary[];
  series?: UsageSeriesPoint[];
}

export interface UsageSummary {
  workspace_id?: string;
  session_id?: string;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  total_tokens: number;
  turns: number;
  sessions?: number;
  by_model?: ModelUsageSummary[];
}

export interface WorkspaceRepoInfo {
  name: string;
  branch: string;
}

export interface Session {
  id: string;
  workspace_id: string;
  parent_session_id?: string;
  role?: string;
  repo_subpath?: string;
  title: string;
  branch_name: string;
  worktree_path: string;
  agent_command: string;
  model_id?: string;
  status: SessionStatus;
  is_working?: boolean;
  pending_approval?: string;
  pending_approval_count?: number;
  created_at: string;
}

export interface CreateWorkspaceRequest {
  name: string;
  repo_path: string;
  init_git?: boolean;
}

export interface CreateSessionRequest {
  workspace_id: string;
  parent_session_id?: string;
  role?: string;
  repo_subpath?: string;
  title: string;
  agent_command: string;
  prompt?: string;
  model_id?: string;
  mode_id?: string;
  permission_mode?: PermissionMode;
  use_worktree?: boolean;
}

export interface CreateSubagentRequest {
  title?: string;
  role?: string;
  repo_subpath?: string;
  agent_command?: string;
  prompt?: string;
  model_id?: string;
  mode_id?: string;
  permission_mode?: PermissionMode;
  use_worktree?: boolean;
  inherit_context?: boolean;
  allow_duplicate?: boolean;
}

export interface ReportToParentResponse {
  status: string;
  parent_session_id: string;
  summary: string;
}

export interface BtwMessage {
  role: 'user' | 'assistant';
  text: string;
}

export interface IDEInfo {
  id: string;
  name: string;
  command: string;
  kind?: 'ide' | 'terminal';
}

export interface ShellInfo {
  id: string;
  name: string;
  path: string;
  is_default: boolean;
}

export interface SessionShell {
  shell_id: string;
  shell: string;
  path: string;
}

export interface SessionDiffResponse {
  session_id: string;
  branch_name: string;
  diff: string;
  status: string;
  is_git_repo?: boolean;
  multi_repo?: boolean;
}

export interface FileEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
}

export interface SessionFilesResponse {
  path: string;
  entries: FileEntry[];
}

export interface SessionFileResponse {
  path: string;
  size: number;
  content: string;
  binary: boolean;
  truncated: boolean;
}

export type FileSearchMode = 'files' | 'text' | 'symbols';

export interface FileSearchMatch {
  path: string;
  line: number;
  snippet: string;
  symbol?: string;
  kind?: 'fn' | 'type' | 'var';
}

export interface SessionGrepResponse {
  mode: 'text' | 'symbols';
  matches: FileSearchMatch[];
}

export interface UploadedAttachment {
  id: string;
  name: string;
  filename: string;
  path: string;
  size: number;
  mime_type: string;
  url: string;
  sha256?: string;
}

export type WsClientMessage =
  | { type: 'input'; data: string }
  | { type: 'resize'; rows: number; cols: number }
  | { type: 'prompt'; text: string }
  | { type: 'permission_response'; raw_id: unknown; option_id: string }
  | { type: 'set_model'; model_id: string }
  | { type: 'set_mode'; mode_id: string }
  | { type: 'set_permission_mode'; permission_mode: PermissionMode }
  | { type: 'cancel' };

export interface ACPPermissionOption {
  optionId: string;
  name: string;
  kind?: string;
}

export interface ACPOption {
  id: string;
  name: string;
  description?: string;
}

export interface ACPStatus {
  acp_home: string;
  installed: boolean;
  authenticated: boolean;
  login_running: boolean;
}

export type ProviderCategory = 'official' | 'community' | 'custom' | 'other';

export interface ProviderInfo {
  id: string;
  name: string;
  command: string;
  launch_cmd: string;
  kind: 'acp' | 'cli';
  category?: ProviderCategory;
  mark?: string;
  install_cmd?: string;
  installed: boolean;
}

export interface ProviderAccount {
  id: string;
  name: string;
  command: string;
  category?: ProviderCategory;
  mark?: string;
  global_config: string;
  scope_dir: string;
  login_cmd: string;
  login_label: string;
  install_cmd?: string;
  installed: boolean;
  authenticated: boolean;
  login_running: boolean;
  install_running?: boolean;
}

export interface CustomProvider {
  id: string;
  name: string;
  base_url: string;
  model: string;
  category?: 'custom' | 'other';
  has_api_key: boolean;
  api_key_hint: string;
  created_at: string;
}

export interface CreateCustomProviderRequest {
  name: string;
  base_url: string;
  api_key?: string;
  model?: string;
  category?: 'custom' | 'other';
}

export type SkillScope = 'global' | 'workspace';

export interface Skill {
  id: string;
  name: string;
  description: string;
  argument_hint?: string;
  license?: string;
  scope: SkillScope;
  source: string;
  path: string;
  editable: boolean;
  enabled: boolean;
  content: string;
  body: string;
}

export interface SkillTemplate {
  id: string;
  name: string;
  description: string;
  argument_hint?: string;
  category: string;
  source_repo?: string;
  license?: string;
  tags?: string[];
  content: string;
}

export interface SkillsResponse {
  skills: Skill[];
  templates: SkillTemplate[];
  global_dir: string;
}

export interface CreateSkillRequest {
  id?: string;
  name: string;
  description?: string;
  argument_hint?: string;
  license?: string;
  body?: string;
  content?: string;
  enabled?: boolean;
}

export interface PairedDevice {
  id: string;
  name: string;
  last_seen_at?: string;
  expires_at?: string;
  created_at: string;
}

export interface MergeCheckResult {
  clean: boolean;
  target_dirty?: boolean;
  conflicts?: string[];
}

export interface ACPEvent {
  seq?: number;
  type:
    | 'status'
    | 'meta'
    | 'user'
    | 'assistant_chunk'
    | 'thought_chunk'
    | 'tool_call'
    | 'permission_request'
    | 'usage'
    | 'handoff'
    | 'turn_done'
    | 'snapshot_done'
    | 'error'
    | 'log';
  id?: string;
  text?: string;
  title?: string;
  status?: string;
  from_mark?: string;
  from_label?: string;
  to_mark?: string;
  to_label?: string;
  options?: ACPPermissionOption[];
  raw_id?: unknown;
  models?: ACPOption[];
  current_model?: string;
  modes?: ACPOption[];
  current_mode?: string;
  current_permission_mode?: PermissionMode;
  input_tokens?: number;
  output_tokens?: number;
  cached_tokens?: number;
  total_tokens?: number;
  context_used?: number;
  context_limit?: number;
}

export type MCPTransport = 'stdio' | 'http' | 'sse';

export interface MCPKeyValue {
  name: string;
  value: string;
}

export interface MCPServer {
  id: string;
  name: string;
  transport: MCPTransport;
  command?: string;
  args?: string[];
  url?: string;
  env_keys: string[];
  header_keys: string[];
  enabled: boolean;
  created_at: string;
}

export interface CreateMCPServerRequest {
  name: string;
  transport: MCPTransport;
  command?: string;
  args?: string[];
  env?: MCPKeyValue[];
  url?: string;
  headers?: MCPKeyValue[];
  enabled?: boolean;
}

export interface BrowserMCPDepsStatus {
  npx_installed: boolean;
  npx_path?: string;
  chrome_installed: boolean;
  chrome_path?: string;
  playwright_chromium_installed: boolean;
  installing: boolean;
  install_error?: string;
}

export interface LiveBrowserStatus {
  running: boolean;
  cdp_url?: string;
  current_url?: string;
  binary_path?: string;
  error?: string;
}

export type VoiceLanguage = 'auto' | 'id' | 'en';
export type TTSModelId = 'id_ID-news_tts-medium' | 'en_US-lessac-medium';

export interface VoiceStatus {
  ffmpeg_installed: boolean;
  ffmpeg_path?: string;
  whisper_installed: boolean;
  whisper_path?: string;
  model_dir: string;
  model_path?: string;
  model_name?: string;
  model_size_bytes?: number;
  ready: boolean;
  downloading: boolean;
  download_model?: string;
  download_progress: number;
  download_error?: string;
}

export interface TailscaleStatus {
  installed: boolean;
  running: boolean;
  serving: boolean;
  url?: string;
  needs_setup?: 'not_installed' | 'not_logged_in' | 'needs_operator' | '';
  error?: string;
  operator_cmd?: string;
}

export interface RemotePairingInfo {
  enabled: boolean;
  source: 'flag' | 'db' | 'none';
  url?: string;
  lan_url?: string;
  lan_accessible: boolean;
  tailscale_url?: string;
  tailscale?: TailscaleStatus;
  token?: string;
  qr_payload?: string;
}

export interface RemoteHost {
  id: string;
  name: string;
  host: string;
  port: number;
  user: string;
  identity_file: string;
  remote_port: number;
  has_token: boolean;
  connected: boolean;
  active: boolean;
  created_at: string;
}

export interface RemoteHostRequest {
  name: string;
  host: string;
  port?: number;
  user?: string;
  identity_file?: string;
  remote_port?: number;
  remote_token?: string;
}

export interface RemoteHostTestResult {
  ok: boolean;
  system?: string;
  binary_path?: string;
  connected?: boolean;
  error?: string;
}

export interface TTSStatus {
  piper_installed: boolean;
  piper_path?: string;
  model_dir: string;
  model_path?: string;
  model_name?: string;
  model_size_bytes?: number;
  ready: boolean;
  downloading: boolean;
  download_model?: string;
  download_progress: number;
  download_error?: string;
}

export interface UpdateStatus {
  current_version: string;
  latest_version?: string;
  update_available: boolean;
  pending_restart_version?: string;
  release_url?: string;
  release_notes?: string;
  published_at?: string;
  asset_name?: string;
  asset_size?: number;
  deb_url?: string;
  can_self_update: boolean;
  requires_elevation?: boolean;
  read_only_reason?: string;
  checked_at?: string;
}

export interface UpdateApplyResponse {
  updated: boolean;
  version: string;
  restarting: boolean;
}

export interface WorktreeStats {
  total_bytes: number;
  reclaimable_bytes: number;
  total_count: number;
  orphan_count: number;
  completed_count: number;
  active_count: number;
}

export interface WorktreePruneResult {
  pruned_orphans: number;
  pruned_completed: number;
  freed_bytes: number;
  errors?: string[];
}

export interface SpawnProposalState {
  status: 'spawned' | 'dismissed';
  count: number;
}
