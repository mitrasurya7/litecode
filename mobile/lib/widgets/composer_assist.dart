import 'package:flutter/material.dart';

import '../models.dart';
import '../theme.dart';
import 'markdown_text.dart';

enum ComposerTriggerKind { slash, at }

class ComposerTrigger {
  final ComposerTriggerKind kind;
  final String query;
  final int start;
  final int end;

  const ComposerTrigger({
    required this.kind,
    required this.query,
    required this.start,
    required this.end,
  });
}

enum SuggestionKind { command, model, skill, file }

class ComposerSuggestion {
  final String key;
  final String label;
  final String hint;
  final String insert;
  final SuggestionKind kind;
  final String? badge;

  const ComposerSuggestion({
    required this.key,
    required this.label,
    required this.hint,
    required this.insert,
    required this.kind,
    this.badge,
  });
}

/// Slash commands matching `web/src/components/Composer.tsx`.
const List<ComposerSuggestion> kSlashCommands = [
  ComposerSuggestion(
    key: '/btw',
    label: '/btw',
    hint: 'Ephemeral sidechat — ask without interrupting or polluting context',
    insert: '/btw ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/plan',
    label: '/plan',
    hint: 'Propose a step-by-step plan before editing',
    insert: '/plan ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/goal',
    label: '/goal',
    hint: 'Run thoroughly until the goal is fully achieved',
    insert: '/goal ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/compact',
    label: '/compact',
    hint: 'Compact or summarize conversation context',
    insert: '/compact ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/review',
    label: '/review',
    hint: 'Review changes and surface bugs or risks',
    insert: '/review ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/browser',
    label: '/browser',
    hint: 'Web browsing or UI inspection task',
    insert: '/browser ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/schedule',
    label: '/schedule',
    hint: 'Run a task on a schedule or timer',
    insert: '/schedule ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/teamwork',
    label: '/teamwork',
    hint: 'Coordinate multiple agents on a large task',
    insert: '/teamwork ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/boost',
    label: '/boost',
    hint: 'Deep reasoning and rigorous verification',
    insert: '/boost ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/learn',
    label: '/learn',
    hint: 'Persist a convention or correction for later',
    insert: '/learn ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/usage',
    label: '/usage',
    hint: 'Show token/model usage and quota info',
    insert: '/usage ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/grill-me',
    label: '/grill-me',
    hint: 'Align on design decisions via quick Q&A',
    insert: '/grill-me ',
    kind: SuggestionKind.command,
  ),
  ComposerSuggestion(
    key: '/help',
    label: '/help',
    hint: 'Show available commands and tips',
    insert: '/help ',
    kind: SuggestionKind.command,
  ),
];

const List<ComposerSuggestion> kContextMentions = [
  ComposerSuggestion(
    key: '@ctx:diff',
    label: '@diff',
    hint: 'Context — current uncommitted diff',
    insert: '@diff ',
    kind: SuggestionKind.skill,
    badge: 'Context',
  ),
  ComposerSuggestion(
    key: '@ctx:branch',
    label: '@branch',
    hint: 'Context — active worktree branch',
    insert: '@branch ',
    kind: SuggestionKind.skill,
    badge: 'Context',
  ),
  ComposerSuggestion(
    key: '@ctx:terminal',
    label: '@terminal',
    hint: 'Context — recent terminal output',
    insert: '@terminal ',
    kind: SuggestionKind.skill,
    badge: 'Context',
  ),
  ComposerSuggestion(
    key: '@ctx:docs',
    label: '@docs',
    hint: 'Context — project docs & AGENTS.md',
    insert: '@docs ',
    kind: SuggestionKind.skill,
    badge: 'Context',
  ),
];

String modelMentionToken(PickerModel model) =>
    model.id.trim().replaceAll(RegExp(r'\s+'), '-');

class DelegatedModelMatch {
  final PickerModel model;
  final String rest;

  const DelegatedModelMatch({required this.model, required this.rest});
}

/// Parses a leading `@model [task]` prompt to switch models or delegate a subagent.
DelegatedModelMatch? parseDelegatedModel(
  String rawPrompt,
  List<PickerModel> models,
) {
  final m = RegExp(r'^\s*@([^\s]+)(?:\s+([\s\S]*))?$').firstMatch(rawPrompt);
  if (m == null) return null;
  final token = m.group(1)!.toLowerCase();
  for (final model in models) {
    if (!model.installed) continue;
    final mention = modelMentionToken(model).toLowerCase();
    final raw = model.rawModelId.toLowerCase();
    if (mention == token || (raw.isNotEmpty && raw == token)) {
      return DelegatedModelMatch(
        model: model,
        rest: (m.group(2) ?? '').trim(),
      );
    }
  }
  return null;
}

/// Detects an active `/` or `@` trigger immediately before [cursor].
ComposerTrigger? detectComposerTrigger(String text, int cursor) {
  final safeCursor = cursor.clamp(0, text.length);
  final before = text.substring(0, safeCursor);
  final m = RegExp(r'(^|\s)(?:(/)([^\s/@]*)|(@)([^\s@]*))$').firstMatch(before);
  if (m == null) return null;
  final isSlash = m.group(2) != null;
  final query = (isSlash ? m.group(3) : m.group(5)) ?? '';
  final start = before.length - 1 - query.length;
  return ComposerTrigger(
    kind: isSlash ? ComposerTriggerKind.slash : ComposerTriggerKind.at,
    query: query,
    start: start,
    end: safeCursor,
  );
}

List<ComposerSuggestion> buildComposerSuggestions({
  required ComposerTrigger trigger,
  List<PickerModel> models = const [],
  List<Skill> skills = const [],
  List<FileEntry> files = const [],
  bool delegatesSubagent = true,
}) {
  final q = trigger.query.toLowerCase();
  if (trigger.kind == ComposerTriggerKind.slash) {
    return kSlashCommands
        .where(
          (c) =>
              q.isEmpty ||
              c.label.toLowerCase().contains(q) ||
              c.hint.toLowerCase().contains(q),
        )
        .toList();
  }

  final installedSkillIds = skills.map((s) => s.id.toLowerCase()).toSet();

  final modelItems = models
      .where((m) => m.installed)
      .where((m) {
        if (q.isEmpty) return true;
        final token = modelMentionToken(m).toLowerCase();
        return token.contains(q) ||
            m.name.toLowerCase().contains(q) ||
            m.group.toLowerCase().contains(q) ||
            m.providerId.toLowerCase().contains(q) ||
            (m.description?.toLowerCase().contains(q) ?? false);
      })
      .take(10)
      .map((m) {
        final token = modelMentionToken(m);
        return ComposerSuggestion(
          key: 'model:${m.id}',
          label: '@$token',
          hint: delegatesSubagent ? '${m.name} · switch or delegate' : m.name,
          insert: '@$token ',
          kind: SuggestionKind.model,
          badge: m.group.isNotEmpty ? m.group : m.providerId,
        );
      })
      .toList();

  final skillItems = skills
      .where(
        (s) =>
            q.isEmpty ||
            s.id.toLowerCase().contains(q) ||
            s.name.toLowerCase().contains(q) ||
            s.description.toLowerCase().contains(q),
      )
      .map((s) => ComposerSuggestion(
            key: 'skill:${s.scope}:${s.id}',
            label: '@${s.id}',
            hint: s.description.isNotEmpty
                ? s.description
                : '${s.scope == 'workspace' ? 'Project' : 'Global'} skill',
            insert: '@${s.id} ',
            kind: SuggestionKind.skill,
            badge: s.enabled
                ? 'Active'
                : (s.scope == 'workspace' ? 'Project' : 'Global'),
          ))
      .toList();

  final ctxItems = kContextMentions.where((c) {
    final id = c.label.replaceFirst(RegExp(r'^@'), '').toLowerCase();
    if (installedSkillIds.contains(id)) return false;
    return q.isEmpty ||
        c.label.toLowerCase().contains(q) ||
        c.hint.toLowerCase().contains(q);
  }).toList();

  final fileItems = files
      .map((f) => ComposerSuggestion(
            key: 'file:${f.path}',
            label: f.path,
            hint: f.isDir ? 'Folder' : 'File',
            insert: '@${f.path} ',
            kind: SuggestionKind.file,
          ))
      .toList();

  return [...fileItems, ...modelItems, ...skillItems, ...ctxItems];
}

class ComposerSuggestionTray extends StatelessWidget {
  final ComposerTrigger trigger;
  final List<ComposerSuggestion> suggestions;
  final bool searchingFiles;
  final ValueChanged<ComposerSuggestion> onSelect;
  final VoidCallback onDismiss;

  const ComposerSuggestionTray({
    super.key,
    required this.trigger,
    required this.suggestions,
    required this.searchingFiles,
    required this.onSelect,
    required this.onDismiss,
  });

  @override
  Widget build(BuildContext context) {
    final isSlash = trigger.kind == ComposerTriggerKind.slash;
    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      constraints: const BoxConstraints(maxHeight: 220),
      decoration: BoxDecoration(
        color: LiteCodeColors.popover,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: LiteCodeColors.inputBorder),
        boxShadow: [
          BoxShadow(
            color: Colors.black.withValues(alpha: 0.45),
            blurRadius: 16,
            offset: const Offset(0, -4),
          ),
        ],
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 7, 8, 6),
            child: Row(
              children: [
                Icon(
                  isSlash ? Icons.terminal_rounded : Icons.alternate_email_rounded,
                  size: 13,
                  color: LiteCodeColors.accentBlue,
                ),
                const SizedBox(width: 6),
                Text(
                  isSlash ? 'Slash commands' : 'Files, models & skills',
                  style: const TextStyle(
                    fontSize: 11,
                    fontWeight: FontWeight.w600,
                    color: LiteCodeColors.mutedForeground,
                  ),
                ),
                if (searchingFiles) ...[
                  const SizedBox(width: 8),
                  const SizedBox(
                    width: 10,
                    height: 10,
                    child: CircularProgressIndicator(
                      strokeWidth: 1.6,
                      color: LiteCodeColors.accentBlue,
                    ),
                  ),
                ],
                const Spacer(),
                InkWell(
                  onTap: onDismiss,
                  borderRadius: BorderRadius.circular(6),
                  child: const Padding(
                    padding: EdgeInsets.all(4),
                    child: Icon(
                      Icons.close_rounded,
                      size: 14,
                      color: LiteCodeColors.mutedForeground,
                    ),
                  ),
                ),
              ],
            ),
          ),
          const Divider(height: 1),
          if (suggestions.isEmpty)
            Padding(
              padding: const EdgeInsets.all(14),
              child: Text(
                searchingFiles
                    ? 'Searching files...'
                    : 'No matching ${isSlash ? 'commands' : 'files, models, or skills'}',
                style: const TextStyle(
                  fontSize: 12,
                  color: LiteCodeColors.mutedForeground,
                ),
              ),
            )
          else
            Flexible(
              child: ListView.separated(
                shrinkWrap: true,
                padding: const EdgeInsets.symmetric(vertical: 4),
                itemCount: suggestions.length,
                separatorBuilder: (_, __) => const Divider(
                  height: 1,
                  indent: 38,
                  color: LiteCodeColors.border,
                ),
                itemBuilder: (_, i) {
                  final item = suggestions[i];
                  return _SuggestionRow(
                    item: item,
                    onTap: () => onSelect(item),
                  );
                },
              ),
            ),
        ],
      ),
    );
  }
}

class _SuggestionRow extends StatelessWidget {
  final ComposerSuggestion item;
  final VoidCallback onTap;

  const _SuggestionRow({required this.item, required this.onTap});

  IconData _icon() {
    switch (item.kind) {
      case SuggestionKind.command:
        return Icons.terminal_rounded;
      case SuggestionKind.model:
        return Icons.auto_awesome_rounded;
      case SuggestionKind.skill:
        return Icons.bolt_rounded;
      case SuggestionKind.file:
        return Icons.description_outlined;
    }
  }

  Color _iconColor() {
    switch (item.kind) {
      case SuggestionKind.command:
        return LiteCodeColors.accentBlue;
      case SuggestionKind.model:
        return LiteCodeColors.warning;
      case SuggestionKind.skill:
        return LiteCodeColors.success;
      case SuggestionKind.file:
        return LiteCodeColors.mutedForeground;
    }
  }

  @override
  Widget build(BuildContext context) {
    return InkWell(
      onTap: onTap,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        child: Row(
          children: [
            Icon(_icon(), size: 15, color: _iconColor()),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Flexible(
                        child: Text(
                          item.label,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontFamily: item.kind == SuggestionKind.file ||
                                    item.kind == SuggestionKind.command
                                ? 'monospace'
                                : null,
                            fontSize: 12.5,
                            fontWeight: FontWeight.w600,
                            color: LiteCodeColors.foreground,
                          ),
                        ),
                      ),
                      if (item.badge != null && item.badge!.isNotEmpty) ...[
                        const SizedBox(width: 6),
                        Container(
                          padding: const EdgeInsets.symmetric(
                            horizontal: 5,
                            vertical: 1,
                          ),
                          decoration: BoxDecoration(
                            color: LiteCodeColors.secondary,
                            borderRadius: BorderRadius.circular(4),
                            border: Border.all(color: LiteCodeColors.border),
                          ),
                          child: Text(
                            item.badge!,
                            style: const TextStyle(
                              fontSize: 9.5,
                              color: LiteCodeColors.mutedForeground,
                            ),
                          ),
                        ),
                      ],
                    ],
                  ),
                  if (item.hint.isNotEmpty) ...[
                    const SizedBox(height: 1),
                    Text(
                      item.hint,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        fontSize: 11,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class BtwTurn {
  final String id;
  final String role; // 'user' | 'assistant'
  String text;
  bool streaming;
  bool error;

  BtwTurn({
    required this.id,
    required this.role,
    required this.text,
    this.streaming = false,
    this.error = false,
  });
}

class BtwSidechatPanel extends StatefulWidget {
  final List<BtwTurn> messages;
  final bool loading;
  final ValueChanged<String> onAsk;
  final VoidCallback onStop;
  final VoidCallback onClear;
  final VoidCallback onClose;

  const BtwSidechatPanel({
    super.key,
    required this.messages,
    required this.loading,
    required this.onAsk,
    required this.onStop,
    required this.onClear,
    required this.onClose,
  });

  @override
  State<BtwSidechatPanel> createState() => _BtwSidechatPanelState();
}

class _BtwSidechatPanelState extends State<BtwSidechatPanel> {
  final _draftCtrl = TextEditingController();
  final _scrollCtrl = ScrollController();
  bool _collapsed = false;

  @override
  void didUpdateWidget(covariant BtwSidechatPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!_collapsed &&
        (widget.messages.length != oldWidget.messages.length ||
            widget.loading)) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (_scrollCtrl.hasClients) {
          _scrollCtrl.jumpTo(_scrollCtrl.position.maxScrollExtent);
        }
      });
    }
  }

  @override
  void dispose() {
    _draftCtrl.dispose();
    _scrollCtrl.dispose();
    super.dispose();
  }

  void _submit() {
    final q = _draftCtrl.text
        .trim()
        .replaceFirst(RegExp(r'^\/btw\s+', caseSensitive: false), '');
    if (q.isEmpty || widget.loading) return;
    _draftCtrl.clear();
    widget.onAsk(q);
  }

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      decoration: BoxDecoration(
        color: LiteCodeColors.card,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(
          color: LiteCodeColors.accentBlue.withValues(alpha: 0.35),
        ),
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          // Header
          Container(
            padding: const EdgeInsets.fromLTRB(10, 6, 6, 6),
            decoration: BoxDecoration(
              color: LiteCodeColors.accentBlue.withValues(alpha: 0.08),
              borderRadius: BorderRadius.vertical(
                top: const Radius.circular(11),
                bottom: _collapsed ? const Radius.circular(11) : Radius.zero,
              ),
              border: _collapsed
                  ? null
                  : const Border(
                      bottom: BorderSide(color: LiteCodeColors.border),
                    ),
            ),
            child: Row(
              children: [
                Container(
                  padding:
                      const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                  decoration: BoxDecoration(
                    color: LiteCodeColors.accentBlue.withValues(alpha: 0.16),
                    borderRadius: BorderRadius.circular(5),
                  ),
                  child: const Text(
                    '/btw',
                    style: TextStyle(
                      fontFamily: 'monospace',
                      fontSize: 10.5,
                      fontWeight: FontWeight.w700,
                      color: LiteCodeColors.accentBlue,
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                const Expanded(
                  child: Text(
                    'Sidechat · ephemeral',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 11.5,
                      color: LiteCodeColors.mutedForeground,
                    ),
                  ),
                ),
                if (widget.loading)
                  const Padding(
                    padding: EdgeInsets.only(right: 6),
                    child: SizedBox(
                      width: 12,
                      height: 12,
                      child: CircularProgressIndicator(
                        strokeWidth: 1.8,
                        color: LiteCodeColors.accentBlue,
                      ),
                    ),
                  ),
                if (widget.messages.isNotEmpty)
                  IconButton(
                    tooltip: 'Clear sidechat',
                    icon: const Icon(Icons.delete_outline_rounded, size: 16),
                    color: LiteCodeColors.mutedForeground,
                    visualDensity: VisualDensity.compact,
                    constraints:
                        const BoxConstraints(minWidth: 28, minHeight: 28),
                    padding: EdgeInsets.zero,
                    onPressed: widget.loading ? null : widget.onClear,
                  ),
                IconButton(
                  tooltip: _collapsed ? 'Expand' : 'Collapse',
                  icon: Icon(
                    _collapsed
                        ? Icons.keyboard_arrow_up_rounded
                        : Icons.keyboard_arrow_down_rounded,
                    size: 18,
                  ),
                  color: LiteCodeColors.mutedForeground,
                  visualDensity: VisualDensity.compact,
                  constraints:
                      const BoxConstraints(minWidth: 28, minHeight: 28),
                  padding: EdgeInsets.zero,
                  onPressed: () => setState(() => _collapsed = !_collapsed),
                ),
                IconButton(
                  tooltip: 'Close sidechat',
                  icon: const Icon(Icons.close_rounded, size: 16),
                  color: LiteCodeColors.mutedForeground,
                  visualDensity: VisualDensity.compact,
                  constraints:
                      const BoxConstraints(minWidth: 28, minHeight: 28),
                  padding: EdgeInsets.zero,
                  onPressed: widget.onClose,
                ),
              ],
            ),
          ),
          if (!_collapsed) ...[
            ConstrainedBox(
              constraints: const BoxConstraints(maxHeight: 210),
              child: widget.messages.isEmpty
                  ? const Padding(
                      padding: EdgeInsets.all(12),
                      child: Text(
                        "Ask a quick side question using this thread's context. Tools are disabled so it won't touch files or interrupt a running task.",
                        style: TextStyle(
                          fontSize: 11.5,
                          height: 1.4,
                          color: LiteCodeColors.mutedForeground,
                        ),
                      ),
                    )
                  : ListView.separated(
                      controller: _scrollCtrl,
                      shrinkWrap: true,
                      padding: const EdgeInsets.all(10),
                      itemCount: widget.messages.length,
                      separatorBuilder: (_, __) => const SizedBox(height: 8),
                      itemBuilder: (_, i) {
                        final m = widget.messages[i];
                        if (m.role == 'user') {
                          return Align(
                            alignment: Alignment.centerRight,
                            child: Container(
                              padding: const EdgeInsets.symmetric(
                                horizontal: 10,
                                vertical: 6,
                              ),
                              decoration: BoxDecoration(
                                color: LiteCodeColors.secondary,
                                borderRadius: BorderRadius.circular(10),
                              ),
                              child: Text(
                                m.text,
                                style: const TextStyle(
                                  fontSize: 12.5,
                                  color: LiteCodeColors.foreground,
                                ),
                              ),
                            ),
                          );
                        }
                        if (m.error) {
                          return Container(
                            padding: const EdgeInsets.all(8),
                            decoration: BoxDecoration(
                              color: LiteCodeColors.destructive
                                  .withValues(alpha: 0.12),
                              borderRadius: BorderRadius.circular(8),
                              border: Border.all(
                                color: LiteCodeColors.destructive
                                    .withValues(alpha: 0.35),
                              ),
                            ),
                            child: Text(
                              m.text,
                              style: const TextStyle(
                                fontSize: 12,
                                color: LiteCodeColors.destructive,
                              ),
                            ),
                          );
                        }
                        if (m.text.isEmpty && m.streaming) {
                          return const Text(
                            'Thinking...',
                            style: TextStyle(
                              fontSize: 12,
                              fontStyle: FontStyle.italic,
                              color: LiteCodeColors.mutedForeground,
                            ),
                          );
                        }
                        return MarkdownText(
                          data: m.text,
                          baseStyle: const TextStyle(
                            fontSize: 12.5,
                            height: 1.45,
                            color: LiteCodeColors.foreground,
                          ),
                        );
                      },
                    ),
            ),
            const Divider(height: 1),
            Padding(
              padding: const EdgeInsets.fromLTRB(10, 6, 8, 6),
              child: Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _draftCtrl,
                      enabled: !widget.loading,
                      textInputAction: TextInputAction.send,
                      onSubmitted: (_) => _submit(),
                      style: const TextStyle(fontSize: 12.5),
                      decoration: const InputDecoration(
                        hintText: 'Ask a follow-up in /btw...',
                        isDense: true,
                        filled: false,
                        border: InputBorder.none,
                        enabledBorder: InputBorder.none,
                        focusedBorder: InputBorder.none,
                        contentPadding: EdgeInsets.symmetric(vertical: 6),
                      ),
                    ),
                  ),
                  const SizedBox(width: 6),
                  if (widget.loading)
                    IconButton(
                      tooltip: 'Stop',
                      icon: const Icon(Icons.stop_rounded, size: 16),
                      color: LiteCodeColors.destructive,
                      visualDensity: VisualDensity.compact,
                      constraints:
                          const BoxConstraints(minWidth: 30, minHeight: 30),
                      padding: EdgeInsets.zero,
                      onPressed: widget.onStop,
                    )
                  else
                    IconButton(
                      tooltip: 'Send /btw',
                      icon: const Icon(Icons.arrow_upward_rounded, size: 16),
                      color: LiteCodeColors.accentBlue,
                      visualDensity: VisualDensity.compact,
                      constraints:
                          const BoxConstraints(minWidth: 30, minHeight: 30),
                      padding: EdgeInsets.zero,
                      onPressed: _submit,
                    ),
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }
}
