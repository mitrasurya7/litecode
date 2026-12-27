import 'package:flutter/material.dart';

import '../theme.dart';
import '../widgets/litecode_logo.dart';

/// Animated brand splash screen mirroring LiteCode web's startup splash.
class SplashScreen extends StatefulWidget {
  const SplashScreen({super.key});

  @override
  State<SplashScreen> createState() => _SplashScreenState();
}

class _SplashScreenState extends State<SplashScreen>
    with TickerProviderStateMixin {
  late final AnimationController _ringCtrl;
  late final AnimationController _barCtrl;

  @override
  void initState() {
    super.initState();
    _ringCtrl = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 1800),
    )..repeat();
    _barCtrl = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 1150),
    )..repeat();
  }

  @override
  void dispose() {
    _ringCtrl.dispose();
    _barCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      backgroundColor: LiteCodeColors.background,
      body: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            SizedBox(
              width: 108,
              height: 108,
              child: Stack(
                alignment: Alignment.center,
                children: [
                  AnimatedBuilder(
                    animation: _ringCtrl,
                    builder: (_, __) {
                      final t = Curves.easeOut.transform(_ringCtrl.value);
                      final scale = 0.92 + (0.34 * t);
                      final opacity = (1.0 - t).clamp(0.0, 1.0) * 0.55;
                      return Transform.scale(
                        scale: scale,
                        child: Container(
                          width: 76,
                          height: 76,
                          decoration: BoxDecoration(
                            borderRadius: BorderRadius.circular(20),
                            border: Border.all(
                              color: LiteCodeColors.accentBlue
                                  .withValues(alpha: opacity),
                              width: 1.5,
                            ),
                          ),
                        ),
                      );
                    },
                  ),
                  const LiteCodeLogo(size: 72),
                ],
              ),
            ),
            const SizedBox(height: 18),
            const Text(
              'LiteCode',
              style: TextStyle(
                color: LiteCodeColors.foreground,
                fontSize: 22,
                fontWeight: FontWeight.w600,
                letterSpacing: -0.4,
              ),
            ),
            const SizedBox(height: 4),
            const Text(
              'Local AI Coding Orchestrator',
              style: TextStyle(
                color: LiteCodeColors.mutedForeground,
                fontSize: 12.5,
              ),
            ),
            const SizedBox(height: 24),
            ClipRRect(
              borderRadius: BorderRadius.circular(999),
              child: Container(
                width: 128,
                height: 3,
                color: LiteCodeColors.secondary,
                child: AnimatedBuilder(
                  animation: _barCtrl,
                  builder: (_, __) {
                    final t = Curves.easeInOut.transform(_barCtrl.value);
                    return Align(
                      alignment: Alignment(-1.8 + 3.6 * t, 0),
                      child: Container(
                        width: 44,
                        height: 3,
                        decoration: BoxDecoration(
                          borderRadius: BorderRadius.circular(999),
                          gradient: const LinearGradient(
                            colors: [
                              Color(0x0038BDF8),
                              LiteCodeColors.accentBlue,
                              Color(0x0038BDF8),
                            ],
                          ),
                        ),
                      ),
                    );
                  },
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
