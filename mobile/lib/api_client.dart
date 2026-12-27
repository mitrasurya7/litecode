import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;

import 'models.dart';

class ApiException implements Exception {
  final int statusCode;
  final String message;

  const ApiException(this.statusCode, this.message);

  @override
  String toString() => statusCode > 0 ? 'HTTP $statusCode: $message' : message;
}

class LiteCodeApi {
  final ConnectionConfig config;
  final http.Client _client;

  LiteCodeApi(this.config, {http.Client? client})
      : _client = client ?? http.Client();

  void close() => _client.close();

  Map<String, String> get _headers => {
        'Authorization': 'Bearer ${config.token.trim()}',
        'Content-Type': 'application/json',
        'Accept': 'application/json',
      };

  Uri _uri(String path) => Uri.parse('${config.normalizedUrl}$path');

  Future<dynamic> _request(
    String method,
    String path, {
    Object? body,
    Duration timeout = const Duration(seconds: 15),
  }) async {
    final req = http.Request(method, _uri(path));
    req.headers.addAll(_headers);
    if (body != null) {
      req.body = jsonEncode(body);
    }

    final http.StreamedResponse streamed;
    try {
      streamed = await _client.send(req).timeout(timeout);
    } on SocketException catch (e) {
      throw ApiException(0, 'Connection failed: ${e.message}');
    } on HttpException catch (e) {
      throw ApiException(0, 'HTTP error: ${e.message}');
    } catch (e) {
      throw ApiException(0, e.toString());
    }

    final resp = await http.Response.fromStream(streamed);
    if (resp.statusCode < 200 || resp.statusCode >= 300) {
      String msg = resp.body.trim();
      try {
        final decoded = jsonDecode(resp.body);
        if (decoded is Map<String, dynamic> && decoded['error'] is String) {
          msg = decoded['error'] as String;
        }
      } catch (_) {}
      throw ApiException(resp.statusCode, msg.isEmpty ? 'Request failed' : msg);
    }
    if (resp.statusCode == 204 || resp.body.trim().isEmpty) return null;
    return jsonDecode(resp.body);
  }

  Future<void> checkHealth() async {
    final data =
        await _request('GET', '/api/health', timeout: const Duration(seconds: 8));
    if (data is! Map<String, dynamic> || data['status'] != 'ok') {
      throw const ApiException(0, 'Unexpected health response from server');
    }
  }

  Future<List<Workspace>> listWorkspaces() async {
    final data = await _request('GET', '/api/workspaces');
    if (data is! List) return const [];
    return data
        .whereType<Map<String, dynamic>>()
        .map(Workspace.fromJson)
        .toList();
  }

  Future<List<ProviderInfo>> listProviders() async {
    final data = await _request('GET', '/api/providers');
    final rawList = data is Map<String, dynamic> ? data['providers'] : data;
    if (rawList is! List) return const [];
    return rawList
        .whereType<Map<String, dynamic>>()
        .map(ProviderInfo.fromJson)
        .toList();
  }

  Future<ACPModelsCatalog> getACPModels() async {
    final data = await _request(
      'GET',
      '/api/acp/models',
      timeout: const Duration(seconds: 20),
    );
    if (data is! Map<String, dynamic>) return const ACPModelsCatalog();
    return ACPModelsCatalog.fromJson(data);
  }

  Future<List<Session>> listSessions() async {
    final data = await _request('GET', '/api/sessions');
    if (data is! List) return const [];
    return data
        .whereType<Map<String, dynamic>>()
        .map(Session.fromJson)
        .toList();
  }

  Future<Session> createSession({
    required String workspaceId,
    required String agentCommand,
    String title = '',
    String? repoSubpath,
    String? prompt,
    String? modelId,
    String? modeId,
    String? permissionMode,
    bool? useWorktree,
  }) async {
    final payload = <String, dynamic>{
      'workspace_id': workspaceId,
      'title': title.trim(),
      'agent_command': agentCommand,
      if (repoSubpath != null && repoSubpath.trim().isNotEmpty)
        'repo_subpath': repoSubpath.trim(),
      if (prompt != null && prompt.trim().isNotEmpty) 'prompt': prompt.trim(),
      if (modelId != null && modelId.trim().isNotEmpty)
        'model_id': modelId.trim(),
      if (modeId != null && modeId.trim().isNotEmpty) 'mode_id': modeId.trim(),
      if (permissionMode != null && permissionMode.trim().isNotEmpty)
        'permission_mode': permissionMode.trim(),
      if (useWorktree != null) 'use_worktree': useWorktree,
    };
    final data = await _request(
      'POST',
      '/api/sessions',
      body: payload,
      timeout: const Duration(seconds: 30),
    );
    return Session.fromJson(data as Map<String, dynamic>);
  }

  Future<List<ACPEvent>> getSessionEvents(String sessionId) async {
    final data = await _request('GET', '/api/sessions/$sessionId/events');
    if (data is! List) return const [];
    return data
        .whereType<Map<String, dynamic>>()
        .map(ACPEvent.fromJson)
        .toList();
  }

  Future<Session> resumeSession(
    String sessionId, {
    String? prompt,
    String? agentCommand,
    String? modelId,
    String? modeId,
    String? permissionMode,
  }) async {
    final payload = <String, dynamic>{
      if (prompt != null && prompt.trim().isNotEmpty) 'prompt': prompt.trim(),
      if (agentCommand != null && agentCommand.trim().isNotEmpty)
        'agent_command': agentCommand.trim(),
      if (modelId != null && modelId.trim().isNotEmpty)
        'model_id': modelId.trim(),
      if (modeId != null && modeId.trim().isNotEmpty) 'mode_id': modeId.trim(),
      if (permissionMode != null && permissionMode.trim().isNotEmpty)
        'permission_mode': permissionMode.trim(),
    };
    final data = await _request(
      'POST',
      '/api/sessions/$sessionId/resume',
      body: payload,
      timeout: const Duration(seconds: 30),
    );
    return Session.fromJson(data as Map<String, dynamic>);
  }

  Future<void> stopSession(String sessionId) async {
    await _request('POST', '/api/sessions/$sessionId/stop', body: {});
  }

  Future<Session> updateSessionModel(String sessionId, String modelId) async {
    final data = await _request(
      'PATCH',
      '/api/sessions/$sessionId/model',
      body: {'model_id': modelId},
    );
    return Session.fromJson(data as Map<String, dynamic>);
  }

  Future<Session> updateSessionTitle(String sessionId, String title) async {
    final data = await _request(
      'PATCH',
      '/api/sessions/$sessionId/title',
      body: {'title': title.trim()},
    );
    return Session.fromJson(data as Map<String, dynamic>);
  }

  Future<Session> regenerateSessionTitle(String sessionId) async {
    final data = await _request(
      'POST',
      '/api/sessions/$sessionId/generate-title',
      body: {},
      timeout: const Duration(seconds: 30),
    );
    return Session.fromJson(data as Map<String, dynamic>);
  }

  Future<void> deleteSession(String sessionId) async {
    await _request('DELETE', '/api/sessions/$sessionId');
  }

  Future<SessionDiff> getSessionDiff(String sessionId) async {
    final data = await _request('GET', '/api/sessions/$sessionId/diff');
    return SessionDiff.fromJson(data as Map<String, dynamic>);
  }

  Future<String> mergeSession(String sessionId, {bool cleanup = false}) async {
    final data = await _request(
      'POST',
      '/api/sessions/$sessionId/merge',
      body: {'cleanup': cleanup},
      timeout: const Duration(seconds: 30),
    );
    if (data is Map<String, dynamic>) {
      final into = data['merged_into'] as String? ?? 'main';
      return 'Merged into $into';
    }
    return 'Merged successfully';
  }

  Future<String> createPR(String sessionId,
      {String? title, String? body}) async {
    final payload = <String, dynamic>{
      if (title != null && title.trim().isNotEmpty) 'title': title.trim(),
      if (body != null && body.trim().isNotEmpty) 'body': body.trim(),
    };
    final data = await _request(
      'POST',
      '/api/sessions/$sessionId/pr',
      body: payload,
      timeout: const Duration(seconds: 45),
    );
    if (data is Map<String, dynamic>) {
      return (data['url'] as String?) ??
          (data['pr_url'] as String?) ??
          'Pull request created';
    }
    return 'Pull request created';
  }

  Future<List<FileEntry>> searchSessionFiles(
    String sessionId,
    String query,
  ) async {
    final q = Uri.encodeQueryComponent(query);
    final data = await _request(
      'GET',
      '/api/sessions/$sessionId/search-files?q=$q',
      timeout: const Duration(seconds: 8),
    );
    if (data is! Map<String, dynamic>) return const [];
    final raw = data['entries'];
    if (raw is! List) return const [];
    return raw
        .whereType<Map<String, dynamic>>()
        .map(FileEntry.fromJson)
        .where((e) => e.path.isNotEmpty)
        .toList();
  }

  Future<List<Skill>> listSkills({
    String? sessionId,
    String? workspaceId,
  }) async {
    final params = <String>[];
    if (sessionId != null && sessionId.isNotEmpty) {
      params.add('session_id=${Uri.encodeQueryComponent(sessionId)}');
    }
    if (workspaceId != null && workspaceId.isNotEmpty) {
      params.add('workspace_id=${Uri.encodeQueryComponent(workspaceId)}');
    }
    final qs = params.isEmpty ? '' : '?${params.join('&')}';
    final data = await _request('GET', '/api/skills$qs');
    final raw = data is Map<String, dynamic> ? data['skills'] : data;
    if (raw is! List) return const [];
    return raw
        .whereType<Map<String, dynamic>>()
        .map(Skill.fromJson)
        .where((s) => s.id.isNotEmpty)
        .toList();
  }

  Future<Session> createSubagent(
    String parentSessionId, {
    required String title,
    String? role,
    String? repoSubpath,
    required String agentCommand,
    required String prompt,
    String? modelId,
    String? modeId,
    String? permissionMode,
    bool inheritContext = true,
  }) async {
    final payload = <String, dynamic>{
      'title': title.trim(),
      if (role != null && role.trim().isNotEmpty) 'role': role.trim(),
      if (repoSubpath != null && repoSubpath.trim().isNotEmpty)
        'repo_subpath': repoSubpath.trim(),
      'agent_command': agentCommand,
      'prompt': prompt,
      if (modelId != null && modelId.trim().isNotEmpty)
        'model_id': modelId.trim(),
      if (modeId != null && modeId.trim().isNotEmpty) 'mode_id': modeId.trim(),
      if (permissionMode != null && permissionMode.trim().isNotEmpty)
        'permission_mode': permissionMode.trim(),
      'inherit_context': inheritContext,
    };
    final data = await _request(
      'POST',
      '/api/sessions/$parentSessionId/subagents',
      body: payload,
      timeout: const Duration(seconds: 30),
    );
    return Session.fromJson(data as Map<String, dynamic>);
  }

  /// Uploads an image file from the phone to `POST /api/attachments`.
  Future<UploadedAttachment> uploadAttachment(
    File file, {
    String? filename,
  }) async {
    final req = http.MultipartRequest('POST', _uri('/api/attachments'));
    req.headers.addAll({
      'Authorization': 'Bearer ${config.token.trim()}',
      'Accept': 'application/json',
    });
    req.files.add(
      await http.MultipartFile.fromPath(
        'file',
        file.path,
        filename: filename,
      ),
    );

    final http.StreamedResponse streamed;
    try {
      streamed = await _client.send(req).timeout(const Duration(seconds: 45));
    } on SocketException catch (e) {
      throw ApiException(0, 'Connection failed: ${e.message}');
    } on HttpException catch (e) {
      throw ApiException(0, 'HTTP error: ${e.message}');
    } catch (e) {
      throw ApiException(0, e.toString());
    }

    final resp = await http.Response.fromStream(streamed);
    if (resp.statusCode < 200 || resp.statusCode >= 300) {
      String msg = resp.body.trim();
      try {
        final decoded = jsonDecode(resp.body);
        if (decoded is Map<String, dynamic> && decoded['error'] is String) {
          msg = decoded['error'] as String;
        }
      } catch (_) {}
      throw ApiException(resp.statusCode, msg.isEmpty ? 'Upload failed' : msg);
    }
    return UploadedAttachment.fromJson(
      jsonDecode(resp.body) as Map<String, dynamic>,
    );
  }

  /// Streams an ephemeral `/btw` sidechat answer via SSE (`POST /api/sessions/{id}/btw`).
  /// Cancelling the returned stream subscription aborts the underlying HTTP request.
  Stream<BtwStreamEvent> streamBtw(
    String sessionId, {
    required String question,
    List<BtwMessage> history = const [],
    String? modelId,
  }) {
    final controller = StreamController<BtwStreamEvent>();
    final streamClient = http.Client();
    var cancelled = false;

    controller.onCancel = () {
      cancelled = true;
      streamClient.close();
    };

    () async {
      try {
        final req = http.Request('POST', _uri('/api/sessions/$sessionId/btw'));
        req.headers.addAll({
          'Authorization': 'Bearer ${config.token.trim()}',
          'Content-Type': 'application/json',
          'Accept': 'text/event-stream',
        });
        req.body = jsonEncode({
          'question': question.trim(),
          if (history.isNotEmpty)
            'history': history.map((m) => m.toJson()).toList(),
          if (modelId != null && modelId.trim().isNotEmpty)
            'model_id': modelId.trim(),
          'stream': true,
        });

        final resp =
            await streamClient.send(req).timeout(const Duration(seconds: 65));
        if (resp.statusCode < 200 || resp.statusCode >= 300) {
          final body = await resp.stream.bytesToString();
          String msg = body.trim();
          try {
            final decoded = jsonDecode(body);
            if (decoded is Map<String, dynamic> && decoded['error'] is String) {
              msg = decoded['error'] as String;
            }
          } catch (_) {}
          if (!cancelled && !controller.isClosed) {
            controller.add(BtwStreamEvent(
              error: msg.isEmpty ? 'HTTP ${resp.statusCode}' : msg,
            ));
          }
          return;
        }

        final contentType = resp.headers['content-type'] ?? '';
        if (!contentType.contains('text/event-stream')) {
          final body = await resp.stream.bytesToString();
          if (cancelled || controller.isClosed) return;
          final decoded = jsonDecode(body);
          if (decoded is Map<String, dynamic>) {
            controller.add(BtwStreamEvent(
              answer: decoded['answer'] as String?,
              done: true,
            ));
          }
          return;
        }

        await for (final line in resp.stream
            .transform(utf8.decoder)
            .transform(const LineSplitter())) {
          if (cancelled || controller.isClosed) break;
          final trimmed = line.trim();
          if (!trimmed.startsWith('data:')) continue;
          final rawJson = trimmed.substring(5).trim();
          if (rawJson.isEmpty) continue;
          try {
            final decoded = jsonDecode(rawJson);
            if (decoded is Map<String, dynamic>) {
              controller.add(BtwStreamEvent.fromJson(decoded));
            }
          } catch (_) {}
        }
      } catch (e) {
        if (!cancelled && !controller.isClosed) {
          controller.add(BtwStreamEvent(error: e.toString()));
        }
      } finally {
        streamClient.close();
        if (!controller.isClosed) {
          await controller.close();
        }
      }
    }();

    return controller.stream;
  }

  Future<WebSocket> connectStream(String sessionId) {
    final base = Uri.parse(config.normalizedUrl);
    final wsScheme = base.scheme == 'https' ? 'wss' : 'ws';
    final prefix = base.path.endsWith('/')
        ? base.path.substring(0, base.path.length - 1)
        : base.path;
    final wsUri = base.replace(
      scheme: wsScheme,
      path: '$prefix/api/sessions/$sessionId/stream',
    );
    return WebSocket.connect(
      wsUri.toString(),
      headers: {'Authorization': 'Bearer ${config.token.trim()}'},
    ).timeout(const Duration(seconds: 10));
  }
}
