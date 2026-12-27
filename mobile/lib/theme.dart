import 'package:flutter/material.dart';

/// Design tokens matching LiteCode web's shadcn/ui neutral dark theme (`web/src/index.css`).
abstract final class LiteCodeColors {
  static const background = Color(0xFF0A0A0A);
  static const sidebar = Color(0xFF111113);
  static const card = Color(0xFF161618);
  static const popover = Color(0xFF1B1B1E);
  static const secondary = Color(0xFF262629);
  static const foreground = Color(0xFFFAFAFA);
  static const primary = Color(0xFFEBEBEB);
  static const primaryForeground = Color(0xFF141416);
  static const mutedForeground = Color(0xFFA1A1AA);
  static const border = Color(0x1AFFFFFF); // 10% white
  static const inputBorder = Color(0x26FFFFFF); // 15% white
  static const accentBlue = Color(0xFF38BDF8);
  static const success = Color(0xFF34D399);
  static const warning = Color(0xFFFBBF24);
  static const destructive = Color(0xFFF87171);
}

ThemeData buildLiteCodeTheme() {
  const scheme = ColorScheme.dark(
    primary: LiteCodeColors.primary,
    onPrimary: LiteCodeColors.primaryForeground,
    primaryContainer: LiteCodeColors.secondary,
    onPrimaryContainer: LiteCodeColors.foreground,
    secondary: LiteCodeColors.accentBlue,
    onSecondary: LiteCodeColors.background,
    secondaryContainer: Color(0xFF172630),
    onSecondaryContainer: LiteCodeColors.accentBlue,
    surface: LiteCodeColors.background,
    onSurface: LiteCodeColors.foreground,
    surfaceContainerLowest: LiteCodeColors.background,
    surfaceContainerLow: LiteCodeColors.sidebar,
    surfaceContainer: LiteCodeColors.card,
    surfaceContainerHigh: LiteCodeColors.popover,
    surfaceContainerHighest: LiteCodeColors.secondary,
    onSurfaceVariant: LiteCodeColors.mutedForeground,
    outline: LiteCodeColors.inputBorder,
    outlineVariant: LiteCodeColors.border,
    error: LiteCodeColors.destructive,
    onError: LiteCodeColors.background,
    errorContainer: Color(0xFF3B1518),
    onErrorContainer: Color(0xFFFECACA),
  );

  final borderRadius = BorderRadius.circular(10);

  return ThemeData(
    useMaterial3: true,
    brightness: Brightness.dark,
    colorScheme: scheme,
    scaffoldBackgroundColor: LiteCodeColors.background,
    dividerColor: LiteCodeColors.border,
    splashFactory: InkRipple.splashFactory,
    appBarTheme: const AppBarTheme(
      backgroundColor: LiteCodeColors.background,
      foregroundColor: LiteCodeColors.foreground,
      elevation: 0,
      scrolledUnderElevation: 0,
      surfaceTintColor: Colors.transparent,
      centerTitle: false,
      titleTextStyle: TextStyle(
        color: LiteCodeColors.foreground,
        fontSize: 17,
        fontWeight: FontWeight.w600,
        letterSpacing: -0.2,
      ),
    ),
    cardTheme: CardThemeData(
      color: LiteCodeColors.card,
      elevation: 0,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: const BorderSide(color: LiteCodeColors.border),
      ),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: LiteCodeColors.sidebar,
      isDense: true,
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 13),
      labelStyle: const TextStyle(color: LiteCodeColors.mutedForeground, fontSize: 13),
      hintStyle: const TextStyle(color: Color(0xFF71717A), fontSize: 13),
      border: OutlineInputBorder(
        borderRadius: borderRadius,
        borderSide: const BorderSide(color: LiteCodeColors.inputBorder),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: borderRadius,
        borderSide: const BorderSide(color: LiteCodeColors.inputBorder),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: borderRadius,
        borderSide: const BorderSide(color: LiteCodeColors.accentBlue, width: 1.4),
      ),
      errorBorder: OutlineInputBorder(
        borderRadius: borderRadius,
        borderSide: const BorderSide(color: LiteCodeColors.destructive),
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: LiteCodeColors.foreground,
        foregroundColor: LiteCodeColors.primaryForeground,
        disabledBackgroundColor: LiteCodeColors.secondary,
        disabledForegroundColor: LiteCodeColors.mutedForeground,
        elevation: 0,
        textStyle: const TextStyle(fontSize: 14, fontWeight: FontWeight.w600),
        shape: RoundedRectangleBorder(borderRadius: borderRadius),
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 13),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        foregroundColor: LiteCodeColors.foreground,
        backgroundColor: LiteCodeColors.card,
        side: const BorderSide(color: LiteCodeColors.inputBorder),
        textStyle: const TextStyle(fontSize: 14, fontWeight: FontWeight.w500),
        shape: RoundedRectangleBorder(borderRadius: borderRadius),
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 13),
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(
        foregroundColor: LiteCodeColors.mutedForeground,
        shape: RoundedRectangleBorder(borderRadius: borderRadius),
      ),
    ),
    floatingActionButtonTheme: FloatingActionButtonThemeData(
      backgroundColor: LiteCodeColors.foreground,
      foregroundColor: LiteCodeColors.primaryForeground,
      elevation: 2,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
    ),
    bottomSheetTheme: const BottomSheetThemeData(
      backgroundColor: LiteCodeColors.card,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(20)),
        side: BorderSide(color: LiteCodeColors.border),
      ),
    ),
    dialogTheme: DialogThemeData(
      backgroundColor: LiteCodeColors.card,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(16),
        side: const BorderSide(color: LiteCodeColors.border),
      ),
    ),
    snackBarTheme: SnackBarThemeData(
      backgroundColor: LiteCodeColors.popover,
      contentTextStyle: const TextStyle(color: LiteCodeColors.foreground, fontSize: 13),
      behavior: SnackBarBehavior.floating,
      shape: RoundedRectangleBorder(
        borderRadius: borderRadius,
        side: const BorderSide(color: LiteCodeColors.inputBorder),
      ),
    ),
    progressIndicatorTheme: const ProgressIndicatorThemeData(
      color: LiteCodeColors.accentBlue,
    ),
    dividerTheme: const DividerThemeData(
      color: LiteCodeColors.border,
      thickness: 1,
      space: 1,
    ),
    chipTheme: ChipThemeData(
      backgroundColor: LiteCodeColors.card,
      selectedColor: LiteCodeColors.secondary,
      side: const BorderSide(color: LiteCodeColors.border),
      labelStyle: const TextStyle(
        color: LiteCodeColors.foreground,
        fontSize: 12,
        fontWeight: FontWeight.w500,
      ),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(999)),
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
    ),
  );
}
