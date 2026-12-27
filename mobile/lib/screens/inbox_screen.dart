import 'dart:async';

import 'package:flutter/material.dart';

import '../api_client.dart';
import '../models.dart';
import '../notifications.dart';
import '../theme.dart';
import '../widgets/litecode_logo.dart';
import '../widgets/pickers.dart';
import 'diff_screen.dart';
import 'session_screen.dart';

class InboxScreen extends StatefulWidget {
  final LiteCodeApi api;
  final VoidCallback onDisconnect;

  const InboxScreen({
    super.key,
    required this.api,
    required this.onDisconnect,
  });

  @override
  State<InboxScreen> createState() => _InboxScreenState();
}

class _InboxScreenState extends State<InboxScreen> {
  List<Session> _sessions = const [];
  List<Workspace> _workspaces = const [];
  final Set<String> _collapsed = {};
  final _searchCtrl = TextEditingController();
  String _query = '';
  bool _loading = true;
  String? _error;
  Timer? _pollTimer;
  bool _hasInitialPoll = false;
  final Set<String> _prevActiveIds = {};
  final Map<String, int> _prevPendingCounts = {};
  String? _openSessionId;
  String? _pendingTapSessionId;

  String get _serverHost {
    final uri = Uri.tryParse(widget.api.config.normalizedUrl);
    if (uri == null || uri.host.isEmpty) return widget.api.config.normalizedUrl;
    return uri.hasPort ? '${uri.host}:${uri.port}' : uri.host;
  }

  @override
  void initState() {
    super.initState();
    LocalNotifications.setTapHandler(_handleNotificationTap);
    LocalNotifications.requestPermission();
    LocalNotifications.consumeInitialSessionId().then((sid) {
      if (sid != null && sid.isNotEmpty) {
        _handleNotificationTap(sid);
      }
    });
    _refresh();
    _pollTimer = Timer.periodic(
      const Duration(seconds: 6),
      (_) => _refresh(silent: true),
    );
  }

  @override
  void dispose() {
    LocalNotifications.setTapHandler(null);
    _pollTimer?.cancel();
    _searchCtrl.dispose();
    super.dispose();
  }

  void _handleNotificationTap(String sessionId) {
    if (!mounted) return;
    if (_openSessionId == sessionId) return;
    for (final s in _sessions) {
      if (s.id == sessionId) {
        _openSession(s);
        return;
      }
    }
    _pendingTapSessionId = sessionId;
    _refresh(silent: true);
  }

  void _processNotificationTransitions(List<Session> sessions) {
    final nextActive = <String>{};
    final nextPending = <String, int>{};

    for (final s in sessions) {
      final pendingCount = s.pendingApprovalCount > 0
          ? s.pendingApprovalCount
          : (s.needsApproval ? 1 : 0);
      if (s.isActive) nextActive.add(s.id);
      if (pendingCount > 0) nextPending[s.id] = pendingCount;

      if (!_hasInitialPoll) continue;

      final prevPending = _prevPendingCounts[s.id] ?? 0;
      final wasActive = _prevActiveIds.contains(s.id);

      if (pendingCount > prevPending && _openSessionId != s.id) {
        LocalNotifications.showPermissionNeeded(
          sessionId: s.id,
          title: s.title,
          detail: s.pendingApproval,
        );
      } else if (pendingCount == 0 && prevPending > 0) {
        LocalNotifications.cancelPermission(s.id);
      }

      if (wasActive &&
          !s.isActive &&
          pendingCount == 0 &&
          (s.status == 'completed' || s.status == 'idle') &&
          _openSessionId != s.id) {
        LocalNotifications.showSessionCompleted(
          sessionId: s.id,
          title: s.title,
        );
      }
    }

    _hasInitialPoll = true;
    _prevActiveIds
      ..clear()
      ..addAll(nextActive);
    _prevPendingCounts
      ..clear()
      ..addAll(nextPending);
  }

  Future<void> _refresh({bool silent = false}) async {
    if (!silent) {
      setState(() {
        _loading = true;
        _error = null;
      });
    }
    try {
      final results = await Future.wait([
        widget.api.listSessions(),
        widget.api.listWorkspaces(),
      ]);
      if (!mounted) return;
      final nextSessions = results[0] as List<Session>;
      final nextWorkspaces = results[1] as List<Workspace>;
      _processNotificationTransitions(nextSessions);
      setState(() {
        _sessions = nextSessions;
        _workspaces = nextWorkspaces;
        _error = null;
        _loading = false;
      });
      final tapId = _pendingTapSessionId;
      if (tapId != null) {
        _pendingTapSessionId = null;
        for (final s in nextSessions) {
          if (s.id == tapId) {
            _openSession(s);
            break;
          }
        }
      }
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  void _toggleCollapse(String key) {
    setState(() {
      if (_collapsed.contains(key)) {
        _collapsed.remove(key);
      } else {
        _collapsed.add(key);
      }
    });
  }

  Future<void> _openSession(Session session) async {
    _openSessionId = session.id;
    LocalNotifications.cancelPermission(session.id);
    try {
      await Navigator.of(context).push(
        MaterialPageRoute(
          builder: (_) => SessionScreen(api: widget.api, session: session),
        ),
      );
    } finally {
      if (_openSessionId == session.id) _openSessionId = null;
    }
    if (mounted) _refresh(silent: true);
  }

  Future<void> _showSessionActions(Session session) async {
    final action = await showModalBottomSheet<String>(
      context: context,
      builder: (ctx) {
        return SafeArea(
          top: false,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(12, 10, 12, 16),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                Container(
                  width: 36,
                  height: 4,
                  margin: const EdgeInsets.only(bottom: 12),
                  decoration: BoxDecoration(
                    color: LiteCodeColors.inputBorder,
                    borderRadius: BorderRadius.circular(999),
                  ),
                ),
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
                  child: Text(
                    session.title,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: const TextStyle(
                      color: LiteCodeColors.foreground,
                      fontWeight: FontWeight.w600,
                      fontSize: 14.5,
                    ),
                  ),
                ),
                const Divider(height: 16),
                ListTile(
                  leading: const Icon(Icons.edit_outlined, size: 20),
                  title: const Text('Rename'),
                  onTap: () => Navigator.pop(ctx, 'rename'),
                ),
                ListTile(
                  leading: const Icon(Icons.auto_awesome_outlined, size: 20),
                  title: const Text('Regenerate Title'),
                  onTap: () => Navigator.pop(ctx, 'regen'),
                ),
                ListTile(
                  leading: const Icon(Icons.difference_outlined, size: 20),
                  title: const Text('View Diff & Merge'),
                  onTap: () => Navigator.pop(ctx, 'diff'),
                ),
                if (session.isActive)
                  ListTile(
                    leading: const Icon(
                      Icons.stop_circle_outlined,
                      size: 20,
                      color: LiteCodeColors.warning,
                    ),
                    title: const Text('Stop Agent'),
                    onTap: () => Navigator.pop(ctx, 'stop'),
                  ),
                ListTile(
                  leading: const Icon(
                    Icons.delete_outline_rounded,
                    size: 20,
                    color: LiteCodeColors.destructive,
                  ),
                  title: const Text(
                    'Delete Session',
                    style: TextStyle(color: LiteCodeColors.destructive),
                  ),
                  onTap: () => Navigator.pop(ctx, 'delete'),
                ),
              ],
            ),
          ),
        );
      },
    );

    if (action == null || !mounted) return;
    switch (action) {
      case 'rename':
        await _renameSession(session);
        break;
      case 'regen':
        try {
          await widget.api.regenerateSessionTitle(session.id);
          await _refresh(silent: true);
        } on ApiException catch (e) {
          if (mounted) {
            ScaffoldMessenger.of(context)
                .showSnackBar(SnackBar(content: Text(e.toString())));
          }
        }
        break;
      case 'diff':
        await Navigator.of(context).push(
          MaterialPageRoute(
            builder: (_) => DiffScreen(api: widget.api, session: session),
          ),
        );
        break;
      case 'stop':
        try {
          await widget.api.stopSession(session.id);
          await _refresh(silent: true);
        } on ApiException catch (e) {
          if (mounted) {
            ScaffoldMessenger.of(context)
                .showSnackBar(SnackBar(content: Text(e.toString())));
          }
        }
        break;
      case 'delete':
        await _deleteSession(session);
        break;
    }
  }

  Future<void> _renameSession(Session session) async {
    final ctrl = TextEditingController(text: session.title);
    final nextTitle = await showDialog<String>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Rename Session'),
        content: TextField(
          controller: ctrl,
          autofocus: true,
          decoration: const InputDecoration(labelText: 'Title'),
          onSubmitted: (v) => Navigator.pop(ctx, v.trim()),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, ctrl.text.trim()),
            child: const Text('Save'),
          ),
        ],
      ),
    );
    ctrl.dispose();
    if (nextTitle == null || nextTitle.isEmpty || !mounted) return;
    try {
      await widget.api.updateSessionTitle(session.id, nextTitle);
      await _refresh(silent: true);
    } on ApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _deleteSession(Session session) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Delete Session'),
        content: Text(
          'Delete "${session.title}"? This will stop the agent and remove its temporary worktree.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(
              backgroundColor: LiteCodeColors.destructive,
              foregroundColor: Colors.white,
            ),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Delete'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    try {
      await widget.api.deleteSession(session.id);
      await _refresh(silent: true);
    } on ApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _showNewSessionSheet({
    String? initialWorkspaceId,
    String? initialRepoSubpath,
  }) async {
    List<Workspace> workspaces = _workspaces;
    List<ProviderInfo> providers = const [];
    ACPModelsCatalog catalog = const ACPModelsCatalog();

    try {
      final res = await Future.wait([
        widget.api.listWorkspaces(),
        widget.api.listProviders(),
        widget.api.getACPModels().catchError((_) => const ACPModelsCatalog()),
      ]);
      workspaces = res[0] as List<Workspace>;
      providers = res[1] as List<ProviderInfo>;
      catalog = res[2] as ACPModelsCatalog;
    } on ApiException catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text(e.toString())));
      return;
    }

    if (!mounted) return;

    final launchModels = buildLaunchModels(catalog, providers);
    String selectedWs = initialWorkspaceId ??
        (workspaces.isNotEmpty ? workspaces.first.id : kResearchWorkspaceId);
    String? selectedSubpath = initialRepoSubpath;
    PickerModel? selectedModel =
        launchModels.isNotEmpty ? launchModels.first : null;
    String selectedPermission = 'approval-required';
    bool useWorktree = false;

    final titleCtrl = TextEditingController();
    final promptCtrl = TextEditingController();
    bool creating = false;

    Workspace? findWs(String id) {
      for (final w in workspaces) {
        if (w.id == id) return w;
      }
      return null;
    }

    final created = await showModalBottomSheet<Session>(
      context: context,
      isScrollControlled: true,
      builder: (ctx) {
        return StatefulBuilder(
          builder: (ctx, setSheetState) {
            final wsObj = findWs(selectedWs);
            final subRepos = wsObj?.subRepos ?? const <String>[];
            if (selectedSubpath != null && !subRepos.contains(selectedSubpath)) {
              selectedSubpath = null;
            }
            final permMeta = permissionModeById(selectedPermission);

            return SingleChildScrollView(
              padding: EdgeInsets.fromLTRB(
                20,
                12,
                20,
                MediaQuery.of(ctx).viewInsets.bottom + 24,
              ),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Center(
                    child: Container(
                      width: 36,
                      height: 4,
                      margin: const EdgeInsets.only(bottom: 14),
                      decoration: BoxDecoration(
                        color: LiteCodeColors.inputBorder,
                        borderRadius: BorderRadius.circular(999),
                      ),
                    ),
                  ),
                  const Text(
                    'New Session',
                    style: TextStyle(
                      color: LiteCodeColors.foreground,
                      fontSize: 18,
                      fontWeight: FontWeight.w600,
                      letterSpacing: -0.3,
                    ),
                  ),
                  const SizedBox(height: 16),
                  DropdownButtonFormField<String>(
                    initialValue: selectedWs,
                    dropdownColor: LiteCodeColors.popover,
                    decoration: const InputDecoration(
                      labelText: 'Project / Workspace',
                      prefixIcon: Icon(Icons.folder_outlined, size: 18),
                    ),
                    items: [
                      const DropdownMenuItem(
                        value: kResearchWorkspaceId,
                        child: Text('Research (no repo)'),
                      ),
                      ...workspaces.map(
                        (w) => DropdownMenuItem(
                          value: w.id,
                          child: Text(w.name),
                        ),
                      ),
                    ],
                    onChanged: (v) {
                      if (v != null) {
                        setSheetState(() {
                          selectedWs = v;
                          selectedSubpath = null;
                          final nextWs = findWs(v);
                          if (v == kResearchWorkspaceId ||
                              !(nextWs?.isGitRepo ?? false)) {
                            useWorktree = false;
                          }
                        });
                      }
                    },
                  ),
                  if (subRepos.isNotEmpty) ...[
                    const SizedBox(height: 12),
                    DropdownButtonFormField<String>(
                      key: ValueKey('subpath_$selectedWs'),
                      initialValue: selectedSubpath ?? '',
                      dropdownColor: LiteCodeColors.popover,
                      decoration: const InputDecoration(
                        labelText: 'Sub-folder',
                        prefixIcon:
                            Icon(Icons.subdirectory_arrow_right_rounded, size: 18),
                      ),
                      items: [
                        const DropdownMenuItem(
                          value: '',
                          child: Text('Root workspace'),
                        ),
                        ...subRepos.map(
                          (sub) => DropdownMenuItem(
                            value: sub,
                            child: Text(sub),
                          ),
                        ),
                      ],
                      onChanged: (v) {
                        setSheetState(() {
                          selectedSubpath = (v == null || v.isEmpty) ? null : v;
                        });
                      },
                    ),
                  ],
                  const SizedBox(height: 12),
                  // Model Picker Field
                  InkWell(
                    borderRadius: BorderRadius.circular(10),
                    onTap: launchModels.isEmpty
                        ? null
                        : () async {
                            final picked = await showModelPickerSheet(
                              ctx,
                              models: launchModels,
                              selectedModelId: selectedModel?.id,
                            );
                            if (picked != null) {
                              setSheetState(() => selectedModel = picked);
                            }
                          },
                    child: InputDecorator(
                      decoration: const InputDecoration(
                        labelText: 'Model & Agent',
                        prefixIcon: Icon(Icons.auto_awesome_rounded, size: 18),
                        suffixIcon: Icon(Icons.chevron_right_rounded, size: 20),
                      ),
                      child: Text(
                        selectedModel != null
                            ? '${selectedModel!.shortLabel} · ${selectedModel!.group}'
                            : 'Antigravity ACP',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(
                          color: LiteCodeColors.foreground,
                          fontSize: 13.5,
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(height: 12),
                  // Permission Mode Picker Field
                  InkWell(
                    borderRadius: BorderRadius.circular(10),
                    onTap: () async {
                      final picked = await showPermissionModeSheet(
                        ctx,
                        currentMode: selectedPermission,
                      );
                      if (picked != null) {
                        setSheetState(() => selectedPermission = picked);
                      }
                    },
                    child: InputDecorator(
                      decoration: InputDecoration(
                        labelText: 'Permissions',
                        prefixIcon: Icon(
                          permissionModeIcon(selectedPermission),
                          size: 18,
                          color: permissionModeColor(selectedPermission),
                        ),
                        suffixIcon:
                            const Icon(Icons.chevron_right_rounded, size: 20),
                      ),
                      child: Text(
                        permMeta.label,
                        style: const TextStyle(
                          color: LiteCodeColors.foreground,
                          fontSize: 13.5,
                        ),
                      ),
                    ),
                  ),
                  if (selectedWs != kResearchWorkspaceId &&
                      (wsObj?.isGitRepo ?? false)) ...[
                    const SizedBox(height: 8),
                    SwitchListTile(
                      contentPadding: const EdgeInsets.symmetric(horizontal: 4),
                      dense: true,
                      title: const Text(
                        'Isolated git worktree',
                        style: TextStyle(fontSize: 13),
                      ),
                      subtitle: const Text(
                        'Run on a dedicated branch without touching main',
                        style: TextStyle(
                          fontSize: 11.5,
                          color: LiteCodeColors.mutedForeground,
                        ),
                      ),
                      value: useWorktree,
                      onChanged: (v) => setSheetState(() => useWorktree = v),
                    ),
                  ],
                  const SizedBox(height: 10),
                  TextField(
                    controller: titleCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Title (optional if prompt provided)',
                      hintText: 'Fix auth bug',
                    ),
                  ),
                  const SizedBox(height: 12),
                  TextField(
                    controller: promptCtrl,
                    minLines: 2,
                    maxLines: 4,
                    decoration: const InputDecoration(
                      labelText: 'Prompt',
                      hintText: 'Describe what the agent should work on...',
                    ),
                  ),
                  const SizedBox(height: 16),
                  FilledButton(
                    onPressed: creating
                        ? null
                        : () async {
                            final title = titleCtrl.text.trim();
                            final prompt = promptCtrl.text.trim();
                            if (title.isEmpty && prompt.isEmpty) {
                              ScaffoldMessenger.of(ctx).showSnackBar(
                                const SnackBar(
                                  content: Text('Enter a title or prompt.'),
                                ),
                              );
                              return;
                            }
                            setSheetState(() => creating = true);
                            try {
                              final cmd = selectedModel?.launchCmd ??
                                  'agy acp --stdio';
                              final sess = await widget.api.createSession(
                                workspaceId: selectedWs,
                                title: title,
                                repoSubpath: selectedSubpath,
                                agentCommand: cmd,
                                prompt: prompt,
                                modelId: selectedModel?.rawModelId,
                                permissionMode: selectedPermission,
                                useWorktree: selectedWs != kResearchWorkspaceId &&
                                    (wsObj?.isGitRepo ?? false) &&
                                    useWorktree,
                              );
                              if (ctx.mounted) Navigator.of(ctx).pop(sess);
                            } on ApiException catch (e) {
                              setSheetState(() => creating = false);
                              if (ctx.mounted) {
                                ScaffoldMessenger.of(ctx).showSnackBar(
                                  SnackBar(content: Text(e.toString())),
                                );
                              }
                            }
                          },
                    child: creating
                        ? const SizedBox(
                            height: 18,
                            width: 18,
                            child: CircularProgressIndicator(
                              strokeWidth: 2,
                              color: LiteCodeColors.primaryForeground,
                            ),
                          )
                        : const Text('Start Session'),
                  ),
                ],
              ),
            );
          },
        );
      },
    );

    titleCtrl.dispose();
    promptCtrl.dispose();

    if (created != null && mounted) {
      await _openSession(created);
    }
  }

  @override
  Widget build(BuildContext context) {
    final q = _query.trim().toLowerCase();
    final sessionById = {for (final s in _sessions) s.id: s};
    final childrenByParent = <String, List<Session>>{};
    for (final s in _sessions) {
      if (s.parentSessionId != null &&
          s.parentSessionId!.isNotEmpty &&
          sessionById.containsKey(s.parentSessionId)) {
        childrenByParent.putIfAbsent(s.parentSessionId!, () => []).add(s);
      }
    }

    bool matches(Session s) {
      if (q.isEmpty) return true;
      return s.title.toLowerCase().contains(q) ||
          s.branchName.toLowerCase().contains(q) ||
          (s.repoSubpath ?? '').toLowerCase().contains(q) ||
          (s.role ?? '').toLowerCase().contains(q);
    }

    bool subtreeMatches(Session s) {
      if (matches(s)) return true;
      final kids = childrenByParent[s.id];
      return kids != null && kids.any(subtreeMatches);
    }

    bool isTopLevel(Session s) =>
        s.parentSessionId == null ||
        s.parentSessionId!.isEmpty ||
        !sessionById.containsKey(s.parentSessionId);

    final needsApproval = _sessions.where((s) => s.needsApproval).toList();
    final researchThreads = _sessions
        .where((s) =>
            s.workspaceId == kResearchWorkspaceId &&
            isTopLevel(s) &&
            (subtreeMatches(s) || 'research'.contains(q)))
        .toList();

    return Scaffold(
      appBar: AppBar(
        titleSpacing: 16,
        title: Row(
          children: [
            const LiteCodeLogo(size: 28),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  const Text(
                    'LiteCode',
                    style: TextStyle(
                      fontSize: 16,
                      fontWeight: FontWeight.w600,
                      letterSpacing: -0.2,
                    ),
                  ),
                  Text(
                    _serverHost,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: const TextStyle(
                      fontFamily: 'monospace',
                      fontSize: 11,
                      color: LiteCodeColors.mutedForeground,
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
        actions: [
          IconButton(
            tooltip: 'Refresh',
            icon: const Icon(Icons.refresh_rounded, size: 20),
            onPressed: _refresh,
          ),
          IconButton(
            tooltip: 'Disconnect',
            icon: const Icon(Icons.logout_rounded, size: 20),
            onPressed: widget.onDisconnect,
          ),
        ],
        bottom: PreferredSize(
          preferredSize: const Size.fromHeight(1),
          child: Container(height: 1, color: LiteCodeColors.border),
        ),
      ),
      floatingActionButton: FloatingActionButton.extended(
        onPressed: () => _showNewSessionSheet(),
        icon: const Icon(Icons.add_rounded, size: 20),
        label: const Text(
          'New Session',
          style: TextStyle(fontWeight: FontWeight.w600, fontSize: 13.5),
        ),
      ),
      body: RefreshIndicator(
        color: LiteCodeColors.accentBlue,
        backgroundColor: LiteCodeColors.card,
        onRefresh: _refresh,
        child: _loading && _sessions.isEmpty && _workspaces.isEmpty
            ? const Center(child: CircularProgressIndicator())
            : _error != null && _sessions.isEmpty && _workspaces.isEmpty
                ? _buildErrorState()
                : ListView(
                    padding: const EdgeInsets.fromLTRB(14, 12, 14, 96),
                    children: [
                      // Search bar
                      TextField(
                        controller: _searchCtrl,
                        onChanged: (v) => setState(() => _query = v),
                        decoration: InputDecoration(
                          hintText: 'Search threads, folders, branches...',
                          prefixIcon: const Icon(Icons.search_rounded, size: 18),
                          suffixIcon: _query.isNotEmpty
                              ? IconButton(
                                  icon: const Icon(Icons.close_rounded, size: 17),
                                  onPressed: () {
                                    _searchCtrl.clear();
                                    setState(() => _query = '');
                                  },
                                )
                              : null,
                          isDense: true,
                          contentPadding: const EdgeInsets.symmetric(
                            horizontal: 12,
                            vertical: 10,
                          ),
                        ),
                      ),
                      const SizedBox(height: 10),

                      // Urgent approvals section
                      if (needsApproval.isNotEmpty) ...[
                        _SectionHeader(
                          'Needs Approval',
                          LiteCodeColors.warning,
                          needsApproval.length,
                        ),
                        ...needsApproval.map(
                          (s) => _buildSessionCard(s, childrenByParent),
                        ),
                        const SizedBox(height: 4),
                      ],

                      // Research group
                      if (q.isEmpty || researchThreads.isNotEmpty)
                        _buildResearchGroup(researchThreads, childrenByParent),

                      // Projects (Workspaces + Sub-folders)
                      Padding(
                        padding: const EdgeInsets.fromLTRB(4, 14, 4, 8),
                        child: Row(
                          children: [
                            const Text(
                              'PROJECTS',
                              style: TextStyle(
                                fontSize: 11,
                                fontWeight: FontWeight.w600,
                                letterSpacing: 0.8,
                                color: LiteCodeColors.mutedForeground,
                              ),
                            ),
                            const SizedBox(width: 6),
                            Text(
                              '${_workspaces.length}',
                              style: const TextStyle(
                                fontFamily: 'monospace',
                                fontSize: 11,
                                color: LiteCodeColors.mutedForeground,
                              ),
                            ),
                          ],
                        ),
                      ),

                      if (_workspaces.isEmpty && _sessions.isEmpty)
                        _buildEmptyState()
                      else
                        for (final ws in _workspaces)
                          _buildWorkspaceGroup(
                            ws,
                            q,
                            isTopLevel,
                            subtreeMatches,
                            childrenByParent,
                          ),
                    ],
                  ),
      ),
    );
  }

  Widget _buildResearchGroup(
    List<Session> threads,
    Map<String, List<Session>> childrenByParent,
  ) {
    final isOpen = !_collapsed.contains(kResearchWorkspaceId) || _query.isNotEmpty;
    return Container(
      margin: const EdgeInsets.only(top: 4),
      decoration: BoxDecoration(
        color: LiteCodeColors.sidebar,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: LiteCodeColors.border),
      ),
      child: Column(
        children: [
          InkWell(
            borderRadius: BorderRadius.circular(12),
            onTap: () => _toggleCollapse(kResearchWorkspaceId),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(10, 9, 6, 9),
              child: Row(
                children: [
                  Icon(
                    isOpen
                        ? Icons.keyboard_arrow_down_rounded
                        : Icons.keyboard_arrow_right_rounded,
                    size: 18,
                    color: LiteCodeColors.mutedForeground,
                  ),
                  const SizedBox(width: 4),
                  const Icon(
                    Icons.psychology_outlined,
                    size: 16,
                    color: LiteCodeColors.accentBlue,
                  ),
                  const SizedBox(width: 8),
                  const Expanded(
                    child: Text(
                      'Research',
                      style: TextStyle(
                        color: LiteCodeColors.foreground,
                        fontSize: 13.5,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                  if (threads.isNotEmpty)
                    Text(
                      '${threads.length}',
                      style: const TextStyle(
                        fontFamily: 'monospace',
                        fontSize: 11.5,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  IconButton(
                    visualDensity: VisualDensity.compact,
                    tooltip: 'New research thread',
                    icon: const Icon(Icons.add_rounded, size: 18),
                    onPressed: () => _showNewSessionSheet(
                      initialWorkspaceId: kResearchWorkspaceId,
                    ),
                  ),
                ],
              ),
            ),
          ),
          if (isOpen && threads.isNotEmpty)
            Padding(
              padding: const EdgeInsets.fromLTRB(10, 0, 10, 8),
              child: Column(
                children: [
                  for (final s in threads)
                    _buildSessionCard(s, childrenByParent),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildWorkspaceGroup(
    Workspace ws,
    String q,
    bool Function(Session) isTopLevel,
    bool Function(Session) subtreeMatches,
    Map<String, List<Session>> childrenByParent,
  ) {
    final wsThreads = _sessions
        .where((s) =>
            s.workspaceId == ws.id &&
            isTopLevel(s) &&
            (subtreeMatches(s) || ws.name.toLowerCase().contains(q)))
        .toList();

    final matchingSubs = q.isEmpty
        ? ws.subRepos
        : ws.subRepos
            .where((sub) =>
                sub.toLowerCase().contains(q) ||
                ws.name.toLowerCase().contains(q) ||
                wsThreads.any((s) => s.repoSubpath == sub))
            .toList();

    if (q.isNotEmpty &&
        wsThreads.isEmpty &&
        matchingSubs.isEmpty &&
        !ws.name.toLowerCase().contains(q)) {
      return const SizedBox.shrink();
    }

    final isOpen = !_collapsed.contains(ws.id) || q.isNotEmpty;
    final rootThreads = ws.subRepos.isEmpty
        ? wsThreads
        : wsThreads
            .where((s) =>
                s.repoSubpath == null ||
                s.repoSubpath!.isEmpty ||
                !ws.subRepos.contains(s.repoSubpath))
            .toList();

    return Container(
      margin: const EdgeInsets.only(bottom: 10),
      decoration: BoxDecoration(
        color: LiteCodeColors.sidebar,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: LiteCodeColors.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          InkWell(
            borderRadius: BorderRadius.circular(12),
            onTap: () => _toggleCollapse(ws.id),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(10, 9, 6, 9),
              child: Row(
                children: [
                  Icon(
                    isOpen
                        ? Icons.keyboard_arrow_down_rounded
                        : Icons.keyboard_arrow_right_rounded,
                    size: 18,
                    color: LiteCodeColors.mutedForeground,
                  ),
                  const SizedBox(width: 4),
                  Icon(
                    isOpen ? Icons.folder_open_rounded : Icons.folder_rounded,
                    size: 16,
                    color: LiteCodeColors.mutedForeground,
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      ws.name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        color: LiteCodeColors.foreground,
                        fontSize: 13.5,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                  if (wsThreads.isNotEmpty)
                    Text(
                      '${wsThreads.length}',
                      style: const TextStyle(
                        fontFamily: 'monospace',
                        fontSize: 11.5,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  IconButton(
                    visualDensity: VisualDensity.compact,
                    tooltip: 'New session in ${ws.name}',
                    icon: const Icon(Icons.add_rounded, size: 18),
                    onPressed: () =>
                        _showNewSessionSheet(initialWorkspaceId: ws.id),
                  ),
                ],
              ),
            ),
          ),
          if (isOpen)
            Padding(
              padding: const EdgeInsets.fromLTRB(10, 0, 10, 10),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final s in rootThreads)
                    _buildSessionCard(s, childrenByParent),

                  // Sub-folders (sub_repos)
                  for (final sub in matchingSubs)
                    _buildSubRepoGroup(
                      ws,
                      sub,
                      wsThreads.where((s) => s.repoSubpath == sub).toList(),
                      q,
                      childrenByParent,
                    ),

                  if (rootThreads.isEmpty && matchingSubs.isEmpty)
                    const Padding(
                      padding: EdgeInsets.symmetric(horizontal: 8, vertical: 6),
                      child: Text(
                        'No sessions in this workspace yet.',
                        style: TextStyle(
                          color: LiteCodeColors.mutedForeground,
                          fontSize: 12,
                        ),
                      ),
                    ),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildSubRepoGroup(
    Workspace ws,
    String sub,
    List<Session> subThreads,
    String q,
    Map<String, List<Session>> childrenByParent,
  ) {
    final subKey = '${ws.id}::$sub';
    final isOpen = !_collapsed.contains(subKey) || q.isNotEmpty;

    return Container(
      margin: const EdgeInsets.only(top: 6),
      decoration: BoxDecoration(
        color: LiteCodeColors.background.withValues(alpha: 0.45),
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: LiteCodeColors.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          InkWell(
            borderRadius: BorderRadius.circular(10),
            onTap: () => _toggleCollapse(subKey),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(8, 7, 4, 7),
              child: Row(
                children: [
                  Icon(
                    isOpen
                        ? Icons.keyboard_arrow_down_rounded
                        : Icons.keyboard_arrow_right_rounded,
                    size: 16,
                    color: LiteCodeColors.mutedForeground,
                  ),
                  const SizedBox(width: 4),
                  Icon(
                    isOpen
                        ? Icons.folder_open_outlined
                        : Icons.folder_outlined,
                    size: 14,
                    color: LiteCodeColors.accentBlue,
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      sub,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        color: LiteCodeColors.foreground,
                        fontSize: 12.5,
                        fontWeight: FontWeight.w500,
                      ),
                    ),
                  ),
                  if (subThreads.isNotEmpty)
                    Text(
                      '${subThreads.length}',
                      style: const TextStyle(
                        fontFamily: 'monospace',
                        fontSize: 11,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  IconButton(
                    visualDensity: VisualDensity.compact,
                    iconSize: 16,
                    tooltip: 'New session in ${ws.name}/$sub',
                    icon: const Icon(Icons.add_rounded, size: 16),
                    onPressed: () => _showNewSessionSheet(
                      initialWorkspaceId: ws.id,
                      initialRepoSubpath: sub,
                    ),
                  ),
                ],
              ),
            ),
          ),
          if (isOpen && subThreads.isNotEmpty)
            Padding(
              padding: const EdgeInsets.fromLTRB(8, 0, 8, 6),
              child: Column(
                children: [
                  for (final s in subThreads)
                    _buildSessionCard(s, childrenByParent),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildSessionCard(
    Session s,
    Map<String, List<Session>> childrenByParent, {
    int depth = 0,
  }) {
    final badgeColor = s.needsApproval
        ? LiteCodeColors.warning
        : s.isActive
            ? LiteCodeColors.success
            : LiteCodeColors.mutedForeground;
    final badgeText = s.needsApproval
        ? 'Approval'
        : s.isActive
            ? 'Running'
            : s.status;
    final kids = childrenByParent[s.id] ?? const <Session>[];

    return Column(
      children: [
        Padding(
          padding: EdgeInsets.only(left: depth * 16.0, bottom: 6),
          child: Material(
            color: LiteCodeColors.card,
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(10),
              side: BorderSide(
                color: s.needsApproval
                    ? LiteCodeColors.warning.withValues(alpha: 0.4)
                    : LiteCodeColors.border,
              ),
            ),
            child: InkWell(
              borderRadius: BorderRadius.circular(10),
              onTap: () => _openSession(s),
              onLongPress: () => _showSessionActions(s),
              child: Padding(
                padding: const EdgeInsets.fromLTRB(12, 10, 6, 10),
                child: Row(
                  children: [
                    Container(
                      width: 7,
                      height: 7,
                      decoration: BoxDecoration(
                        color: badgeColor,
                        shape: BoxShape.circle,
                      ),
                    ),
                    const SizedBox(width: 10),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            s.title,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(
                              color: LiteCodeColors.foreground,
                              fontSize: 13.5,
                              fontWeight: FontWeight.w600,
                            ),
                          ),
                          const SizedBox(height: 3),
                          Row(
                            children: [
                              if ((s.modelId ?? '').isNotEmpty) ...[
                                Flexible(
                                  child: Text(
                                    s.modelId!,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: const TextStyle(
                                      color: LiteCodeColors.mutedForeground,
                                      fontSize: 11,
                                    ),
                                  ),
                                ),
                                if (s.branchName.isNotEmpty)
                                  const Text(
                                    ' · ',
                                    style: TextStyle(
                                      color: LiteCodeColors.mutedForeground,
                                      fontSize: 11,
                                    ),
                                  ),
                              ],
                              if (s.branchName.isNotEmpty)
                                Flexible(
                                  child: Text(
                                    s.branchName,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: const TextStyle(
                                      fontFamily: 'monospace',
                                      color: LiteCodeColors.accentBlue,
                                      fontSize: 11,
                                    ),
                                  ),
                                ),
                            ],
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(width: 6),
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 7,
                        vertical: 2.5,
                      ),
                      decoration: BoxDecoration(
                        color: badgeColor.withValues(alpha: 0.12),
                        borderRadius: BorderRadius.circular(999),
                        border: Border.all(
                          color: badgeColor.withValues(alpha: 0.28),
                        ),
                      ),
                      child: Text(
                        badgeText,
                        style: TextStyle(
                          color: badgeColor,
                          fontSize: 10.5,
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                    ),
                    IconButton(
                      visualDensity: VisualDensity.compact,
                      iconSize: 18,
                      icon: const Icon(
                        Icons.more_vert_rounded,
                        color: LiteCodeColors.mutedForeground,
                      ),
                      onPressed: () => _showSessionActions(s),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
        for (final child in kids)
          _buildSessionCard(child, childrenByParent, depth: depth + 1),
      ],
    );
  }

  Widget _buildErrorState() {
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        const SizedBox(height: 72),
        Center(
          child: Container(
            padding: const EdgeInsets.all(14),
            decoration: BoxDecoration(
              color: LiteCodeColors.destructive.withValues(alpha: 0.12),
              shape: BoxShape.circle,
              border: Border.all(
                color: LiteCodeColors.destructive.withValues(alpha: 0.3),
              ),
            ),
            child: const Icon(
              Icons.cloud_off_rounded,
              size: 28,
              color: LiteCodeColors.destructive,
            ),
          ),
        ),
        const SizedBox(height: 16),
        Text(
          _error!,
          textAlign: TextAlign.center,
          style: const TextStyle(
            color: LiteCodeColors.mutedForeground,
            fontSize: 13,
          ),
        ),
        const SizedBox(height: 18),
        Center(
          child: FilledButton(
            onPressed: _refresh,
            child: const Text('Retry'),
          ),
        ),
      ],
    );
  }

  Widget _buildEmptyState() {
    return const Padding(
      padding: EdgeInsets.symmetric(vertical: 48, horizontal: 20),
      child: Column(
        children: [
          LiteCodeLogo(size: 48),
          SizedBox(height: 14),
          Text(
            'No workspaces or sessions yet',
            textAlign: TextAlign.center,
            style: TextStyle(
              color: LiteCodeColors.foreground,
              fontSize: 15.5,
              fontWeight: FontWeight.w600,
            ),
          ),
          SizedBox(height: 6),
          Text(
            'Tap "New Session" to start a research thread or add a project on desktop.',
            textAlign: TextAlign.center,
            style: TextStyle(
              color: LiteCodeColors.mutedForeground,
              fontSize: 13,
            ),
          ),
        ],
      ),
    );
  }
}

class _SectionHeader extends StatelessWidget {
  final String title;
  final Color color;
  final int count;

  const _SectionHeader(this.title, this.color, this.count);

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(4, 10, 4, 8),
      child: Row(
        children: [
          Container(
            width: 7,
            height: 7,
            decoration: BoxDecoration(color: color, shape: BoxShape.circle),
          ),
          const SizedBox(width: 8),
          Text(
            title.toUpperCase(),
            style: const TextStyle(
              fontSize: 11,
              fontWeight: FontWeight.w600,
              letterSpacing: 0.8,
              color: LiteCodeColors.mutedForeground,
            ),
          ),
          const SizedBox(width: 6),
          Text(
            '$count',
            style: const TextStyle(
              fontFamily: 'monospace',
              fontSize: 11,
              color: LiteCodeColors.mutedForeground,
            ),
          ),
        ],
      ),
    );
  }
}
