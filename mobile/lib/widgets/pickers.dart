import 'package:flutter/material.dart';

import '../models.dart';
import '../theme.dart';

IconData permissionModeIcon(String? modeId) {
  switch (modeId) {
    case 'auto-accept-edits':
      return Icons.edit_note_rounded;
    case 'auto':
      return Icons.verified_user_outlined;
    case 'full-access':
      return Icons.shield_outlined;
    case 'approval-required':
    default:
      return Icons.lock_outline_rounded;
  }
}

Color permissionModeColor(String? modeId) {
  if (modeId == 'full-access') return LiteCodeColors.warning;
  if (modeId == 'auto') return LiteCodeColors.success;
  if (modeId == 'auto-accept-edits') return LiteCodeColors.accentBlue;
  return LiteCodeColors.mutedForeground;
}

/// Shows a searchable, provider-grouped Model Picker bottom sheet.
Future<PickerModel?> showModelPickerSheet(
  BuildContext context, {
  required List<PickerModel> models,
  required String? selectedModelId,
}) {
  return showModalBottomSheet<PickerModel>(
    context: context,
    isScrollControlled: true,
    builder: (ctx) {
      String query = '';
      return StatefulBuilder(
        builder: (ctx, setSheetState) {
          final q = query.trim().toLowerCase();
          final filtered = q.isEmpty
              ? models
              : models
                  .where((m) =>
                      m.name.toLowerCase().contains(q) ||
                      m.group.toLowerCase().contains(q) ||
                      m.rawModelId.toLowerCase().contains(q))
                  .toList();

          final grouped = <String, List<PickerModel>>{};
          for (final m in filtered) {
            grouped.putIfAbsent(m.group, () => []).add(m);
          }

          return DraggableScrollableSheet(
            expand: false,
            initialChildSize: 0.7,
            minChildSize: 0.45,
            maxChildSize: 0.9,
            builder: (ctx, scrollCtrl) {
              return Column(
                children: [
                  const SizedBox(height: 10),
                  Container(
                    width: 36,
                    height: 4,
                    decoration: BoxDecoration(
                      color: LiteCodeColors.inputBorder,
                      borderRadius: BorderRadius.circular(999),
                    ),
                  ),
                  Padding(
                    padding: const EdgeInsets.fromLTRB(16, 14, 16, 10),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        const Text(
                          'Select Model',
                          style: TextStyle(
                            color: LiteCodeColors.foreground,
                            fontSize: 16,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                        const SizedBox(height: 10),
                        TextField(
                          onChanged: (v) => setSheetState(() => query = v),
                          decoration: const InputDecoration(
                            hintText: 'Search models or providers...',
                            prefixIcon: Icon(Icons.search_rounded, size: 18),
                            isDense: true,
                            contentPadding: EdgeInsets.symmetric(
                              horizontal: 12,
                              vertical: 10,
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const Divider(height: 1),
                  Expanded(
                    child: grouped.isEmpty
                        ? const Center(
                            child: Text(
                              'No matching models',
                              style: TextStyle(
                                color: LiteCodeColors.mutedForeground,
                                fontSize: 13,
                              ),
                            ),
                          )
                        : ListView(
                            controller: scrollCtrl,
                            padding: const EdgeInsets.fromLTRB(12, 8, 12, 24),
                            children: [
                              for (final entry in grouped.entries) ...[
                                Padding(
                                  padding:
                                      const EdgeInsets.fromLTRB(8, 10, 8, 6),
                                  child: Text(
                                    entry.key.toUpperCase(),
                                    style: const TextStyle(
                                      fontSize: 10.5,
                                      fontWeight: FontWeight.w600,
                                      letterSpacing: 0.8,
                                      color: LiteCodeColors.mutedForeground,
                                    ),
                                  ),
                                ),
                                for (final m in entry.value)
                                  _ModelOptionTile(
                                    model: m,
                                    selected: m.id == selectedModelId ||
                                        (m.rawModelId.isNotEmpty &&
                                            m.rawModelId == selectedModelId),
                                    onTap: () => Navigator.of(ctx).pop(m),
                                  ),
                              ],
                            ],
                          ),
                  ),
                ],
              );
            },
          );
        },
      );
    },
  );
}

class _ModelOptionTile extends StatelessWidget {
  final PickerModel model;
  final bool selected;
  final VoidCallback onTap;

  const _ModelOptionTile({
    required this.model,
    required this.selected,
    required this.onTap,
  });

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Material(
        color: selected ? LiteCodeColors.secondary : Colors.transparent,
        borderRadius: BorderRadius.circular(10),
        child: InkWell(
          borderRadius: BorderRadius.circular(10),
          onTap: onTap,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
            child: Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        model.name,
                        style: TextStyle(
                          color: LiteCodeColors.foreground,
                          fontSize: 13.5,
                          fontWeight:
                              selected ? FontWeight.w600 : FontWeight.w500,
                        ),
                      ),
                      if ((model.description ?? '').isNotEmpty) ...[
                        const SizedBox(height: 2),
                        Text(
                          model.description!,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(
                            color: LiteCodeColors.mutedForeground,
                            fontSize: 11.5,
                          ),
                        ),
                      ],
                    ],
                  ),
                ),
                if (selected)
                  const Icon(
                    Icons.check_rounded,
                    size: 18,
                    color: LiteCodeColors.accentBlue,
                  ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// Shows the 4-option Permission Mode bottom sheet matching desktop `PermissionPickerPopover`.
Future<String?> showPermissionModeSheet(
  BuildContext context, {
  required String currentMode,
}) {
  return showModalBottomSheet<String>(
    context: context,
    builder: (ctx) {
      return SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 10, 16, 20),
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
                'Permission Mode',
                style: TextStyle(
                  color: LiteCodeColors.foreground,
                  fontSize: 16,
                  fontWeight: FontWeight.w600,
                ),
              ),
              const SizedBox(height: 12),
              for (final opt in kPermissionModes)
                Padding(
                  padding: const EdgeInsets.only(bottom: 6),
                  child: Material(
                    color: opt.id == currentMode
                        ? LiteCodeColors.secondary
                        : LiteCodeColors.card,
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(11),
                      side: BorderSide(
                        color: opt.id == currentMode
                            ? (opt.id == 'full-access'
                                ? LiteCodeColors.warning.withValues(alpha: 0.45)
                                : LiteCodeColors.accentBlue
                                    .withValues(alpha: 0.45))
                            : LiteCodeColors.border,
                      ),
                    ),
                    child: InkWell(
                      borderRadius: BorderRadius.circular(11),
                      onTap: () => Navigator.of(ctx).pop(opt.id),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 12,
                          vertical: 11,
                        ),
                        child: Row(
                          children: [
                            Icon(
                              permissionModeIcon(opt.id),
                              size: 18,
                              color: permissionModeColor(opt.id),
                            ),
                            const SizedBox(width: 12),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(
                                    opt.label,
                                    style: const TextStyle(
                                      color: LiteCodeColors.foreground,
                                      fontSize: 13.5,
                                      fontWeight: FontWeight.w600,
                                    ),
                                  ),
                                  const SizedBox(height: 2),
                                  Text(
                                    opt.description,
                                    style: const TextStyle(
                                      color: LiteCodeColors.mutedForeground,
                                      fontSize: 12,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                            if (opt.id == currentMode)
                              const Icon(
                                Icons.check_rounded,
                                size: 18,
                                color: LiteCodeColors.accentBlue,
                              ),
                          ],
                        ),
                      ),
                    ),
                  ),
                ),
            ],
          ),
        ),
      );
    },
  );
}
