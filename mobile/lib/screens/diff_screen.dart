import 'package:flutter/material.dart';

import '../api_client.dart';
import '../models.dart';
import '../theme.dart';

class DiffScreen extends StatefulWidget {
  final LiteCodeApi api;
  final Session session;

  const DiffScreen({
    super.key,
    required this.api,
    required this.session,
  });

  @override
  State<DiffScreen> createState() => _DiffScreenState();
}

class _DiffScreenState extends State<DiffScreen> {
  SessionDiff? _diff;
  bool _loading = true;
  bool _acting = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final diff = await widget.api.getSessionDiff(widget.session.id);
      if (!mounted) return;
      setState(() {
        _diff = diff;
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  Future<void> _merge() async {
    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Merge Branch'),
        content: Text('Merge "${widget.session.branchName}" into main branch?'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Merge')),
        ],
      ),
    );
    if (confirm != true || !mounted) return;

    setState(() => _acting = true);
    try {
      final msg = await widget.api.mergeSession(widget.session.id);
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(msg)));
      await _load();
    } on ApiException catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
    } finally {
      if (mounted) setState(() => _acting = false);
    }
  }

  Future<void> _createPr() async {
    final titleCtrl = TextEditingController(text: widget.session.title);
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Create Pull Request'),
        content: TextField(
          controller: titleCtrl,
          decoration: const InputDecoration(
            labelText: 'PR Title (optional)',
            border: OutlineInputBorder(),
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Create PR')),
        ],
      ),
    );
    final title = titleCtrl.text.trim();
    titleCtrl.dispose();
    if (ok != true || !mounted) return;

    setState(() => _acting = true);
    try {
      final msg = await widget.api.createPR(widget.session.id, title: title);
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(msg)));
    } on ApiException catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
    } finally {
      if (mounted) setState(() => _acting = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final diffText = _diff?.diff.trim() ?? '';
    return Scaffold(
      appBar: AppBar(
        title: Text(
          _diff?.branchName.isNotEmpty == true ? _diff!.branchName : 'Diff',
          style: const TextStyle(
            fontFamily: 'monospace',
            fontSize: 14.5,
            fontWeight: FontWeight.w600,
          ),
        ),
        actions: [
          IconButton(
            icon: const Icon(Icons.refresh_rounded, size: 20),
            onPressed: _load,
          ),
        ],
        bottom: PreferredSize(
          preferredSize: const Size.fromHeight(1),
          child: Container(height: 1, color: LiteCodeColors.border),
        ),
      ),
      bottomNavigationBar: Container(
        decoration: const BoxDecoration(
          color: LiteCodeColors.sidebar,
          border: Border(top: BorderSide(color: LiteCodeColors.border)),
        ),
        child: SafeArea(
          top: false,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
            child: Row(
              children: [
                Expanded(
                  child: OutlinedButton.icon(
                    onPressed: (_acting || _loading || _diff?.isGitRepo == false)
                        ? null
                        : _createPr,
                    icon: const Icon(Icons.call_split_rounded, size: 17),
                    label: const Text('Create PR'),
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: FilledButton.icon(
                    onPressed: (_acting || _loading || _diff?.isGitRepo == false)
                        ? null
                        : _merge,
                    icon: const Icon(Icons.merge_rounded, size: 17),
                    label: const Text('Merge'),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
      body: _loading
          ? const Center(child: CircularProgressIndicator())
          : _error != null
              ? Center(
                  child: Padding(
                    padding: const EdgeInsets.all(24),
                    child: Text(
                      _error!,
                      style: const TextStyle(color: LiteCodeColors.destructive),
                    ),
                  ),
                )
              : diffText.isEmpty
                  ? const Center(
                      child: Text(
                        'No uncommitted or branch changes.',
                        style: TextStyle(
                          color: LiteCodeColors.mutedForeground,
                          fontSize: 13,
                        ),
                      ),
                    )
                  : SingleChildScrollView(
                      padding: const EdgeInsets.all(12),
                      child: Container(
                        width: double.infinity,
                        padding: const EdgeInsets.symmetric(vertical: 8),
                        decoration: BoxDecoration(
                          color: LiteCodeColors.sidebar,
                          borderRadius: BorderRadius.circular(12),
                          border: Border.all(color: LiteCodeColors.border),
                        ),
                        child: SingleChildScrollView(
                          scrollDirection: Axis.horizontal,
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children:
                                diffText.split('\n').map(_buildDiffLine).toList(),
                          ),
                        ),
                      ),
                    ),
    );
  }

  Widget _buildDiffLine(String line) {
    Color color = LiteCodeColors.mutedForeground;
    Color? bg;
    FontWeight weight = FontWeight.normal;

    if (line.startsWith('+') && !line.startsWith('+++')) {
      color = LiteCodeColors.success;
      bg = LiteCodeColors.success.withValues(alpha: 0.12);
    } else if (line.startsWith('-') && !line.startsWith('---')) {
      color = LiteCodeColors.destructive;
      bg = LiteCodeColors.destructive.withValues(alpha: 0.12);
    } else if (line.startsWith('@@')) {
      color = LiteCodeColors.accentBlue;
      bg = LiteCodeColors.accentBlue.withValues(alpha: 0.08);
    } else if (line.startsWith('diff --git')) {
      color = LiteCodeColors.foreground;
      weight = FontWeight.w600;
    }

    return Container(
      color: bg,
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 1.5),
      child: Text(
        line,
        style: TextStyle(
          fontFamily: 'monospace',
          fontSize: 12,
          color: color,
          fontWeight: weight,
        ),
      ),
    );
  }
}
