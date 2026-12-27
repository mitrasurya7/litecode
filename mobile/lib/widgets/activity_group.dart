import 'package:flutter/material.dart';

import '../theme.dart';

enum ToolCategory { command, read, edit, other }

final _readToolRe =
    RegExp(r'^(read|view|open|inspect|get_file|read_file)\b', caseSensitive: false);
final _editToolRe = RegExp(
  r'^(edit|write|create|patch|replace|delete|update|modify|edit_file|write_file)\b',
  caseSensitive: false,
);
final _cmdToolRe = RegExp(
  r'^(run|ran|bash|shell|exec|command|terminal|grep|find|ls|cat|git|go |npm |pnpm |yarn |node |python |curl )',
  caseSensitive: false,
);

ToolCategory classifyTool(String title) {
  final t = title.trim();
  if (_readToolRe.hasMatch(t)) return ToolCategory.read;
  if (_editToolRe.hasMatch(t)) return ToolCategory.edit;
  if (_cmdToolRe.hasMatch(t)) return ToolCategory.command;
  return ToolCategory.other;
}

class ActivityStep {
  final String key;
  final String kind; // 'thought' | 'tool' | 'permission'
  final String title;
  final String text;
  final String? status;

  const ActivityStep({
    required this.key,
    required this.kind,
    required this.title,
    required this.text,
    this.status,
  });
}

/// Summarizes a grouped sequence of thinking, tool calls, and resolved
/// permissions using the same phrasing as `web/src/features/AcpChatPanel.tsx`.
String summarizeActivity(List<ActivityStep> steps) {
  var commands = 0;
  var edits = 0;
  var others = 0;
  var thoughts = 0;

  for (final step in steps) {
    if (step.kind == 'thought') {
      thoughts++;
      continue;
    }
    if (step.kind == 'permission') {
      continue;
    }
    switch (classifyTool(step.title)) {
      case ToolCategory.command:
        commands++;
        break;
      case ToolCategory.edit:
        edits++;
        break;
      case ToolCategory.read:
      case ToolCategory.other:
        others++;
        break;
    }
  }

  final parts = <String>[];
  if (commands > 0) {
    parts.add('Ran $commands ${commands == 1 ? 'command' : 'commands'}');
  }
  if (edits > 0) {
    parts.add('changed $edits ${edits == 1 ? 'file' : 'files'}');
  }
  if (others > 0) {
    parts.add('performed $others other ${others == 1 ? 'action' : 'actions'}');
  }

  if (parts.isEmpty) {
    if (thoughts == 0) return 'No tool activity';
    return thoughts == 1 ? 'Thought for 1 step' : 'Thought for $thoughts steps';
  }
  if (parts.length == 1) {
    final s = parts.first;
    return s[0].toUpperCase() + s.substring(1);
  }
  if (parts.length == 2) {
    return '${parts[0]} and ${parts[1]}';
  }
  return '${parts.sublist(0, parts.length - 1).join(', ')}, and ${parts.last}';
}

class ChatDisplayBlock<T> {
  final T? single;
  final String? groupKey;
  final List<ActivityStep>? activitySteps;

  const ChatDisplayBlock.single(this.single)
      : groupKey = null,
        activitySteps = null;

  const ChatDisplayBlock.activity({
    required String key,
    required List<ActivityStep> steps,
  })  : single = null,
        groupKey = key,
        activitySteps = steps;

  bool get isActivity => activitySteps != null;
}

/// Collapses consecutive `thought`, `tool`, and resolved `permission` items
/// into compact activity groups, matching web's `groupActivity`.
List<ChatDisplayBlock<T>> groupActivityBlocks<T>(
  List<T> items, {
  required ActivityStep? Function(T item, int index) toActivityStep,
}) {
  final out = <ChatDisplayBlock<T>>[];
  List<ActivityStep>? currentGroup;

  for (var i = 0; i < items.length; i++) {
    final step = toActivityStep(items[i], i);
    if (step != null) {
      if (currentGroup != null) {
        currentGroup.add(step);
      } else {
        currentGroup = [step];
        out.add(ChatDisplayBlock.activity(
          key: 'activity-${step.key}',
          steps: currentGroup,
        ));
      }
    } else {
      currentGroup = null;
      out.add(ChatDisplayBlock.single(items[i]));
    }
  }
  return out;
}

/// Collapsible process/activity card mirroring web's `ActivityGroup`.
class ActivityGroupCard extends StatefulWidget {
  final List<ActivityStep> steps;
  final bool isLive;

  const ActivityGroupCard({
    super.key,
    required this.steps,
    required this.isLive,
  });

  @override
  State<ActivityGroupCard> createState() => _ActivityGroupCardState();
}

class _ActivityGroupCardState extends State<ActivityGroupCard> {
  late bool _open;
  bool _userToggled = false;
  final Set<String> _expandedThoughts = {};

  @override
  void initState() {
    super.initState();
    _open = widget.isLive;
  }

  @override
  void didUpdateWidget(covariant ActivityGroupCard oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.isLive != oldWidget.isLive && !_userToggled) {
      _open = widget.isLive;
    }
  }

  @override
  Widget build(BuildContext context) {
    final summary = summarizeActivity(widget.steps);
    final stepCount = widget.steps.length;
    final headerLabel = widget.isLive ? 'Working… · $summary' : summary;

    return Container(
      margin: const EdgeInsets.only(bottom: 10),
      decoration: BoxDecoration(
        color: LiteCodeColors.sidebar,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(
          color: widget.isLive
              ? LiteCodeColors.accentBlue.withValues(alpha: 0.4)
              : LiteCodeColors.border,
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          InkWell(
            borderRadius: BorderRadius.circular(10),
            onTap: () => setState(() {
              _open = !_open;
              _userToggled = true;
            }),
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 9),
              child: Row(
                children: [
                  if (widget.isLive)
                    const SizedBox(
                      width: 13,
                      height: 13,
                      child: CircularProgressIndicator(
                        strokeWidth: 1.8,
                        color: LiteCodeColors.accentBlue,
                      ),
                    )
                  else
                    const Icon(
                      Icons.construction_rounded,
                      size: 14,
                      color: LiteCodeColors.mutedForeground,
                    ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      headerLabel,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: FontWeight.w500,
                        color: widget.isLive
                            ? LiteCodeColors.foreground
                            : LiteCodeColors.mutedForeground,
                      ),
                    ),
                  ),
                  const SizedBox(width: 6),
                  Container(
                    padding:
                        const EdgeInsets.symmetric(horizontal: 6, vertical: 1.5),
                    decoration: BoxDecoration(
                      color: LiteCodeColors.secondary,
                      borderRadius: BorderRadius.circular(999),
                    ),
                    child: Text(
                      '$stepCount',
                      style: const TextStyle(
                        fontSize: 10.5,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  ),
                  const SizedBox(width: 4),
                  Icon(
                    _open
                        ? Icons.keyboard_arrow_down_rounded
                        : Icons.keyboard_arrow_right_rounded,
                    size: 16,
                    color: LiteCodeColors.mutedForeground,
                  ),
                ],
              ),
            ),
          ),
          if (_open && widget.steps.isNotEmpty) ...[
            const Divider(height: 1, color: LiteCodeColors.border),
            ConstrainedBox(
              constraints: const BoxConstraints(maxHeight: 260),
              child: ListView.separated(
                shrinkWrap: true,
                padding: const EdgeInsets.fromLTRB(10, 6, 10, 8),
                itemCount: widget.steps.length,
                separatorBuilder: (_, __) => const SizedBox(height: 4),
                itemBuilder: (_, idx) => _buildStepRow(widget.steps[idx]),
              ),
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildStepRow(ActivityStep step) {
    if (step.kind == 'thought') {
      final expanded = _expandedThoughts.contains(step.key);
      final oneLine = step.text.replaceAll(RegExp(r'\s+'), ' ').trim();
      return InkWell(
        borderRadius: BorderRadius.circular(6),
        onTap: () => setState(() {
          if (expanded) {
            _expandedThoughts.remove(step.key);
          } else {
            _expandedThoughts.add(step.key);
          }
        }),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 3),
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
                  const SizedBox(width: 7),
                  Expanded(
                    child: Text(
                      oneLine.isEmpty ? 'Thinking…' : oneLine,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        fontSize: 11.5,
                        color: LiteCodeColors.mutedForeground,
                      ),
                    ),
                  ),
                  Icon(
                    expanded
                        ? Icons.expand_less_rounded
                        : Icons.expand_more_rounded,
                    size: 14,
                    color: LiteCodeColors.mutedForeground,
                  ),
                ],
              ),
              if (expanded && step.text.trim().isNotEmpty)
                Container(
                  margin: const EdgeInsets.only(left: 19, top: 4, bottom: 2),
                  padding: const EdgeInsets.only(left: 8),
                  decoration: const BoxDecoration(
                    border: Border(
                      left: BorderSide(color: LiteCodeColors.border, width: 1.5),
                    ),
                  ),
                  child: SelectableText(
                    step.text,
                    style: const TextStyle(
                      fontSize: 11.5,
                      height: 1.45,
                      color: LiteCodeColors.mutedForeground,
                    ),
                  ),
                ),
            ],
          ),
        ),
      );
    }

    if (step.kind == 'permission') {
      return Padding(
        padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 3),
        child: Row(
          children: [
            const Icon(
              Icons.verified_user_outlined,
              size: 14,
              color: LiteCodeColors.success,
            ),
            const SizedBox(width: 7),
            Expanded(
              child: Text(
                step.title,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: const TextStyle(
                  fontFamily: 'monospace',
                  fontSize: 11.2,
                  color: LiteCodeColors.mutedForeground,
                ),
              ),
            ),
            if (step.status != null && step.status!.isNotEmpty) ...[
              const SizedBox(width: 6),
              Text(
                step.status!,
                style: const TextStyle(
                  fontSize: 10.5,
                  color: LiteCodeColors.success,
                ),
              ),
            ],
          ],
        ),
      );
    }

    // Tool call row
    final status = (step.status ?? '').toLowerCase();
    final isErr = status == 'failed' || status == 'error';
    final isRunning = widget.isLive &&
        (status == 'running' || status == 'in_progress' || status == 'pending');

    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 3),
      child: Row(
        children: [
          if (isRunning)
            const SizedBox(
              width: 13,
              height: 13,
              child: CircularProgressIndicator(
                strokeWidth: 1.6,
                color: LiteCodeColors.accentBlue,
              ),
            )
          else
            Icon(
              _toolIcon(step.title, isErr: isErr),
              size: 14,
              color: isErr
                  ? LiteCodeColors.destructive
                  : LiteCodeColors.mutedForeground,
            ),
          const SizedBox(width: 7),
          Expanded(
            child: Text(
              step.title,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontFamily: 'monospace',
                fontSize: 11.2,
                color: isErr
                    ? LiteCodeColors.destructive
                    : LiteCodeColors.foreground.withValues(alpha: 0.8),
              ),
            ),
          ),
        ],
      ),
    );
  }

  IconData _toolIcon(String title, {required bool isErr}) {
    if (isErr) return Icons.error_outline_rounded;
    switch (classifyTool(title)) {
      case ToolCategory.command:
        return Icons.terminal_rounded;
      case ToolCategory.read:
        return Icons.visibility_outlined;
      case ToolCategory.edit:
        return Icons.edit_note_rounded;
      case ToolCategory.other:
        return Icons.build_outlined;
    }
  }
}
