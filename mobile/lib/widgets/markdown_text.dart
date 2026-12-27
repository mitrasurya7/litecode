import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../theme.dart';

/// Lightweight, zero-dependency Markdown renderer matching LiteCode web's
/// `MarkdownMessage.tsx` for headings, lists, blockquotes, inline formatting,
/// and fenced code blocks with one-tap copy.
class MarkdownText extends StatelessWidget {
  final String data;
  final TextStyle? baseStyle;

  const MarkdownText({
    super.key,
    required this.data,
    this.baseStyle,
  });

  @override
  Widget build(BuildContext context) {
    final defaultStyle = baseStyle ??
        const TextStyle(
          color: LiteCodeColors.foreground,
          fontSize: 14,
          height: 1.52,
        );

    final blocks = _parseBlocks(data);
    if (blocks.isEmpty) {
      return SelectableText(data, style: defaultStyle);
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < blocks.length; i++) ...[
          if (i > 0) const SizedBox(height: 8),
          _buildBlock(context, blocks[i], defaultStyle),
        ],
      ],
    );
  }

  Widget _buildBlock(
    BuildContext context,
    _MdBlock block,
    TextStyle base,
  ) {
    switch (block.kind) {
      case _MdKind.code:
        return _CodeBlockCard(
          language: block.meta ?? '',
          code: block.text,
        );
      case _MdKind.heading:
        final level = int.tryParse(block.meta ?? '2') ?? 2;
        final size = level == 1
            ? 18.0
            : level == 2
                ? 16.0
                : 14.5;
        return Padding(
          padding: const EdgeInsets.only(top: 4),
          child: SelectableText.rich(
            TextSpan(
              children: _parseInline(
                block.text,
                base.copyWith(
                  fontSize: size,
                  fontWeight: FontWeight.w600,
                  letterSpacing: -0.2,
                  height: 1.35,
                ),
              ),
            ),
          ),
        );
      case _MdKind.quote:
        return Container(
          padding: const EdgeInsets.fromLTRB(12, 6, 10, 6),
          decoration: const BoxDecoration(
            border: Border(
              left: BorderSide(color: LiteCodeColors.accentBlue, width: 2.5),
            ),
          ),
          child: SelectableText.rich(
            TextSpan(
              children: _parseInline(
                block.text,
                base.copyWith(
                  color: LiteCodeColors.mutedForeground,
                  fontStyle: FontStyle.italic,
                ),
              ),
            ),
          ),
        );
      case _MdKind.list:
        final items = block.lines;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (var i = 0; i < items.length; i++) ...[
              if (i > 0) const SizedBox(height: 4),
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.only(top: 2, right: 8),
                    child: Text(
                      items[i].bullet,
                      style: base.copyWith(
                        color: LiteCodeColors.accentBlue,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                  Expanded(
                    child: SelectableText.rich(
                      TextSpan(children: _parseInline(items[i].text, base)),
                    ),
                  ),
                ],
              ),
            ],
          ],
        );
      case _MdKind.paragraph:
        return SelectableText.rich(
          TextSpan(children: _parseInline(block.text, base)),
        );
    }
  }
}

enum _MdKind { paragraph, heading, code, quote, list }

class _ListItem {
  final String bullet;
  final String text;
  const _ListItem(this.bullet, this.text);
}

class _MdBlock {
  final _MdKind kind;
  final String text;
  final String? meta;
  final List<_ListItem> lines;

  const _MdBlock(
    this.kind,
    this.text, {
    this.meta,
    this.lines = const [],
  });
}

List<_MdBlock> _parseBlocks(String input) {
  final rawLines = input.replaceAll('\r\n', '\n').split('\n');
  final blocks = <_MdBlock>[];
  var i = 0;

  while (i < rawLines.length) {
    final line = rawLines[i];
    final trimmed = line.trim();

    if (trimmed.isEmpty) {
      i++;
      continue;
    }

    // Fenced code block
    if (trimmed.startsWith('```')) {
      final lang = trimmed.substring(3).trim();
      final buf = StringBuffer();
      i++;
      while (i < rawLines.length && !rawLines[i].trim().startsWith('```')) {
        if (buf.isNotEmpty) buf.writeln();
        buf.write(rawLines[i]);
        i++;
      }
      if (i < rawLines.length) i++; // skip closing fence
      blocks.add(_MdBlock(_MdKind.code, buf.toString(), meta: lang));
      continue;
    }

    // Heading
    final headingMatch = RegExp(r'^(#{1,4})\s+(.+)$').firstMatch(trimmed);
    if (headingMatch != null) {
      blocks.add(_MdBlock(
        _MdKind.heading,
        headingMatch.group(2)!.trim(),
        meta: '${headingMatch.group(1)!.length}',
      ));
      i++;
      continue;
    }

    // Blockquote
    if (trimmed.startsWith('> ')) {
      final quoteLines = <String>[];
      while (i < rawLines.length && rawLines[i].trim().startsWith('>')) {
        quoteLines.add(rawLines[i].trim().replaceFirst(RegExp(r'^>\s?'), ''));
        i++;
      }
      blocks.add(_MdBlock(_MdKind.quote, quoteLines.join('\n')));
      continue;
    }

    // Bullet or numbered list
    final listRe = RegExp(r'^(\s*[-*•]|\s*\d+\.)\s+(.+)$');
    if (listRe.hasMatch(line)) {
      final items = <_ListItem>[];
      while (i < rawLines.length) {
        final m = listRe.firstMatch(rawLines[i]);
        if (m == null) break;
        final rawBullet = m.group(1)!.trim();
        final bullet =
            (rawBullet == '-' || rawBullet == '*' || rawBullet == '•')
                ? '•'
                : rawBullet;
        items.add(_ListItem(bullet, m.group(2)!.trim()));
        i++;
      }
      blocks.add(_MdBlock(_MdKind.list, '', lines: items));
      continue;
    }

    // Paragraph (consume until blank line or structural marker)
    final para = <String>[];
    while (i < rawLines.length) {
      final l = rawLines[i];
      final t = l.trim();
      if (t.isEmpty ||
          t.startsWith('```') ||
          t.startsWith('> ') ||
          RegExp(r'^#{1,4}\s+').hasMatch(t) ||
          listRe.hasMatch(l)) {
        break;
      }
      para.add(l);
      i++;
    }
    if (para.isNotEmpty) {
      blocks.add(_MdBlock(_MdKind.paragraph, para.join('\n')));
    }
  }

  return blocks;
}

final _inlineTokenRe = RegExp(
  r'(`[^`\n]+`|\*\*[^*\n]+\*\*|\*[^*\n]+\*|\[([^\]]+)\]\(([^)]+)\))',
);

List<InlineSpan> _parseInline(String text, TextStyle base) {
  final spans = <InlineSpan>[];
  var last = 0;

  for (final match in _inlineTokenRe.allMatches(text)) {
    if (match.start > last) {
      spans.add(TextSpan(text: text.substring(last, match.start), style: base));
    }

    final token = match.group(0)!;
    if (token.startsWith('`') && token.endsWith('`') && token.length > 2) {
      spans.add(
        WidgetSpan(
          alignment: PlaceholderAlignment.middle,
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1.5),
            margin: const EdgeInsets.symmetric(horizontal: 1),
            decoration: BoxDecoration(
              color: LiteCodeColors.secondary,
              borderRadius: BorderRadius.circular(5),
              border: Border.all(color: LiteCodeColors.border),
            ),
            child: Text(
              token.substring(1, token.length - 1),
              style: TextStyle(
                fontFamily: 'monospace',
                fontSize: (base.fontSize ?? 14) - 1.5,
                color: LiteCodeColors.accentBlue,
                height: 1.25,
              ),
            ),
          ),
        ),
      );
    } else if (token.startsWith('**') && token.endsWith('**') && token.length > 4) {
      spans.add(
        TextSpan(
          text: token.substring(2, token.length - 2),
          style: base.copyWith(fontWeight: FontWeight.w600),
        ),
      );
    } else if (token.startsWith('*') && token.endsWith('*') && token.length > 2) {
      spans.add(
        TextSpan(
          text: token.substring(1, token.length - 1),
          style: base.copyWith(fontStyle: FontStyle.italic),
        ),
      );
    } else if (match.group(2) != null) {
      spans.add(
        TextSpan(
          text: match.group(2),
          style: base.copyWith(
            color: LiteCodeColors.accentBlue,
            decoration: TextDecoration.underline,
            decorationColor: LiteCodeColors.accentBlue.withValues(alpha: 0.45),
          ),
        ),
      );
    } else {
      spans.add(TextSpan(text: token, style: base));
    }

    last = match.end;
  }

  if (last < text.length) {
    spans.add(TextSpan(text: text.substring(last), style: base));
  }
  return spans;
}

class _CodeBlockCard extends StatefulWidget {
  final String language;
  final String code;

  const _CodeBlockCard({required this.language, required this.code});

  @override
  State<_CodeBlockCard> createState() => _CodeBlockCardState();
}

class _CodeBlockCardState extends State<_CodeBlockCard> {
  bool _copied = false;

  Future<void> _copy() async {
    await Clipboard.setData(ClipboardData(text: widget.code));
    if (!mounted) return;
    setState(() => _copied = true);
    await Future<void>.delayed(const Duration(seconds: 2));
    if (mounted) setState(() => _copied = false);
  }

  @override
  Widget build(BuildContext context) {
    return Container(
      decoration: BoxDecoration(
        color: LiteCodeColors.sidebar,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: LiteCodeColors.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
            decoration: const BoxDecoration(
              color: LiteCodeColors.card,
              borderRadius: BorderRadius.vertical(top: Radius.circular(9)),
              border: Border(bottom: BorderSide(color: LiteCodeColors.border)),
            ),
            child: Row(
              children: [
                Text(
                  widget.language.isNotEmpty ? widget.language : 'code',
                  style: const TextStyle(
                    fontFamily: 'monospace',
                    fontSize: 11,
                    color: LiteCodeColors.mutedForeground,
                  ),
                ),
                const Spacer(),
                InkWell(
                  onTap: _copy,
                  borderRadius: BorderRadius.circular(6),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(
                          _copied ? Icons.check_rounded : Icons.copy_rounded,
                          size: 13,
                          color: _copied
                              ? LiteCodeColors.success
                              : LiteCodeColors.mutedForeground,
                        ),
                        const SizedBox(width: 4),
                        Text(
                          _copied ? 'Copied' : 'Copy',
                          style: TextStyle(
                            fontSize: 11,
                            color: _copied
                                ? LiteCodeColors.success
                                : LiteCodeColors.mutedForeground,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ],
            ),
          ),
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            padding: const EdgeInsets.all(12),
            child: SelectableText(
              widget.code,
              style: const TextStyle(
                fontFamily: 'monospace',
                fontSize: 12.2,
                height: 1.48,
                color: LiteCodeColors.foreground,
              ),
            ),
          ),
        ],
      ),
    );
  }
}
