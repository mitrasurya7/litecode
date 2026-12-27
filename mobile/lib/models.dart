import 'dart:convert';

const String kResearchWorkspaceId = '__research__';

class ConnectionConfig {
  final String url;
  final String token;

  const ConnectionConfig({required this.url, required this.token});

  String get normalizedUrl => url.trim().replaceAll(RegExp(r'/+$'), '');

  static ConnectionConfig? tryParseQrPayload(String raw) {
    try {
      final decoded = jsonDecode(raw.trim());
      if (decoded is! Map<String, dynamic>) return null;
      final url = (decoded['url'] as String? ?? '').trim();
      final token = (decoded['token'] as String? ?? '').trim();
      if (token.isEmpty) return null;
      return ConnectionConfig(url: url, token: token);
    } catch (_) {
      return null;
    }
  }
}

class PermissionModeOption {
  final String id;
  final String label;
  final String description;

  const PermissionModeOption({
    required this.id,
    required this.label,
    required this.description,
  });
}

const List<PermissionModeOption> kPermissionModes = [
  PermissionModeOption(
    id: 'approval-required',
    label: 'Approval required',
    description: 'Ask before editing files or running actions.',
  ),
  PermissionModeOption(
    id: 'auto-accept-edits',
    label: 'Auto-accept edits',
    description: 'Auto-approve edits, ask before other actions.',
  ),
  PermissionModeOption(
    id: 'auto',
    label: 'Auto',
    description: 'Auto-approve edits and safe actions.',
  ),
  PermissionModeOption(
    id: 'full-access',
    label: 'Full access',
    description: 'Auto-approve all actions without asking.',
  ),
];

PermissionModeOption permissionModeById(String? id) {
  for (final opt in kPermissionModes) {
    if (opt.id == id) return opt;
  }
  return kPermissionModes.first;
}

class Workspace {
  final String id;
  final String name;
  final String repoPath;
  final bool isGitRepo;
  final List<String> subRepos;

  const Workspace({
    required this.id,
    required this.name,
    required this.repoPath,
    required this.isGitRepo,
    this.subRepos = const [],
  });

  factory Workspace.fromJson(Map<String, dynamic> j) {
    final rawSubs = j['sub_repos'];
    final subs = rawSubs is List
        ? rawSubs.whereType<String>().where((s) => s.isNotEmpty).toList()
        : const <String>[];
    return Workspace(
      id: j['id'] as String? ?? '',
      name: j['name'] as String? ?? '',
      repoPath: j['repo_path'] as String? ?? '',
      isGitRepo: j['is_git_repo'] as bool? ?? true,
      subRepos: subs,
    );
  }
}

class ProviderInfo {
  final String id;
  final String name;
  final String command;
  final String launchCmd;
  final String kind;
  final String? mark;
  final bool installed;

  const ProviderInfo({
    required this.id,
    required this.name,
    required this.command,
    required this.launchCmd,
    required this.kind,
    this.mark,
    required this.installed,
  });

  factory ProviderInfo.fromJson(Map<String, dynamic> j) => ProviderInfo(
        id: j['id'] as String? ?? '',
        name: j['name'] as String? ?? '',
        command: j['command'] as String? ?? '',
        launchCmd: j['launch_cmd'] as String? ?? '',
        kind: j['kind'] as String? ?? 'cli',
        mark: j['mark'] as String?,
        installed: j['installed'] as bool? ?? false,
      );
}

class ACPOption {
  final String id;
  final String name;
  final String? description;

  const ACPOption({
    required this.id,
    required this.name,
    this.description,
  });

  factory ACPOption.fromJson(Map<String, dynamic> j) => ACPOption(
        id: j['id'] as String? ?? '',
        name: j['name'] as String? ?? '',
        description: j['description'] as String?,
      );
}

class ACPModelsCatalog {
  final List<ACPOption> models;
  final List<ACPOption> modes;
  final List<ACPOption> codexModels;
  final Map<String, List<ACPOption>> providerModels;

  const ACPModelsCatalog({
    this.models = const [],
    this.modes = const [],
    this.codexModels = const [],
    this.providerModels = const {},
  });

  factory ACPModelsCatalog.fromJson(Map<String, dynamic> j) {
    List<ACPOption> parseList(dynamic raw) {
      if (raw is! List) return const [];
      return raw
          .whereType<Map<String, dynamic>>()
          .map(ACPOption.fromJson)
          .where((o) => o.id.isNotEmpty)
          .toList();
    }

    final pm = <String, List<ACPOption>>{};
    final rawPm = j['provider_models'];
    if (rawPm is Map<String, dynamic>) {
      for (final entry in rawPm.entries) {
        final list = parseList(entry.value);
        if (list.isNotEmpty) pm[entry.key] = list;
      }
    }

    return ACPModelsCatalog(
      models: parseList(j['models']),
      modes: parseList(j['modes']),
      codexModels: parseList(j['codex_models']),
      providerModels: pm,
    );
  }
}

class PickerModel {
  final String id;
  final String rawModelId;
  final String name;
  final String providerId;
  final String group;
  final String launchCmd;
  final bool installed;
  final String? description;

  const PickerModel({
    required this.id,
    required this.rawModelId,
    required this.name,
    required this.providerId,
    required this.group,
    required this.launchCmd,
    this.installed = true,
    this.description,
  });

  String get shortLabel => name.replaceFirst(RegExp(r'^Gemini\s+', caseSensitive: false), '').trim();
}

/// Builds the unified list of selectable ACP models across all installed providers,
/// mirroring `buildLaunchModels` in `web/src/components/ModelPickerPopover.tsx`.
List<PickerModel> buildLaunchModels(
  ACPModelsCatalog catalog,
  List<ProviderInfo> providers,
) {
  final out = <PickerModel>[];

  final agyInfo = providers.cast<ProviderInfo?>().firstWhere(
        (p) => p?.id == 'agy',
        orElse: () => null,
      );
  final agyInstalled = agyInfo?.installed ?? true;
  final agyCmd = (agyInfo?.launchCmd.isNotEmpty ?? false)
      ? agyInfo!.launchCmd
      : 'agy acp --stdio';

  if (agyInstalled && catalog.models.isNotEmpty) {
    for (final m in catalog.models) {
      out.add(PickerModel(
        id: m.id,
        rawModelId: m.id,
        name: m.name,
        providerId: 'agy',
        group: 'Antigravity',
        launchCmd: agyCmd,
        installed: true,
        description: m.description,
      ));
    }
  } else if (agyInstalled) {
    out.add(PickerModel(
      id: 'agy-acp',
      rawModelId: '',
      name: 'Antigravity ACP',
      providerId: 'agy',
      group: 'Antigravity',
      launchCmd: agyCmd,
      installed: true,
      description: 'Native Google ACP chat',
    ));
  }

  for (final p in providers) {
    if (p.kind != 'acp' || p.id == 'agy' || !p.installed) continue;
    final dynModels = p.id == 'codex'
        ? catalog.codexModels
        : (catalog.providerModels[p.id] ?? const <ACPOption>[]);
    if (dynModels.isNotEmpty) {
      for (final m in dynModels) {
        out.add(PickerModel(
          id: p.id == 'codex' ? m.id : '${p.id}/${m.id}',
          rawModelId: m.id,
          name: m.name,
          providerId: p.id,
          group: p.name,
          launchCmd: p.launchCmd,
          installed: true,
          description: m.description,
        ));
      }
    } else {
      out.add(PickerModel(
        id: p.id,
        rawModelId: '',
        name: p.name,
        providerId: p.id,
        group: p.name,
        launchCmd: p.launchCmd,
        installed: true,
      ));
    }
  }

  return out;
}

String detectProviderIdFromCommand(String agentCommand) {
  final trimmed = agentCommand.trim();
  if (trimmed.startsWith('openai-api:')) {
    return 'custom:${trimmed.substring('openai-api:'.length)}';
  }
  final lower = trimmed.toLowerCase();
  final bin = lower.split(RegExp(r'\s+')).first.split('/').last;
  if (bin == 'codex') return 'codex';
  if (bin == 'claude') return 'claude';
  if (bin == 'opencode') return 'opencode';
  if (bin == 'omp') return 'omp';
  return 'agy';
}

class Session {
  final String id;
  final String workspaceId;
  final String? parentSessionId;
  final String? role;
  final String? repoSubpath;
  final String title;
  final String branchName;
  final String worktreePath;
  final String agentCommand;
  final String? modelId;
  final String status;
  final bool isWorking;
  final String? pendingApproval;
  final int pendingApprovalCount;
  final String createdAt;

  const Session({
    required this.id,
    required this.workspaceId,
    this.parentSessionId,
    this.role,
    this.repoSubpath,
    required this.title,
    required this.branchName,
    this.worktreePath = '',
    required this.agentCommand,
    this.modelId,
    required this.status,
    required this.isWorking,
    this.pendingApproval,
    required this.pendingApprovalCount,
    required this.createdAt,
  });

  bool get needsApproval =>
      pendingApprovalCount > 0 || (pendingApproval?.isNotEmpty ?? false);

  bool get isActive => status == 'running' || isWorking;

  bool get isResearch => workspaceId == kResearchWorkspaceId;

  Session copyWith({
    String? title,
    String? agentCommand,
    String? modelId,
    String? status,
    bool? isWorking,
  }) =>
      Session(
        id: id,
        workspaceId: workspaceId,
        parentSessionId: parentSessionId,
        role: role,
        repoSubpath: repoSubpath,
        title: title ?? this.title,
        branchName: branchName,
        worktreePath: worktreePath,
        agentCommand: agentCommand ?? this.agentCommand,
        modelId: modelId ?? this.modelId,
        status: status ?? this.status,
        isWorking: isWorking ?? this.isWorking,
        pendingApproval: pendingApproval,
        pendingApprovalCount: pendingApprovalCount,
        createdAt: createdAt,
      );

  factory Session.fromJson(Map<String, dynamic> j) => Session(
        id: j['id'] as String? ?? '',
        workspaceId: j['workspace_id'] as String? ?? '',
        parentSessionId: j['parent_session_id'] as String?,
        role: j['role'] as String?,
        repoSubpath: j['repo_subpath'] as String?,
        title: j['title'] as String? ?? 'Untitled Session',
        branchName: j['branch_name'] as String? ?? '',
        worktreePath: j['worktree_path'] as String? ?? '',
        agentCommand: j['agent_command'] as String? ?? '',
        modelId: j['model_id'] as String?,
        status: j['status'] as String? ?? 'idle',
        isWorking: j['is_working'] as bool? ?? false,
        pendingApproval: j['pending_approval'] as String?,
        pendingApprovalCount: (j['pending_approval_count'] as num?)?.toInt() ?? 0,
        createdAt: j['created_at'] as String? ?? '',
      );
}

class ACPPermissionOption {
  final String optionId;
  final String name;
  final String? kind;

  const ACPPermissionOption({
    required this.optionId,
    required this.name,
    this.kind,
  });

  bool get isReject {
    final k = (kind ?? '').toLowerCase();
    final n = name.toLowerCase();
    return k.contains('reject') ||
        k.contains('deny') ||
        n.contains('reject') ||
        n.contains('deny') ||
        n.contains('cancel');
  }

  factory ACPPermissionOption.fromJson(Map<String, dynamic> j) =>
      ACPPermissionOption(
        optionId: j['optionId'] as String? ?? '',
        name: j['name'] as String? ?? '',
        kind: j['kind'] as String?,
      );
}

class ACPEvent {
  final String type;
  final String? id;
  final String? text;
  final String? title;
  final String? status;
  final dynamic rawId;
  final List<ACPPermissionOption> options;
  final List<ACPOption> models;
  final String? currentModel;
  final List<ACPOption> modes;
  final String? currentMode;
  final String? currentPermissionMode;
  final String? fromLabel;
  final String? toLabel;
  final int? totalTokens;
  final int? contextUsed;
  final int? contextLimit;

  const ACPEvent({
    required this.type,
    this.id,
    this.text,
    this.title,
    this.status,
    this.rawId,
    this.options = const [],
    this.models = const [],
    this.currentModel,
    this.modes = const [],
    this.currentMode,
    this.currentPermissionMode,
    this.fromLabel,
    this.toLabel,
    this.totalTokens,
    this.contextUsed,
    this.contextLimit,
  });

  factory ACPEvent.fromJson(Map<String, dynamic> j) {
    final rawOpts = j['options'];
    final opts = rawOpts is List
        ? rawOpts
            .whereType<Map<String, dynamic>>()
            .map(ACPPermissionOption.fromJson)
            .toList()
        : const <ACPPermissionOption>[];

    final rawModels = j['models'];
    final models = rawModels is List
        ? rawModels
            .whereType<Map<String, dynamic>>()
            .map(ACPOption.fromJson)
            .toList()
        : const <ACPOption>[];

    final rawModes = j['modes'];
    final modes = rawModes is List
        ? rawModes
            .whereType<Map<String, dynamic>>()
            .map(ACPOption.fromJson)
            .toList()
        : const <ACPOption>[];

    return ACPEvent(
      type: j['type'] as String? ?? '',
      id: j['id'] as String?,
      text: j['text'] as String?,
      title: j['title'] as String?,
      status: j['status'] as String?,
      rawId: j['raw_id'],
      options: opts,
      models: models,
      currentModel: j['current_model'] as String?,
      modes: modes,
      currentMode: j['current_mode'] as String?,
      currentPermissionMode: j['current_permission_mode'] as String?,
      fromLabel: j['from_label'] as String?,
      toLabel: j['to_label'] as String?,
      totalTokens: (j['total_tokens'] as num?)?.toInt(),
      contextUsed: (j['context_used'] as num?)?.toInt(),
      contextLimit: (j['context_limit'] as num?)?.toInt(),
    );
  }
}

class SessionDiff {
  final String sessionId;
  final String branchName;
  final String diff;
  final String status;
  final bool isGitRepo;

  const SessionDiff({
    required this.sessionId,
    required this.branchName,
    required this.diff,
    required this.status,
    required this.isGitRepo,
  });

  factory SessionDiff.fromJson(Map<String, dynamic> j) => SessionDiff(
        sessionId: j['session_id'] as String? ?? '',
        branchName: j['branch_name'] as String? ?? '',
        diff: j['diff'] as String? ?? '',
        status: j['status'] as String? ?? '',
        isGitRepo: j['is_git_repo'] as bool? ?? true,
      );
}

class FileEntry {
  final String name;
  final String path;
  final bool isDir;
  final int size;

  const FileEntry({
    required this.name,
    required this.path,
    this.isDir = false,
    this.size = 0,
  });

  factory FileEntry.fromJson(Map<String, dynamic> j) => FileEntry(
        name: j['name'] as String? ?? '',
        path: j['path'] as String? ?? '',
        isDir: j['is_dir'] as bool? ?? false,
        size: (j['size'] as num?)?.toInt() ?? 0,
      );
}

class Skill {
  final String id;
  final String name;
  final String description;
  final String scope;
  final bool enabled;

  const Skill({
    required this.id,
    required this.name,
    required this.description,
    required this.scope,
    required this.enabled,
  });

  factory Skill.fromJson(Map<String, dynamic> j) => Skill(
        id: j['id'] as String? ?? '',
        name: j['name'] as String? ?? '',
        description: j['description'] as String? ?? '',
        scope: j['scope'] as String? ?? 'global',
        enabled: j['enabled'] as bool? ?? false,
      );
}

class BtwMessage {
  final String role; // 'user' | 'assistant'
  final String text;

  const BtwMessage({required this.role, required this.text});

  Map<String, dynamic> toJson() => {'role': role, 'text': text};
}

class BtwStreamEvent {
  final String? chunk;
  final String? answer;
  final String? error;
  final bool done;

  const BtwStreamEvent({
    this.chunk,
    this.answer,
    this.error,
    this.done = false,
  });

  factory BtwStreamEvent.fromJson(Map<String, dynamic> j) => BtwStreamEvent(
        chunk: j['chunk'] as String?,
        answer: j['answer'] as String?,
        error: j['error'] as String?,
        done: j['done'] as bool? ?? false,
      );
}

class UploadedAttachment {
  final String id;
  final String name;
  final String filename;
  final String path;
  final int size;
  final String mimeType;
  final String url;

  const UploadedAttachment({
    required this.id,
    required this.name,
    required this.filename,
    required this.path,
    required this.size,
    required this.mimeType,
    required this.url,
  });

  factory UploadedAttachment.fromJson(Map<String, dynamic> j) =>
      UploadedAttachment(
        id: j['id'] as String? ?? '',
        name: j['name'] as String? ?? '',
        filename: j['filename'] as String? ?? '',
        path: j['path'] as String? ?? '',
        size: (j['size'] as num?)?.toInt() ?? 0,
        mimeType: j['mime_type'] as String? ?? '',
        url: j['url'] as String? ?? '',
      );
}

class ComposerAttachment {
  final String id;
  final String name;
  final int size;
  final String mimeType;
  final UploadedAttachment? uploaded;
  final String? localPath;
  final String? inlineText;

  const ComposerAttachment({
    required this.id,
    required this.name,
    required this.size,
    required this.mimeType,
    this.uploaded,
    this.localPath,
    this.inlineText,
  });

  bool get isImage => uploaded != null;

  factory ComposerAttachment.image(
    UploadedAttachment uploaded, {
    String? localPath,
  }) =>
      ComposerAttachment(
        id: uploaded.id.isNotEmpty
            ? uploaded.id
            : '${DateTime.now().microsecondsSinceEpoch}',
        name: uploaded.name,
        size: uploaded.size,
        mimeType: uploaded.mimeType,
        uploaded: uploaded,
        localPath: localPath,
      );

  factory ComposerAttachment.textFile({
    required String name,
    required String content,
    required int size,
    String mimeType = 'text/plain',
    String? localPath,
  }) =>
      ComposerAttachment(
        id: 'txt_${DateTime.now().microsecondsSinceEpoch}_${name.hashCode}',
        name: name,
        size: size,
        mimeType: mimeType,
        localPath: localPath,
        inlineText: content,
      );
}

/// Formats prompt text + staged phone attachments, matching web's
/// `formatPromptWithAttachments` for uploaded images and fencing text files.
String formatPromptWithAttachments(
  String prompt,
  List<ComposerAttachment> attachments,
) {
  final text = prompt.trim();
  if (attachments.isEmpty) return text;
  final blocks = <String>[];
  for (final a in attachments) {
    if (a.uploaded != null) {
      blocks.add('[Attached image "${a.name}": ${a.uploaded!.path}]');
    } else if (a.inlineText != null) {
      var fence = '```';
      while (a.inlineText!.contains(fence)) {
        fence += '`';
      }
      blocks.add('[Attached file "${a.name}"]\n$fence\n${a.inlineText}\n$fence');
    }
  }
  if (blocks.isEmpty) return text;
  return text.isEmpty ? blocks.join('\n\n') : '$text\n\n${blocks.join('\n\n')}';
}
