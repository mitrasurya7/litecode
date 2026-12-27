import 'package:flutter/material.dart';

import '../theme.dart';

/// Official LiteCode brand mark (`web/src/assets/litecode-logo.png`),
/// inverted/tinted to light foreground on dark surfaces just like web's `dark:invert`.
class LiteCodeLogo extends StatelessWidget {
  final double size;
  final bool showFrame;

  const LiteCodeLogo({
    super.key,
    this.size = 48,
    this.showFrame = true,
  });

  @override
  Widget build(BuildContext context) {
    final mark = Image.asset(
      'assets/litecode-logo.png',
      width: showFrame ? size * 0.64 : size,
      height: showFrame ? size * 0.64 : size,
      fit: BoxFit.contain,
      color: LiteCodeColors.foreground,
      colorBlendMode: BlendMode.srcIn,
      filterQuality: FilterQuality.medium,
    );

    if (!showFrame) {
      return SizedBox(
        width: size,
        height: size,
        child: Center(child: mark),
      );
    }

    return Container(
      width: size,
      height: size,
      decoration: BoxDecoration(
        color: LiteCodeColors.card,
        borderRadius: BorderRadius.circular(size * 0.25),
        border: Border.all(
          color: LiteCodeColors.inputBorder,
          width: (size * 0.035).clamp(1.0, 1.5),
        ),
      ),
      alignment: Alignment.center,
      child: mark,
    );
  }
}
