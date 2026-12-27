import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'api_client.dart';
import 'models.dart';
import 'screens/inbox_screen.dart';
import 'screens/pair_screen.dart';
import 'screens/splash_screen.dart';
import 'storage.dart';
import 'theme.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  SystemChrome.setSystemUIOverlayStyle(const SystemUiOverlayStyle(
    statusBarColor: Colors.transparent,
    statusBarIconBrightness: Brightness.light,
    systemNavigationBarColor: LiteCodeColors.background,
    systemNavigationBarIconBrightness: Brightness.light,
  ));
  runApp(const LiteCodeMobileApp());
}

class LiteCodeMobileApp extends StatefulWidget {
  final ConnectionStorage storage;

  const LiteCodeMobileApp({
    super.key,
    this.storage = const ConnectionStorage(),
  });

  @override
  State<LiteCodeMobileApp> createState() => _LiteCodeMobileAppState();
}

class _LiteCodeMobileAppState extends State<LiteCodeMobileApp> {
  LiteCodeApi? _api;
  bool _bootstrapping = true;

  @override
  void initState() {
    super.initState();
    _restoreConnection();
  }

  @override
  void dispose() {
    _api?.close();
    super.dispose();
  }

  Future<void> _restoreConnection() async {
    final results = await Future.wait([
      widget.storage.load(),
      Future<void>.delayed(const Duration(milliseconds: 650)),
    ]);
    if (!mounted) return;
    final saved = results[0] as ConnectionConfig?;
    setState(() {
      _api = saved != null ? LiteCodeApi(saved) : null;
      _bootstrapping = false;
    });
  }

  void _onConnected(ConnectionConfig config) {
    _api?.close();
    setState(() => _api = LiteCodeApi(config));
  }

  Future<void> _onDisconnect() async {
    await widget.storage.clear();
    _api?.close();
    if (!mounted) return;
    setState(() => _api = null);
  }

  @override
  Widget build(BuildContext context) {
    final Widget screen;
    if (_bootstrapping) {
      screen = const SplashScreen(key: ValueKey('splash'));
    } else if (_api == null) {
      screen = PairScreen(
        key: const ValueKey('pair'),
        storage: widget.storage,
        onConnected: _onConnected,
      );
    } else {
      screen = InboxScreen(
        key: const ValueKey('inbox'),
        api: _api!,
        onDisconnect: _onDisconnect,
      );
    }

    return MaterialApp(
      title: 'LiteCode',
      debugShowCheckedModeBanner: false,
      theme: buildLiteCodeTheme(),
      home: AnimatedSwitcher(
        duration: const Duration(milliseconds: 280),
        switchInCurve: Curves.easeOut,
        switchOutCurve: Curves.easeIn,
        child: screen,
      ),
    );
  }
}
