import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../api_client.dart';
import '../device_file_picker.dart';
import '../models.dart';
import '../theme.dart';
import '../widgets/activity_group.dart';
import '../widgets/composer_assist.dart';
import '../widgets/markdown_text.dart';
import '../widgets/pickers.dart';
import 'diff_screen.dart';

class _ChatItem {
  final String kind; // 'user', 'assistant', 'thought', 'tool', 'error', 'permission', 'handoff'
  final String? id;
  String text;
  String? title;
  String? status;
  final dynamic rawId;
  final List<ACPPermissionOption> options;
  bool resolved = false;
  bool expanded = false;

  _ChatItem({
    required this.kind,
    this.id,
    required this.text,
    this.title,
    this.status,
    this.rawId,
    this.options = const [],
  });
}

class SessionScreen extends StatefulWidget {
  final LiteCodeApi api;
  final Session session;

  const SessionScreen({
    super.key,
    required this.api,
    required this.session,
  });

  @override
  State<SessionScreen> createState() => _SessionScreenState();
}

class _SessionScreenState extends State<SessionScreen>
    with WidgetsBindingObserver {
  final List<_ChatItem> _items = [];
  final _promptCtrl = TextEditingController();
  final _scrollCtrl = ScrollController();

  late Session _session;
  WebSocket? _ws;
  StreamSubscription? _wsSub;
  bool _loading = true;
  bool _connected = false;
  bool _working = false;
  bool _busy = false;
  String? _statusText;

  // Live model / mode / permission state
  List<PickerModel> _catalogModels = const [];
  List<ACPOption> _liveModels = const [];
  List<ACPOption> _liveModes = const [];
  List<Skill> _skills = const [];
  String? _currentModelId;
  String? _currentModeId;
  String _permissionMode = 'approval-required';

  // Composer autocomplete (@file / @model / @skill / slash commands)
  ComposerTrigger? _activeTrigger;
  int? _dismissedTriggerStart;
  List<FileEntry> _fileSuggestions = const [];
  bool _searchingFiles = false;
  Timer? _fileSearchTimer;
  int _fileSearchSeq = 0;
  String? _lastFileQuery;

  // Ephemeral /btw sidechat
  bool _btwOpen = false;
  bool _btwLoading = false;
  final List<BtwTurn> _btwMessages = [];
  StreamSubscription<BtwStreamEvent>? _btwSub;
  int _btwSeq = 0;

  // Phone attachments (uploaded images + inline text/code files)
  final List<ComposerAttachment> _attachments = [];
  int _uploadingAttachments = 0;

  @override
  void initState() {
    super.initState();
    _session = widget.session;
    _currentModelId = _session.modelId;
    _working = _session.isWorking;
    _promptCtrl.addListener(_onPromptChanged);
    WidgetsBinding.instance.addObserver(this);
    _loadAndConnect();
    _loadModelCatalog();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed && !_connected) {
      _loadAndConnect();
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _promptCtrl.removeListener(_onPromptChanged);
    _fileSearchTimer?.cancel();
    _btwSub?.cancel();
    _wsSub?.cancel();
    _ws?.close();
    _promptCtrl.dispose();
    _scrollCtrl.dispose();
    for (final a in _attachments) {
      _deleteTempFile(a.localPath);
    }
    super.dispose();
  }

  void _deleteTempFile(String? path) {
    if (path == null || path.isEmpty) return;
    try {
      final f = File(path);
      if (f.existsSync()) f.deleteSync();
    } catch (_) {}
  }

  String _formatBytes(int bytes) {
    if (bytes < 1024) return '$bytes B';
    if (bytes < 1024 * 1024) return '${(bytes / 1024).toStringAsFixed(1)} KB';
    return '${(bytes / (1024 * 1024)).toStringAsFixed(1)} MB';
  }

  Future<void> _showAttachSheet() async {
    if (_busy) return;
    final mime = await showModalBottomSheet<String>(
      context: context,
      builder: (ctx) => SafeArea(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const SizedBox(height: 8),
            Container(
              width: 36,
              height: 4,
              decoration: BoxDecoration(
                color: LiteCodeColors.border,
                borderRadius: BorderRadius.circular(2),
              ),
            ),
            const SizedBox(height: 10),
            ListTile(
              leading: const Icon(
                Icons.photo_library_rounded,
                color: LiteCodeColors.accentBlue,
              ),
              title: const Text('Photo or Image'),
              subtitle: const Text(
                'PNG, JPG, GIF, WebP (up to 10 MB)',
                style: TextStyle(
                  color: LiteCodeColors.mutedForeground,
                  fontSize: 12,
                ),
              ),
              onTap: () => Navigator.pop(ctx, 'image/*'),
            ),
            ListTile(
              leading: const Icon(
                Icons.insert_drive_file_rounded,
                color: LiteCodeColors.warning,
              ),
              title: const Text('File from Phone'),
              subtitle: const Text(
                'Images or text/code files (TXT, JSON, MD, logs ≤ 200 KB)',
                style: TextStyle(
                  color: LiteCodeColors.mutedForeground,
                  fontSize: 12,
                ),
              ),
              onTap: () => Navigator.pop(ctx, '*/*'),
            ),
            const SizedBox(height: 8),
          ],
        ),
      ),
    );
    if (mime == null || !mounted) return;
    await _pickAndAttach(mime);
  }

  Future<void> _pickAndAttach(String mimeType) async {
    List<PickedDeviceFile> picked;
    try {
      picked = await DeviceFilePicker.pickFiles(mimeType: mimeType);
    } on MissingPluginException {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('File picker is only available on Android.'),
          ),
        );
      }
      return;
    } on PlatformException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text(e.message ?? 'Failed to open file picker')),
        );
      }
      return;
    }
    if (picked.isEmpty || !mounted) return;

    const maxInlineTextBytes = 200 * 1024;
    final errors = <String>[];

    for (final item in picked) {
      if (item.tooLarge) {
        errors.add('"${item.name}" exceeds the 10 MB limit.');
        continue;
      }
      if (item.path.isEmpty) continue;

      if (item.isSupportedImage) {
        setState(() => _uploadingAttachments++);
        try {
          final uploaded = await widget.api.uploadAttachment(
            File(item.path),
            filename: item.name,
          );
          if (!mounted) {
            _deleteTempFile(item.path);
            return;
          }
          setState(() {
            _attachments.add(
              ComposerAttachment.image(uploaded, localPath: item.path),
            );
          });
        } on ApiException catch (e) {
          _deleteTempFile(item.path);
          errors.add('"${item.name}": ${e.message}');
        } catch (e) {
          _deleteTempFile(item.path);
          errors.add('"${item.name}": $e');
        } finally {
          if (mounted) {
            setState(() {
              _uploadingAttachments =
                  (_uploadingAttachments - 1).clamp(0, 999);
            });
          }
        }
      } else {
        // Inline UTF-8 text/code files directly in the prompt.
        try {
          final file = File(item.path);
          final bytes = await file.readAsBytes();
          _deleteTempFile(item.path);
          if (bytes.length > maxInlineTextBytes) {
            errors.add(
              '"${item.name}" is too large for text attachment (max 200 KB).',
            );
            continue;
          }
          if (bytes.contains(0)) {
            errors.add(
              '"${item.name}" is binary. Only PNG/JPG/GIF/WebP images and text/code files are supported.',
            );
            continue;
          }
          final content = utf8.decode(bytes);
          if (!mounted) return;
          setState(() {
            _attachments.add(
              ComposerAttachment.textFile(
                name: item.name,
                content: content,
                size: bytes.length,
                mimeType: item.mimeType,
              ),
            );
          });
        } on FormatException {
          _deleteTempFile(item.path);
          errors.add(
            '"${item.name}" is not a supported image or UTF-8 text file.',
          );
        } catch (e) {
          _deleteTempFile(item.path);
          errors.add('"${item.name}": $e');
        }
      }
    }

    if (errors.isNotEmpty && mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(errors.join('\n'))),
      );
    }
  }

  void _removeAttachment(ComposerAttachment att) {
    setState(() => _attachments.removeWhere((a) => a.id == att.id));
    _deleteTempFile(att.localPath);
  }

  Future<void> _loadModelCatalog() async {
    try {
      final res = await Future.wait([
        widget.api.getACPModels().catchError((_) => const ACPModelsCatalog()),
        widget.api.listProviders().catchError((_) => const <ProviderInfo>[]),
        widget.api
            .listSkills(sessionId: _session.id)
            .catchError((_) => const <Skill>[]),
      ]);
      if (!mounted) return;
      final catalog = res[0] as ACPModelsCatalog;
      final providers = res[1] as List<ProviderInfo>;
      final skills = res[2] as List<Skill>;
      setState(() {
        _catalogModels = buildLaunchModels(catalog, providers);
        _skills = skills;
        if (_liveModes.isEmpty && catalog.modes.isNotEmpty) {
          _liveModes = catalog.modes;
        }
      });
    } catch (_) {}
  }

  void _onPromptChanged() {
    final text = _promptCtrl.text;
    final sel = _promptCtrl.selection;
    final cursor = sel.isValid ? sel.baseOffset : text.length;
    final detected = detectComposerTrigger(text, cursor);

    if (detected == null) {
      if (_activeTrigger != null || _dismissedTriggerStart != null) {
        _fileSearchTimer?.cancel();
        _lastFileQuery = null;
        setState(() {
          _activeTrigger = null;
          _dismissedTriggerStart = null;
          _fileSuggestions = const [];
          _searchingFiles = false;
        });
      }
      return;
    }

    if (_dismissedTriggerStart != null &&
        _dismissedTriggerStart == detected.start) {
      return;
    }
    if (_dismissedTriggerStart != null &&
        _dismissedTriggerStart != detected.start) {
      _dismissedTriggerStart = null;
    }

    final prev = _activeTrigger;
    final changed = prev == null ||
        prev.kind != detected.kind ||
        prev.query != detected.query ||
        prev.start != detected.start ||
        prev.end != detected.end;
    if (changed) {
      setState(() => _activeTrigger = detected);
    }

    if (detected.kind == ComposerTriggerKind.at) {
      if (_lastFileQuery != detected.query) {
        _lastFileQuery = detected.query;
        _scheduleFileSearch(detected.query);
      }
    } else if (_fileSuggestions.isNotEmpty || _searchingFiles) {
      _fileSearchTimer?.cancel();
      _lastFileQuery = null;
      setState(() {
        _fileSuggestions = const [];
        _searchingFiles = false;
      });
    }
  }

  void _scheduleFileSearch(String query) {
    _fileSearchTimer?.cancel();
    final seq = ++_fileSearchSeq;
    setState(() => _searchingFiles = true);
    _fileSearchTimer = Timer(const Duration(milliseconds: 120), () async {
      try {
        final entries = await widget.api.searchSessionFiles(_session.id, query);
        if (!mounted || seq != _fileSearchSeq) return;
        setState(() {
          _fileSuggestions = entries;
          _searchingFiles = false;
        });
      } catch (_) {
        if (!mounted || seq != _fileSearchSeq) return;
        setState(() {
          _fileSuggestions = const [];
          _searchingFiles = false;
        });
      }
    });
  }

  void _applySuggestion(ComposerSuggestion item) {
    final trigger = _activeTrigger;
    if (trigger == null) return;
    final text = _promptCtrl.text;
    final start = trigger.start.clamp(0, text.length);
    final end = trigger.end.clamp(start, text.length);
    final nextText =
        '${text.substring(0, start)}${item.insert}${text.substring(end)}';
    final nextCursor = start + item.insert.length;
    _fileSearchTimer?.cancel();
    _lastFileQuery = null;
    setState(() {
      _activeTrigger = null;
      _dismissedTriggerStart = null;
      _fileSuggestions = const [];
      _searchingFiles = false;
    });
    _promptCtrl.value = TextEditingValue(
      text: nextText,
      selection: TextSelection.collapsed(offset: nextCursor),
    );
  }

  void _insertTriggerChar(String symbol) {
    final text = _promptCtrl.text;
    final sel = _promptCtrl.selection;
    final cursor = sel.isValid ? sel.baseOffset.clamp(0, text.length) : text.length;
    final needsSpace = cursor > 0 && !RegExp(r'\s').hasMatch(text[cursor - 1]);
    final insertion = needsSpace ? ' $symbol' : symbol;
    final nextText =
        '${text.substring(0, cursor)}$insertion${text.substring(cursor)}';
    final nextCursor = cursor + insertion.length;
    _dismissedTriggerStart = null;
    _promptCtrl.value = TextEditingValue(
      text: nextText,
      selection: TextSelection.collapsed(offset: nextCursor),
    );
  }

  void _askBtw(String question) {
    final q = question.trim();
    setState(() => _btwOpen = true);
    if (q.isEmpty) return;

    _btwSub?.cancel();
    final history = _btwMessages
        .where((m) => !m.error && m.text.trim().isNotEmpty)
        .map((m) => BtwMessage(role: m.role, text: m.text))
        .toList();

    final userTurn = BtwTurn(
      id: 'btw-u-${++_btwSeq}',
      role: 'user',
      text: q,
    );
    final assistantTurn = BtwTurn(
      id: 'btw-a-${++_btwSeq}',
      role: 'assistant',
      text: '',
      streaming: true,
    );
    setState(() {
      _btwMessages.add(userTurn);
      _btwMessages.add(assistantTurn);
      _btwLoading = true;
    });

    _btwSub = widget.api
        .streamBtw(
      _session.id,
      question: q,
      history: history,
      modelId: _currentModelId ?? _session.modelId,
    )
        .listen(
      (ev) {
        if (!mounted) return;
        setState(() {
          if (ev.error != null && ev.error!.isNotEmpty) {
            assistantTurn.text = ev.error!;
            assistantTurn.error = true;
            assistantTurn.streaming = false;
            _btwLoading = false;
            return;
          }
          if (ev.chunk != null && ev.chunk!.isNotEmpty) {
            assistantTurn.text += ev.chunk!;
          }
          if (ev.done) {
            if (ev.answer != null &&
                ev.answer!.isNotEmpty &&
                assistantTurn.text.isEmpty) {
              assistantTurn.text = ev.answer!;
            }
            assistantTurn.streaming = false;
            _btwLoading = false;
          }
        });
      },
      onError: (Object err) {
        if (!mounted) return;
        setState(() {
          assistantTurn.text = err.toString();
          assistantTurn.error = true;
          assistantTurn.streaming = false;
          _btwLoading = false;
        });
      },
      onDone: () {
        if (!mounted) return;
        setState(() {
          assistantTurn.streaming = false;
          _btwLoading = false;
        });
      },
    );
  }

  void _stopBtw() {
    _btwSub?.cancel();
    _btwSub = null;
    setState(() {
      _btwLoading = false;
      for (final m in _btwMessages) {
        if (m.streaming) m.streaming = false;
      }
    });
  }

  Future<void> _loadAndConnect() async {
    setState(() => _loading = true);
    final connected = await _connectSocket();
    if (!connected) {
      // Session is idle/stopped (WS returned 404): load persisted history via REST.
      try {
        final events = await widget.api.getSessionEvents(_session.id);
        if (!mounted) return;
        setState(() {
          _items.clear();
          for (final ev in events) {
            _applyEvent(ev);
          }
          _loading = false;
        });
        _scrollToBottom();
      } catch (_) {
        if (mounted) setState(() => _loading = false);
      }
    }
  }

  Future<bool> _connectSocket() async {
    await _wsSub?.cancel();
    await _ws?.close();
    _ws = null;

    try {
      final ws = await widget.api.connectStream(_session.id);
      if (!mounted) {
        await ws.close();
        return false;
      }
      _ws = ws;
      setState(() {
        _connected = true;
        _items.clear();
      });
      _wsSub = ws.listen(
        (raw) {
          if (raw is! String || !mounted) return;
          try {
            final decoded = jsonDecode(raw);
            if (decoded is Map<String, dynamic>) {
              final ev = ACPEvent.fromJson(decoded);
              setState(() {
                _applyEvent(ev);
                if (ev.type == 'snapshot_done') {
                  _loading = false;
                }
              });
              _scrollToBottom();
            }
          } catch (_) {
            setState(() {
              _loading = false;
              _appendOrCreate('assistant', raw);
            });
            _scrollToBottom();
          }
        },
        onDone: () {
          if (mounted) {
            setState(() {
              _connected = false;
              _working = false;
              _loading = false;
            });
          }
        },
        onError: (_) {
          if (mounted) {
            setState(() {
              _connected = false;
              _working = false;
              _loading = false;
            });
          }
        },
      );
      // Safety fallback in case stream has no snapshot_done (e.g., plain PTY)
      Future<void>.delayed(const Duration(milliseconds: 500), () {
        if (mounted && _loading) setState(() => _loading = false);
      });
      return true;
    } catch (_) {
      if (mounted) setState(() => _connected = false);
      return false;
    }
  }

  void _applyEvent(ACPEvent ev) {
    switch (ev.type) {
      case 'meta':
        if (ev.models.isNotEmpty) _liveModels = ev.models;
        if (ev.currentModel != null && ev.currentModel!.isNotEmpty) {
          _currentModelId = ev.currentModel;
        }
        if (ev.modes.isNotEmpty) _liveModes = ev.modes;
        if (ev.currentMode != null && ev.currentMode!.isNotEmpty) {
          _currentModeId = ev.currentMode;
        }
        if (ev.currentPermissionMode != null &&
            ev.currentPermissionMode!.isNotEmpty) {
          _permissionMode = ev.currentPermissionMode!;
        }
        break;
      case 'user':
        if ((ev.text ?? '').isNotEmpty) {
          _items.add(_ChatItem(kind: 'user', text: ev.text!));
          _working = true;
        }
        break;
      case 'thought_chunk':
        if ((ev.text ?? '').isNotEmpty) {
          _appendOrCreate('thought', ev.text!);
          _working = true;
        }
        break;
      case 'assistant_chunk':
        if ((ev.text ?? '').isNotEmpty) {
          _appendOrCreate('assistant', ev.text!);
          _working = true;
        }
        break;
      case 'tool_call':
        final label = ev.title ?? ev.text ?? 'Tool call';
        if (ev.id != null && ev.id!.isNotEmpty) {
          final idx = _items.lastIndexWhere(
            (it) => it.kind == 'tool' && it.id == ev.id,
          );
          if (idx >= 0) {
            _items[idx].title = label;
            if (ev.status != null) _items[idx].status = ev.status;
            if (ev.text != null && ev.text!.isNotEmpty) {
              _items[idx].text = ev.text!;
            }
            break;
          }
        }
        _items.add(_ChatItem(
          kind: 'tool',
          id: ev.id,
          title: label,
          text: ev.text ?? '',
          status: ev.status ?? 'running',
        ));
        _working = true;
        break;
      case 'permission_request':
        // Avoid duplicate cards for the same rawId
        final dupIdx = ev.rawId != null
            ? _items.indexWhere(
                (it) => it.kind == 'permission' && it.rawId == ev.rawId,
              )
            : -1;
        if (dupIdx >= 0) break;
        final isAutoApproved = ev.status == 'auto_approved';
        final isResolved = isAutoApproved || ev.status == 'resolved';
        final resolvedStatus = isAutoApproved
            ? '${(ev.text ?? '').isNotEmpty ? ev.text : 'Allowed'} (auto)'
            : isResolved
                ? ((ev.text ?? '').isNotEmpty ? ev.text : 'Resolved')
                : null;
        final permItem = _ChatItem(
          kind: 'permission',
          title: ev.title ?? 'Permission Requested',
          text: ev.text ?? 'Approve this action?',
          status: resolvedStatus,
          rawId: ev.rawId,
          options: ev.options,
        )..resolved = isResolved;
        _items.add(permItem);
        break;
      case 'handoff':
        final from = ev.fromLabel ?? 'Previous';
        final to = ev.toLabel ?? 'New model';
        _items.add(_ChatItem(kind: 'handoff', text: '$from → $to'));
        break;
      case 'status':
        _statusText = ev.text ?? ev.status;
        if (ev.status == 'running' || ev.status == 'thinking') {
          _working = true;
        } else if (ev.status == 'idle' || ev.status == 'completed') {
          _working = false;
        }
        break;
      case 'turn_done':
        _statusText = null;
        _working = false;
        break;
      case 'error':
        if ((ev.text ?? '').isNotEmpty) {
          _items.add(_ChatItem(kind: 'error', text: ev.text!));
        }
        _working = false;
        break;
      default:
        break;
    }
  }

  void _appendOrCreate(String kind, String chunk) {
    if (_items.isNotEmpty && _items.last.kind == kind) {
      _items.last.text += chunk;
    } else {
      _items.add(_ChatItem(kind: kind, text: chunk));
    }
  }

  void _scrollToBottom() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (_scrollCtrl.hasClients) {
        _scrollCtrl.animateTo(
          _scrollCtrl.position.maxScrollExtent,
          duration: const Duration(milliseconds: 180),
          curve: Curves.easeOut,
        );
      }
    });
  }

  List<PickerModel> get _allAvailableModels {
    if (_catalogModels.isNotEmpty) return _catalogModels;
    final providerId = detectProviderIdFromCommand(_session.agentCommand);
    return _liveModels
        .map((m) => PickerModel(
              id: m.id,
              rawModelId: m.id,
              name: m.name,
              providerId: providerId,
              group: providerId.toUpperCase(),
              launchCmd: _session.agentCommand,
              description: m.description,
            ))
        .toList();
  }

  String get _displayModelLabel {
    final target = _currentModelId ?? _session.modelId;
    if (target != null && target.isNotEmpty) {
      for (final m in _allAvailableModels) {
        if (m.id == target || m.rawModelId == target) {
          return m.shortLabel;
        }
      }
      return target.replaceFirst(RegExp(r'^Gemini\s+', caseSensitive: false), '');
    }
    return 'Model';
  }

  Future<void> _pickModel() async {
    final models = _allAvailableModels;
    if (models.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('No models available from server yet.')),
      );
      return;
    }

    final picked = await showModelPickerSheet(
      context,
      models: models,
      selectedModelId: _currentModelId ?? _session.modelId,
    );
    if (picked == null || !mounted) return;
    await _switchToModel(picked);
  }

  Future<void> _switchToModel(PickerModel picked) async {
    final currentProvider = detectProviderIdFromCommand(_session.agentCommand);
    final sameProvider = picked.providerId == currentProvider;

    setState(() => _busy = true);
    try {
      if (sameProvider) {
        final modelId =
            picked.rawModelId.isNotEmpty ? picked.rawModelId : picked.id;
        if (_connected && _ws != null) {
          _ws!.add(jsonEncode({'type': 'set_model', 'model_id': modelId}));
        } else {
          final updated =
              await widget.api.updateSessionModel(_session.id, modelId);
          _session = updated;
        }
        setState(() => _currentModelId = modelId);
      } else {
        // Cross-provider handoff via resume endpoint
        final updated = await widget.api.resumeSession(
          _session.id,
          agentCommand: picked.launchCmd,
          modelId: picked.rawModelId,
          permissionMode: _permissionMode,
        );
        _session = updated;
        setState(() => _currentModelId = picked.rawModelId);
        await _connectSocket();
      }
    } on ApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _pickMode() async {
    if (_liveModes.isEmpty) return;
    final picked = await showModalBottomSheet<String>(
      context: context,
      builder: (ctx) => SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 20),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              const Text(
                'Agent Mode',
                style: TextStyle(
                  color: LiteCodeColors.foreground,
                  fontSize: 16,
                  fontWeight: FontWeight.w600,
                ),
              ),
              const SizedBox(height: 10),
              for (final m in _liveModes)
                ListTile(
                  title: Text(m.name),
                  subtitle: (m.description ?? '').isNotEmpty
                      ? Text(
                          m.description!,
                          style: const TextStyle(
                            color: LiteCodeColors.mutedForeground,
                            fontSize: 12,
                          ),
                        )
                      : null,
                  trailing: m.id == _currentModeId
                      ? const Icon(
                          Icons.check_rounded,
                          color: LiteCodeColors.accentBlue,
                        )
                      : null,
                  onTap: () => Navigator.pop(ctx, m.id),
                ),
            ],
          ),
        ),
      ),
    );
    if (picked == null || !mounted) return;
    setState(() => _currentModeId = picked);
    if (_connected && _ws != null) {
      _ws!.add(jsonEncode({'type': 'set_mode', 'mode_id': picked}));
    }
  }

  Future<void> _pickPermissionMode() async {
    final picked = await showPermissionModeSheet(
      context,
      currentMode: _permissionMode,
    );
    if (picked == null || !mounted) return;
    setState(() => _permissionMode = picked);
    if (_connected && _ws != null) {
      _ws!.add(jsonEncode({
        'type': 'set_permission_mode',
        'permission_mode': picked,
      }));
    }
  }

  Future<void> _resume() async {
    setState(() => _busy = true);
    try {
      final updated = await widget.api.resumeSession(
        _session.id,
        modelId: _currentModelId,
        modeId: _currentModeId,
        permissionMode: _permissionMode,
      );
      _session = updated;
      await _connectSocket();
    } on ApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _cancelTurn() async {
    if (_ws != null && _connected) {
      _ws!.add(jsonEncode({'type': 'cancel'}));
      setState(() => _working = false);
    }
  }

  Future<void> _stop() async {
    setState(() => _busy = true);
    try {
      if (_ws != null && _connected) {
        _ws!.add(jsonEncode({'type': 'cancel'}));
      }
      await widget.api.stopSession(_session.id);
      if (mounted) setState(() => _working = false);
    } on ApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _sendPrompt() async {
    final text = _promptCtrl.text.trim();
    if ((text.isEmpty && _attachments.isEmpty) ||
        _busy ||
        _uploadingAttachments > 0) {
      return;
    }

    // 1. Intercept ephemeral `/btw [question]` sidechat command
    if (_attachments.isEmpty) {
      final btwMatch =
          RegExp(r'^\/btw(?:\s+([\s\S]*))?$', caseSensitive: false)
              .firstMatch(text);
      if (btwMatch != null) {
        _promptCtrl.clear();
        _askBtw((btwMatch.group(1) ?? '').trim());
        return;
      }
    }

    // 2. Intercept leading `@model` to switch model or delegate a subagent
    final delegated = parseDelegatedModel(text, _allAvailableModels);
    if (delegated != null) {
      if (delegated.rest.isEmpty && _attachments.isEmpty) {
        _promptCtrl.clear();
        await _switchToModel(delegated.model);
        return;
      }
      final staged = List<ComposerAttachment>.from(_attachments);
      final delegatedPrompt = formatPromptWithAttachments(delegated.rest, staged);
      _promptCtrl.clear();
      setState(() {
        _attachments.clear();
        _busy = true;
      });
      for (final a in staged) {
        _deleteTempFile(a.localPath);
      }
      try {
        final firstLine = delegated.rest.split('\n').first.trim();
        final title = firstLine.isNotEmpty
            ? (firstLine.length > 64 ? firstLine.substring(0, 64) : firstLine)
            : delegated.model.name;
        final child = await widget.api.createSubagent(
          _session.id,
          title: title,
          role: delegated.model.name,
          repoSubpath: _session.repoSubpath,
          agentCommand: delegated.model.launchCmd,
          prompt: delegatedPrompt,
          modelId: delegated.model.rawModelId.isNotEmpty
              ? delegated.model.rawModelId
              : null,
          permissionMode: _permissionMode,
        );
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('Delegated to ${delegated.model.shortLabel}'),
            action: SnackBarAction(
              label: 'Open',
              onPressed: () {
                if (!mounted) return;
                Navigator.of(context).push(
                  MaterialPageRoute(
                    builder: (_) =>
                        SessionScreen(api: widget.api, session: child),
                  ),
                );
              },
            ),
          ),
        );
      } on ApiException catch (e) {
        if (mounted) {
          ScaffoldMessenger.of(context)
              .showSnackBar(SnackBar(content: Text(e.toString())));
        }
      } finally {
        if (mounted) setState(() => _busy = false);
      }
      return;
    }

    // 3. Standard ACP prompt (including /usage, /plan, /compact, @file, @skill, attachments)
    if (!_connected) {
      await _resume();
      if (!_connected) return;
    }

    final staged = List<ComposerAttachment>.from(_attachments);
    final finalPrompt = formatPromptWithAttachments(text, staged);
    _promptCtrl.clear();
    setState(() {
      _attachments.clear();
      _working = true;
    });
    for (final a in staged) {
      _deleteTempFile(a.localPath);
    }
    _ws?.add(jsonEncode({'type': 'prompt', 'text': finalPrompt}));
  }

  void _respondPermission(_ChatItem item, ACPPermissionOption opt) {
    if (_ws == null || !_connected) return;
    _ws!.add(jsonEncode({
      'type': 'permission_response',
      'raw_id': item.rawId,
      'option_id': opt.optionId,
    }));
    setState(() {
      item.resolved = true;
      item.status = opt.name;
    });
  }

  Future<void> _rename() async {
    final ctrl = TextEditingController(text: _session.title);
    final next = await showDialog<String>(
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
    if (next == null || next.isEmpty || !mounted) return;
    try {
      final updated = await widget.api.updateSessionTitle(_session.id, next);
      if (mounted) setState(() => _session = updated);
    } on ApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _deleteSession() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Delete Session'),
        content: Text('Delete "${_session.title}" and remove its worktree?'),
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
      await widget.api.deleteSession(_session.id);
      if (mounted) Navigator.of(context).pop();
    } on ApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final permMeta = permissionModeById(_permissionMode);
    final currentModeObj = _liveModes.cast<ACPOption?>().firstWhere(
          (m) => m?.id == _currentModeId,
          orElse: () => null,
        );

    return Scaffold(
      appBar: AppBar(
        titleSpacing: 4,
        title: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              _session.title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style:
                  const TextStyle(fontSize: 15.5, fontWeight: FontWeight.w600),
            ),
            const SizedBox(height: 1),
            Row(
              children: [
                Container(
                  width: 6,
                  height: 6,
                  decoration: BoxDecoration(
                    color: _connected
                        ? (_working
                            ? LiteCodeColors.accentBlue
                            : LiteCodeColors.success)
                        : LiteCodeColors.mutedForeground,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 6),
                Flexible(
                  child: Text(
                    _connected
                        ? (_statusText ?? (_working ? 'Working...' : 'Live'))
                        : 'Disconnected (idle)',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 11.5,
                      color: _connected
                          ? (_working
                              ? LiteCodeColors.accentBlue
                              : LiteCodeColors.success)
                          : LiteCodeColors.mutedForeground,
                    ),
                  ),
                ),
                if ((_session.repoSubpath ?? '').isNotEmpty) ...[
                  const Text(
                    ' · ',
                    style: TextStyle(
                      fontSize: 11.5,
                      color: LiteCodeColors.mutedForeground,
                    ),
                  ),
                  Flexible(
                    child: Text(
                      _session.repoSubpath!,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        fontFamily: 'monospace',
                        fontSize: 11,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  ),
                ],
              ],
            ),
          ],
        ),
        actions: [
          IconButton(
            tooltip: 'View Diff & Merge',
            icon: const Icon(Icons.difference_outlined, size: 20),
            onPressed: () {
              Navigator.of(context).push(
                MaterialPageRoute(
                  builder: (_) =>
                      DiffScreen(api: widget.api, session: _session),
                ),
              );
            },
          ),
          PopupMenuButton<String>(
            icon: const Icon(Icons.more_vert_rounded, size: 20),
            color: LiteCodeColors.popover,
            onSelected: (v) async {
              switch (v) {
                case 'resume':
                  await _resume();
                  break;
                case 'stop':
                  await _stop();
                  break;
                case 'rename':
                  await _rename();
                  break;
                case 'regen':
                  try {
                    final updated =
                        await widget.api.regenerateSessionTitle(_session.id);
                    if (mounted) setState(() => _session = updated);
                  } on ApiException catch (e) {
                    if (mounted) {
                      ScaffoldMessenger.of(context)
                          .showSnackBar(SnackBar(content: Text(e.toString())));
                    }
                  }
                  break;
                case 'delete':
                  await _deleteSession();
                  break;
              }
            },
            itemBuilder: (_) => [
              if (!_connected)
                const PopupMenuItem(
                  value: 'resume',
                  child: Text('Resume Session'),
                )
              else
                const PopupMenuItem(
                  value: 'stop',
                  child: Text('Stop Agent'),
                ),
              const PopupMenuItem(value: 'rename', child: Text('Rename')),
              const PopupMenuItem(
                value: 'regen',
                child: Text('Regenerate Title'),
              ),
              const PopupMenuDivider(),
              const PopupMenuItem(
                value: 'delete',
                child: Text(
                  'Delete Session',
                  style: TextStyle(color: LiteCodeColors.destructive),
                ),
              ),
            ],
          ),
        ],
        bottom: PreferredSize(
          preferredSize: const Size.fromHeight(1),
          child: Container(height: 1, color: LiteCodeColors.border),
        ),
      ),
      body: Column(
        children: [
          Expanded(
            child: _loading
                ? const Center(child: CircularProgressIndicator())
                : _items.isEmpty
                    ? const Center(
                        child: Text(
                          'No messages yet. Send a prompt below.',
                          style: TextStyle(
                            color: LiteCodeColors.mutedForeground,
                            fontSize: 13,
                          ),
                        ),
                      )
                    : Builder(
                        builder: (_) {
                          final blocks = groupActivityBlocks<_ChatItem>(
                            _items,
                            toActivityStep: (it, idx) {
                              final isResolvedPerm =
                                  it.kind == 'permission' && it.resolved;
                              if (it.kind == 'thought' ||
                                  it.kind == 'tool' ||
                                  isResolvedPerm) {
                                return ActivityStep(
                                  key: '${it.kind}-${it.id ?? idx}',
                                  kind: it.kind,
                                  title: it.title ?? it.text,
                                  text: it.text,
                                  status: it.status,
                                );
                              }
                              return null;
                            },
                          );
                          return ListView.builder(
                            controller: _scrollCtrl,
                            padding: const EdgeInsets.fromLTRB(14, 14, 14, 18),
                            itemCount: blocks.length,
                            itemBuilder: (_, i) {
                              final block = blocks[i];
                              if (block.isActivity) {
                                return ActivityGroupCard(
                                  key: ValueKey(block.groupKey),
                                  steps: block.activitySteps!,
                                  isLive: _working && i == blocks.length - 1,
                                );
                              }
                              return _buildChatItem(block.single!);
                            },
                          );
                        },
                      ),
          ),
          // Composer area with Model + Mode + Permission controls
          Container(
            decoration: const BoxDecoration(
              color: LiteCodeColors.sidebar,
              border: Border(top: BorderSide(color: LiteCodeColors.border)),
            ),
            child: SafeArea(
              top: false,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(12, 8, 12, 10),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    if (_btwOpen)
                      BtwSidechatPanel(
                        messages: _btwMessages,
                        loading: _btwLoading,
                        onAsk: _askBtw,
                        onStop: _stopBtw,
                        onClear: () => setState(() => _btwMessages.clear()),
                        onClose: () {
                          _stopBtw();
                          setState(() => _btwOpen = false);
                        },
                      ),
                    if (_activeTrigger != null)
                      ComposerSuggestionTray(
                        trigger: _activeTrigger!,
                        suggestions: buildComposerSuggestions(
                          trigger: _activeTrigger!,
                          models: _allAvailableModels,
                          skills: _skills,
                          files: _fileSuggestions,
                        ),
                        searchingFiles: _searchingFiles,
                        onSelect: _applySuggestion,
                        onDismiss: () {
                          setState(() {
                            _dismissedTriggerStart = _activeTrigger?.start;
                            _activeTrigger = null;
                          });
                        },
                      ),
                    if (_attachments.isNotEmpty || _uploadingAttachments > 0)
                      Padding(
                        padding: const EdgeInsets.only(bottom: 8),
                        child: SizedBox(
                          height: 44,
                          child: ListView(
                            scrollDirection: Axis.horizontal,
                            children: [
                              for (final att in _attachments) ...[
                                Container(
                                  constraints:
                                      const BoxConstraints(maxWidth: 200),
                                  padding:
                                      const EdgeInsets.fromLTRB(6, 4, 4, 4),
                                  decoration: BoxDecoration(
                                    color: LiteCodeColors.card,
                                    borderRadius: BorderRadius.circular(10),
                                    border: Border.all(
                                      color: LiteCodeColors.inputBorder,
                                    ),
                                  ),
                                  child: Row(
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      if (att.isImage &&
                                          att.localPath != null &&
                                          File(att.localPath!).existsSync())
                                        ClipRRect(
                                          borderRadius:
                                              BorderRadius.circular(6),
                                          child: Image.file(
                                            File(att.localPath!),
                                            width: 32,
                                            height: 32,
                                            fit: BoxFit.cover,
                                          ),
                                        )
                                      else
                                        Container(
                                          width: 32,
                                          height: 32,
                                          decoration: BoxDecoration(
                                            color: LiteCodeColors.secondary,
                                            borderRadius:
                                                BorderRadius.circular(6),
                                          ),
                                          child: Icon(
                                            att.isImage
                                                ? Icons.image_rounded
                                                : Icons.description_rounded,
                                            size: 16,
                                            color: LiteCodeColors.accentBlue,
                                          ),
                                        ),
                                      const SizedBox(width: 8),
                                      Flexible(
                                        child: Column(
                                          mainAxisAlignment:
                                              MainAxisAlignment.center,
                                          crossAxisAlignment:
                                              CrossAxisAlignment.start,
                                          children: [
                                            Text(
                                              att.name,
                                              maxLines: 1,
                                              overflow: TextOverflow.ellipsis,
                                              style: const TextStyle(
                                                fontSize: 11.5,
                                                fontWeight: FontWeight.w500,
                                                color:
                                                    LiteCodeColors.foreground,
                                              ),
                                            ),
                                            Text(
                                              _formatBytes(att.size),
                                              style: const TextStyle(
                                                fontSize: 10,
                                                color: LiteCodeColors
                                                    .mutedForeground,
                                              ),
                                            ),
                                          ],
                                        ),
                                      ),
                                      const SizedBox(width: 2),
                                      InkWell(
                                        borderRadius: BorderRadius.circular(12),
                                        onTap: () => _removeAttachment(att),
                                        child: const Padding(
                                          padding: EdgeInsets.all(4),
                                          child: Icon(
                                            Icons.close_rounded,
                                            size: 14,
                                            color:
                                                LiteCodeColors.mutedForeground,
                                          ),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                                const SizedBox(width: 6),
                              ],
                              if (_uploadingAttachments > 0)
                                Container(
                                  padding: const EdgeInsets.symmetric(
                                    horizontal: 10,
                                    vertical: 6,
                                  ),
                                  decoration: BoxDecoration(
                                    color: LiteCodeColors.card,
                                    borderRadius: BorderRadius.circular(10),
                                    border: Border.all(
                                      color: LiteCodeColors.inputBorder,
                                    ),
                                  ),
                                  child: Row(
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      const SizedBox(
                                        width: 14,
                                        height: 14,
                                        child: CircularProgressIndicator(
                                          strokeWidth: 2,
                                        ),
                                      ),
                                      const SizedBox(width: 8),
                                      Text(
                                        'Uploading ($_uploadingAttachments)…',
                                        style: const TextStyle(
                                          fontSize: 11.5,
                                          color:
                                              LiteCodeColors.mutedForeground,
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                            ],
                          ),
                        ),
                      ),
                    // Control strip: Model + Mode + Permission + /btw + @ + /
                    SizedBox(
                      height: 30,
                      child: ListView(
                        scrollDirection: Axis.horizontal,
                        children: [
                          _ComposerChip(
                            icon: Icons.auto_awesome_rounded,
                            label: _displayModelLabel,
                            onTap: _busy ? null : _pickModel,
                          ),
                          if (_liveModes.isNotEmpty) ...[
                            const SizedBox(width: 6),
                            _ComposerChip(
                              icon: Icons.tune_rounded,
                              label: currentModeObj?.name ?? 'Mode',
                              onTap: _busy ? null : _pickMode,
                            ),
                          ],
                          const SizedBox(width: 6),
                          _ComposerChip(
                            icon: permissionModeIcon(_permissionMode),
                            iconColor: permissionModeColor(_permissionMode),
                            label: permMeta.label,
                            onTap: _busy ? null : _pickPermissionMode,
                          ),
                          const SizedBox(width: 6),
                          _ComposerChip(
                            icon: Icons.chat_bubble_outline_rounded,
                            iconColor: _btwOpen
                                ? LiteCodeColors.accentBlue
                                : LiteCodeColors.mutedForeground,
                            label: '/btw',
                            onTap: () => setState(() => _btwOpen = !_btwOpen),
                          ),
                          const SizedBox(width: 6),
                          _ComposerChip(
                            icon: Icons.alternate_email_rounded,
                            label: 'Tag',
                            onTap: () => _insertTriggerChar('@'),
                          ),
                          const SizedBox(width: 6),
                          _ComposerChip(
                            icon: Icons.terminal_rounded,
                            label: 'Cmd',
                            onTap: () => _insertTriggerChar('/'),
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 8),
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.end,
                      children: [
                        SizedBox(
                          height: 44,
                          width: 44,
                          child: OutlinedButton(
                            style: OutlinedButton.styleFrom(
                              padding: EdgeInsets.zero,
                              backgroundColor: LiteCodeColors.card,
                              side: const BorderSide(
                                color: LiteCodeColors.inputBorder,
                              ),
                              shape: RoundedRectangleBorder(
                                borderRadius: BorderRadius.circular(10),
                              ),
                            ),
                            onPressed: _busy ? null : _showAttachSheet,
                            child: Icon(
                              Icons.attach_file_rounded,
                              size: 20,
                              color: _attachments.isNotEmpty
                                  ? LiteCodeColors.accentBlue
                                  : LiteCodeColors.mutedForeground,
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: TextField(
                            controller: _promptCtrl,
                            minLines: 1,
                            maxLines: 4,
                            textInputAction: TextInputAction.send,
                            onSubmitted: (_) => _sendPrompt(),
                            decoration: const InputDecoration(
                              hintText: 'Message agent… (@file, @model, /usage, /btw)',
                              fillColor: LiteCodeColors.card,
                              contentPadding: EdgeInsets.symmetric(
                                horizontal: 14,
                                vertical: 11,
                              ),
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                        SizedBox(
                          height: 44,
                          width: 44,
                          child: _working && _connected
                              ? FilledButton(
                                  style: FilledButton.styleFrom(
                                    backgroundColor: LiteCodeColors.destructive,
                                    foregroundColor: Colors.white,
                                    padding: EdgeInsets.zero,
                                    shape: RoundedRectangleBorder(
                                      borderRadius: BorderRadius.circular(10),
                                    ),
                                  ),
                                  onPressed: _cancelTurn,
                                  child: const Icon(
                                    Icons.stop_rounded,
                                    size: 20,
                                  ),
                                )
                              : FilledButton(
                                  style: FilledButton.styleFrom(
                                    padding: EdgeInsets.zero,
                                    shape: RoundedRectangleBorder(
                                      borderRadius: BorderRadius.circular(10),
                                    ),
                                  ),
                                  onPressed:
                                      (_busy || _uploadingAttachments > 0)
                                          ? null
                                          : _sendPrompt,
                                  child: const Icon(
                                    Icons.arrow_upward_rounded,
                                    size: 20,
                                  ),
                                ),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildChatItem(_ChatItem item) {
    switch (item.kind) {
      case 'user':
        return Align(
          alignment: Alignment.centerRight,
          child: Container(
            margin: const EdgeInsets.only(bottom: 10, left: 44),
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
            decoration: BoxDecoration(
              color: LiteCodeColors.secondary,
              borderRadius: BorderRadius.circular(14),
              border: Border.all(color: LiteCodeColors.inputBorder),
            ),
            child: SelectableText(
              item.text,
              style: const TextStyle(
                color: LiteCodeColors.foreground,
                fontSize: 13.5,
                height: 1.45,
              ),
            ),
          ),
        );

      case 'thought':
        return Container(
          margin: const EdgeInsets.only(bottom: 8),
          decoration: BoxDecoration(
            color: LiteCodeColors.sidebar,
            borderRadius: BorderRadius.circular(10),
            border: Border.all(color: LiteCodeColors.border),
          ),
          child: InkWell(
            borderRadius: BorderRadius.circular(10),
            onTap: () => setState(() => item.expanded = !item.expanded),
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 8),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      const Icon(
                        Icons.psychology_outlined,
                        size: 14,
                        color: LiteCodeColors.mutedForeground,
                      ),
                      const SizedBox(width: 6),
                      const Expanded(
                        child: Text(
                          'Thinking',
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: FontWeight.w500,
                            color: LiteCodeColors.mutedForeground,
                          ),
                        ),
                      ),
                      Icon(
                        item.expanded
                            ? Icons.expand_less_rounded
                            : Icons.expand_more_rounded,
                        size: 16,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ],
                  ),
                  if (item.expanded) ...[
                    const SizedBox(height: 6),
                    SelectableText(
                      item.text,
                      style: const TextStyle(
                        fontSize: 12.2,
                        height: 1.45,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
        );

      case 'tool':
        final status = (item.status ?? '').toLowerCase();
        final isDone = status == 'completed' || status == 'done' || status == 'success';
        final isErr = status == 'failed' || status == 'error';
        return Container(
          margin: const EdgeInsets.only(bottom: 7),
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
          decoration: BoxDecoration(
            color: LiteCodeColors.sidebar,
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: LiteCodeColors.border),
          ),
          child: Row(
            children: [
              Icon(
                isErr
                    ? Icons.error_outline_rounded
                    : isDone
                        ? Icons.check_circle_outline_rounded
                        : Icons.terminal_rounded,
                size: 14,
                color: isErr
                    ? LiteCodeColors.destructive
                    : isDone
                        ? LiteCodeColors.success
                        : LiteCodeColors.accentBlue,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  item.title ?? item.text,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(
                    fontFamily: 'monospace',
                    fontSize: 11.5,
                    color: LiteCodeColors.mutedForeground,
                  ),
                ),
              ),
            ],
          ),
        );

      case 'handoff':
        return Padding(
          padding: const EdgeInsets.symmetric(vertical: 10),
          child: Row(
            children: [
              const Expanded(child: Divider()),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 10),
                child: Text(
                  item.text,
                  style: const TextStyle(
                    fontSize: 11,
                    color: LiteCodeColors.mutedForeground,
                  ),
                ),
              ),
              const Expanded(child: Divider()),
            ],
          ),
        );

      case 'permission':
        return Container(
          margin: const EdgeInsets.only(bottom: 12),
          padding: const EdgeInsets.all(14),
          decoration: BoxDecoration(
            color: LiteCodeColors.warning.withValues(alpha: 0.08),
            borderRadius: BorderRadius.circular(12),
            border: Border.all(
              color: LiteCodeColors.warning.withValues(alpha: 0.35),
            ),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  const Icon(
                    Icons.shield_outlined,
                    size: 16,
                    color: LiteCodeColors.warning,
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      item.title ?? 'Approval Required',
                      style: const TextStyle(
                        fontWeight: FontWeight.w600,
                        fontSize: 13.5,
                        color: LiteCodeColors.warning,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              SelectableText(
                item.text,
                style: const TextStyle(
                  fontFamily: 'monospace',
                  color: LiteCodeColors.foreground,
                  fontSize: 12.2,
                  height: 1.45,
                ),
              ),
              const SizedBox(height: 12),
              if (item.resolved)
                Row(
                  children: [
                    const Icon(
                      Icons.check_rounded,
                      size: 14,
                      color: LiteCodeColors.success,
                    ),
                    const SizedBox(width: 5),
                    Text(
                      item.status != null
                          ? 'Responded: ${item.status}'
                          : 'Responded',
                      style: const TextStyle(
                        color: LiteCodeColors.success,
                        fontSize: 12,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ],
                )
              else
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: item.options.map((opt) {
                    if (opt.isReject) {
                      return OutlinedButton(
                        style: OutlinedButton.styleFrom(
                          foregroundColor: LiteCodeColors.destructive,
                          side: BorderSide(
                            color: LiteCodeColors.destructive
                                .withValues(alpha: 0.45),
                          ),
                          padding: const EdgeInsets.symmetric(
                            horizontal: 12,
                            vertical: 8,
                          ),
                        ),
                        onPressed: _connected
                            ? () => _respondPermission(item, opt)
                            : null,
                        child: Text(opt.name),
                      );
                    }
                    return FilledButton(
                      style: FilledButton.styleFrom(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 12,
                          vertical: 8,
                        ),
                      ),
                      onPressed: _connected
                          ? () => _respondPermission(item, opt)
                          : null,
                      child: Text(opt.name),
                    );
                  }).toList(),
                ),
            ],
          ),
        );

      case 'error':
        return Container(
          margin: const EdgeInsets.only(bottom: 10),
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
            color: LiteCodeColors.destructive.withValues(alpha: 0.12),
            borderRadius: BorderRadius.circular(10),
            border: Border.all(
              color: LiteCodeColors.destructive.withValues(alpha: 0.35),
            ),
          ),
          child: SelectableText(
            item.text,
            style: const TextStyle(
              color: LiteCodeColors.destructive,
              fontSize: 13,
            ),
          ),
        );

      default:
        return Container(
          margin: const EdgeInsets.only(bottom: 10, right: 12),
          padding: const EdgeInsets.all(13),
          decoration: BoxDecoration(
            color: LiteCodeColors.card,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: LiteCodeColors.border),
          ),
          child: MarkdownText(data: item.text),
        );
    }
  }
}

class _ComposerChip extends StatelessWidget {
  final IconData icon;
  final Color? iconColor;
  final String label;
  final VoidCallback? onTap;

  const _ComposerChip({
    required this.icon,
    this.iconColor,
    required this.label,
    this.onTap,
  });

  @override
  Widget build(BuildContext context) {
    return Material(
      color: LiteCodeColors.card,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: const BorderSide(color: LiteCodeColors.border),
      ),
      child: InkWell(
        borderRadius: BorderRadius.circular(8),
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 5),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                icon,
                size: 13.5,
                color: iconColor ?? LiteCodeColors.accentBlue,
              ),
              const SizedBox(width: 5),
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 150),
                child: Text(
                  label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(
                    color: LiteCodeColors.foreground,
                    fontSize: 11.5,
                    fontWeight: FontWeight.w500,
                  ),
                ),
              ),
              const SizedBox(width: 2),
              const Icon(
                Icons.keyboard_arrow_down_rounded,
                size: 14,
                color: LiteCodeColors.mutedForeground,
              ),
            ],
          ),
        ),
      ),
    );
  }
}
