import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:litecode_mobile/device_file_picker.dart';
import 'package:litecode_mobile/models.dart';
import 'package:litecode_mobile/screens/pair_screen.dart';
import 'package:litecode_mobile/storage.dart';
import 'package:litecode_mobile/theme.dart';
import 'package:litecode_mobile/widgets/activity_group.dart';
import 'package:litecode_mobile/widgets/composer_assist.dart';

void main() {
  group('ConnectionConfig.tryParseQrPayload', () {
    test('parses valid v1 pairing payload', () {
      const raw =
          '{"v":1,"url":"https://laptop.tail1234.ts.net/","token":"abc123"}';
      final cfg = ConnectionConfig.tryParseQrPayload(raw);
      expect(cfg, isNotNull);
      expect(cfg!.normalizedUrl, 'https://laptop.tail1234.ts.net');
      expect(cfg.token, 'abc123');
    });

    test('rejects invalid or tokenless payload', () {
      expect(ConnectionConfig.tryParseQrPayload('not json'), isNull);
      expect(
        ConnectionConfig.tryParseQrPayload('{"v":1,"url":"https://a.ts.net"}'),
        isNull,
      );
    });
  });

  group('Model parsing', () {
    test('Workspace parses sub_repos', () {
      final ws = Workspace.fromJson({
        'id': 'w1',
        'name': 'Monorepo',
        'repo_path': '/home/dev/mono',
        'is_git_repo': true,
        'sub_repos': ['backend', 'mobile'],
      });
      expect(ws.subRepos, ['backend', 'mobile']);
    });

    test('Session parses repo_subpath, approval, and active states', () {
      final s = Session.fromJson({
        'id': 's1',
        'workspace_id': 'w1',
        'repo_subpath': 'mobile',
        'title': 'Fix bug',
        'branch_name': 'litecode/s1',
        'agent_command': 'agy acp --stdio',
        'model_id': 'Gemini Neon (Medium)',
        'status': 'running',
        'is_working': true,
        'pending_approval_count': 1,
        'created_at': '2026-12-26T00:00:00Z',
      });
      expect(s.repoSubpath, 'mobile');
      expect(s.modelId, 'Gemini Neon (Medium)');
      expect(s.needsApproval, isTrue);
      expect(s.isActive, isTrue);
    });

    test('ACPModelsCatalog and buildLaunchModels build provider-grouped list', () {
      final catalog = ACPModelsCatalog.fromJson({
        'models': [
          {'id': 'gemini-neon', 'name': 'Gemini Neon (Medium)'},
        ],
        'codex_models': [
          {'id': 'gpt-5-codex', 'name': 'GPT-5 Codex'},
        ],
        'provider_models': {
          'claude': [
            {'id': 'claude-sonnet', 'name': 'Claude Sonnet'},
          ],
        },
      });
      final providers = [
        ProviderInfo.fromJson({
          'id': 'agy',
          'name': 'Antigravity',
          'command': 'agy',
          'launch_cmd': 'agy acp --stdio',
          'kind': 'acp',
          'installed': true,
        }),
        ProviderInfo.fromJson({
          'id': 'claude',
          'name': 'Claude Code',
          'command': 'claude',
          'launch_cmd': 'claude -p --output-format stream-json',
          'kind': 'acp',
          'installed': true,
        }),
      ];

      final list = buildLaunchModels(catalog, providers);
      expect(list.length, 2);
      expect(list.first.providerId, 'agy');
      expect(list.first.rawModelId, 'gemini-neon');
      expect(list.last.providerId, 'claude');
      expect(list.last.rawModelId, 'claude-sonnet');
    });

    test('ACPEvent parses meta and permission_request options', () {
      final meta = ACPEvent.fromJson({
        'type': 'meta',
        'current_model': 'gemini-neon',
        'current_permission_mode': 'auto',
        'models': [
          {'id': 'gemini-neon', 'name': 'Gemini Neon'},
        ],
      });
      expect(meta.currentModel, 'gemini-neon');
      expect(meta.currentPermissionMode, 'auto');
      expect(meta.models.length, 1);

      final perm = ACPEvent.fromJson({
        'type': 'permission_request',
        'title': 'Run command',
        'text': 'go test ./...',
        'raw_id': 42,
        'options': [
          {'optionId': 'allow_once', 'name': 'Allow once', 'kind': 'allow_once'},
          {'optionId': 'reject', 'name': 'Reject', 'kind': 'reject_once'},
        ],
      });
      expect(perm.type, 'permission_request');
      expect(perm.rawId, 42);
      expect(perm.options.first.isReject, isFalse);
      expect(perm.options.last.isReject, isTrue);
    });

    test('permissionModeById resolves known and fallback modes', () {
      expect(permissionModeById('full-access').label, 'Full access');
      expect(permissionModeById('unknown').id, 'approval-required');
    });

    test('FileEntry, Skill, and BtwStreamEvent parse JSON payloads', () {
      final f = FileEntry.fromJson({
        'name': 'server.go',
        'path': 'internal/api/server.go',
        'is_dir': false,
        'size': 4200,
      });
      expect(f.path, 'internal/api/server.go');
      expect(f.size, 4200);

      final sk = Skill.fromJson({
        'id': 'code-review',
        'name': 'Code Review',
        'description': 'Review changed code',
        'scope': 'global',
        'enabled': true,
      });
      expect(sk.id, 'code-review');
      expect(sk.enabled, isTrue);

      final ev = BtwStreamEvent.fromJson({
        'chunk': 'hello',
        'done': false,
      });
      expect(ev.chunk, 'hello');
      expect(ev.done, isFalse);
    });
  });

  group('Composer assist (@mentions and /slash commands)', () {
    test('detectComposerTrigger detects / and @ at start or after whitespace', () {
      final slash = detectComposerTrigger('/us', 3);
      expect(slash, isNotNull);
      expect(slash!.kind, ComposerTriggerKind.slash);
      expect(slash.query, 'us');
      expect(slash.start, 0);

      final at = detectComposerTrigger('check @lib/main', 15);
      expect(at, isNotNull);
      expect(at!.kind, ComposerTriggerKind.at);
      expect(at.query, 'lib/main');
      expect(at.start, 6);

      // Should not trigger inside email or path
      expect(detectComposerTrigger('a@b.com', 7), isNull);
      expect(detectComposerTrigger('foo/bar', 7), isNull);
    });

    test('buildComposerSuggestions filters slash commands and @mentions', () {
      final slash = detectComposerTrigger('/us', 3)!;
      final cmds = buildComposerSuggestions(trigger: slash);
      expect(cmds.any((c) => c.label == '/usage'), isTrue);
      expect(cmds.any((c) => c.label == '/btw'), isFalse);

      final at = detectComposerTrigger('@main', 5)!;
      final items = buildComposerSuggestions(
        trigger: at,
        files: const [
          FileEntry(name: 'main.dart', path: 'lib/main.dart'),
        ],
        models: const [
          PickerModel(
            id: 'gemini-neon',
            rawModelId: 'gemini-neon',
            name: 'Gemini Neon',
            providerId: 'agy',
            group: 'Antigravity',
            launchCmd: 'agy acp --stdio',
          ),
        ],
        skills: const [
          Skill(
            id: 'diff',
            name: 'Diff',
            description: 'Custom diff skill',
            scope: 'workspace',
            enabled: false,
          ),
        ],
      );
      expect(items.first.kind, SuggestionKind.file);
      expect(items.first.insert, '@lib/main.dart ');
    });

    test('parseDelegatedModel parses switch-only and delegated task prompts', () {
      const models = [
        PickerModel(
          id: 'claude/sonnet',
          rawModelId: 'sonnet',
          name: 'Claude Sonnet',
          providerId: 'claude',
          group: 'Claude Code',
          launchCmd: 'claude -p --output-format stream-json',
        ),
      ];

      final switchOnly = parseDelegatedModel('@claude/sonnet', models);
      expect(switchOnly, isNotNull);
      expect(switchOnly!.model.id, 'claude/sonnet');
      expect(switchOnly.rest, isEmpty);

      final delegated = parseDelegatedModel('@claude/sonnet fix tests', models);
      expect(delegated, isNotNull);
      expect(delegated!.rest, 'fix tests');

      expect(parseDelegatedModel('@lib/main.dart explain', models), isNull);
    });
  });

  group('Phone attachments', () {
    test('UploadedAttachment.fromJson parses server upload response', () {
      final att = UploadedAttachment.fromJson({
        'id': 'a1b2c3',
        'name': 'shot.png',
        'filename': 'a1b2c3.png',
        'path': '/home/u/.litecode/attachments/a1b2c3.png',
        'size': 2048,
        'mime_type': 'image/png',
        'url': '/api/attachments/a1b2c3.png',
      });
      expect(att.id, 'a1b2c3');
      expect(att.name, 'shot.png');
      expect(att.path, '/home/u/.litecode/attachments/a1b2c3.png');
      expect(att.mimeType, 'image/png');
    });

    test('PickedDeviceFile.isSupportedImage checks MIME and extension', () {
      const png = PickedDeviceFile(
        path: '/tmp/a.png',
        name: 'a.png',
        mimeType: 'image/png',
        size: 100,
      );
      const fallbackExt = PickedDeviceFile(
        path: '/tmp/b.webp',
        name: 'b.webp',
        mimeType: 'application/octet-stream',
        size: 100,
      );
      const txt = PickedDeviceFile(
        path: '/tmp/c.txt',
        name: 'c.txt',
        mimeType: 'text/plain',
        size: 100,
      );
      expect(png.isSupportedImage, isTrue);
      expect(fallbackExt.isSupportedImage, isTrue);
      expect(txt.isSupportedImage, isFalse);
    });

    test('formatPromptWithAttachments formats images and fenced text files', () {
      const img = UploadedAttachment(
        id: '1',
        name: 'ui.png',
        filename: '1.png',
        path: '/tmp/1.png',
        size: 123,
        mimeType: 'image/png',
        url: '/api/attachments/1.png',
      );
      final attachments = [
        ComposerAttachment.image(img),
        ComposerAttachment.textFile(
          name: 'notes.md',
          content: 'hello\n```code```\n',
          size: 17,
        ),
      ];

      expect(
        formatPromptWithAttachments('', [ComposerAttachment.image(img)]),
        '[Attached image "ui.png": /tmp/1.png]',
      );

      final combined = formatPromptWithAttachments('check this', attachments);
      expect(combined, contains('check this\n\n[Attached image "ui.png": /tmp/1.png]'));
      expect(combined, contains('[Attached file "notes.md"]\n````\nhello\n```code```\n\n````'));
    });
  });

  group('Activity grouping', () {
    test('classifyTool categorizes commands, reads, edits, and other tools', () {
      expect(classifyTool('run flutter test'), ToolCategory.command);
      expect(classifyTool('git status'), ToolCategory.command);
      expect(classifyTool('read_file lib/main.dart'), ToolCategory.read);
      expect(classifyTool('edit_file lib/main.dart'), ToolCategory.edit);
      expect(classifyTool('search_web query'), ToolCategory.other);
    });

    test('summarizeActivity mirrors web phrasing', () {
      expect(
        summarizeActivity(const [
          ActivityStep(key: 't1', kind: 'thought', title: '', text: 'plan'),
          ActivityStep(key: 't2', kind: 'thought', title: '', text: 'more'),
        ]),
        'Thought for 2 steps',
      );
      expect(
        summarizeActivity(const [
          ActivityStep(key: 'c1', kind: 'tool', title: 'run tests', text: ''),
          ActivityStep(key: 'e1', kind: 'tool', title: 'edit_file a.dart', text: ''),
          ActivityStep(key: 'e2', kind: 'tool', title: 'write_file b.dart', text: ''),
          ActivityStep(key: 'r1', kind: 'tool', title: 'read_file c.dart', text: ''),
        ]),
        'Ran 1 command, changed 2 files, and performed 1 other action',
      );
    });

    test('groupActivityBlocks merges consecutive process steps and keeps pending permissions separate', () {
      final raw = [
        ('user', 'fix bug', false),
        ('thought', 'checking', false),
        ('tool', 'read_file main.dart', false),
        ('permission', 'Run command', true), // resolved -> grouped
        ('permission', 'Delete file', false), // pending -> separate card
        ('tool', 'edit_file main.dart', false),
        ('assistant', 'Done!', false),
      ];

      final blocks = groupActivityBlocks(
        raw,
        toActivityStep: (item, i) {
          final (kind, title, resolved) = item;
          if (kind == 'thought' || kind == 'tool' || (kind == 'permission' && resolved)) {
            return ActivityStep(
              key: '$kind-$i',
              kind: kind,
              title: title,
              text: title,
              status: resolved ? 'Allowed' : 'completed',
            );
          }
          return null;
        },
      );

      expect(blocks.length, 5);
      expect(blocks[0].isActivity, isFalse); // user
      expect(blocks[1].isActivity, isTrue); // thought + tool + resolved perm
      expect(blocks[1].activitySteps!.length, 3);
      expect(blocks[2].isActivity, isFalse); // pending permission
      expect(blocks[3].isActivity, isTrue); // tool after permission
      expect(blocks[3].activitySteps!.length, 1);
      expect(blocks[4].isActivity, isFalse); // assistant
    });
  });

  testWidgets('PairScreen validates invalid URL before connecting',
      (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: buildLiteCodeTheme(),
        home: PairScreen(
          storage: const ConnectionStorage(),
          onConnected: (_) {},
        ),
      ),
    );

    expect(find.text('Connect to LiteCode'), findsOneWidget);
    expect(find.text('Scan Pairing QR'), findsOneWidget);

    await tester.tap(find.text('Connect'));
    await tester.pump();

    expect(find.textContaining('valid http:// or https://'), findsOneWidget);
  });
}
