import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:mobile_scanner/mobile_scanner.dart';

import '../api_client.dart';
import '../models.dart';
import '../storage.dart';
import '../theme.dart';
import '../widgets/litecode_logo.dart';

class PairScreen extends StatefulWidget {
  final ConnectionStorage storage;
  final ValueChanged<ConnectionConfig> onConnected;

  const PairScreen({
    super.key,
    required this.storage,
    required this.onConnected,
  });

  @override
  State<PairScreen> createState() => _PairScreenState();
}

class _PairScreenState extends State<PairScreen> {
  final _urlController = TextEditingController();
  final _tokenController = TextEditingController();
  bool _connecting = false;
  bool _obscureToken = true;
  String? _error;

  @override
  void dispose() {
    _urlController.dispose();
    _tokenController.dispose();
    super.dispose();
  }

  Future<void> _scanQr() async {
    final raw = await Navigator.of(context).push<String>(
      MaterialPageRoute(builder: (_) => const _QrScannerPage()),
    );
    if (raw == null || !mounted) return;
    final parsed = ConnectionConfig.tryParseQrPayload(raw);
    if (parsed == null) {
      setState(() => _error = 'Invalid LiteCode pairing QR payload.');
      return;
    }
    if (parsed.url.isNotEmpty) {
      _urlController.text = parsed.url;
    }
    _tokenController.text = parsed.token;
    setState(() => _error = null);
    if (parsed.url.isNotEmpty && parsed.token.isNotEmpty) {
      await _connect();
    }
  }

  Future<void> _pastePairingJson() async {
    final clip = await Clipboard.getData(Clipboard.kTextPlain);
    final raw = clip?.text;
    if (!mounted) return;
    if (raw == null || raw.trim().isEmpty) {
      setState(() => _error = 'Clipboard is empty.');
      return;
    }
    final parsed = ConnectionConfig.tryParseQrPayload(raw);
    if (parsed == null) {
      setState(() => _error = 'Clipboard does not contain valid LiteCode pairing JSON.');
      return;
    }
    if (parsed.url.isNotEmpty) {
      _urlController.text = parsed.url;
    }
    _tokenController.text = parsed.token;
    setState(() => _error = null);
    if (parsed.url.isNotEmpty && parsed.token.isNotEmpty) {
      await _connect();
    }
  }

  Future<void> _connect() async {
    final url = _urlController.text.trim();
    final token = _tokenController.text.trim();
    final uri = Uri.tryParse(url);
    if (uri == null || (uri.scheme != 'http' && uri.scheme != 'https') || uri.host.isEmpty) {
      setState(() => _error = 'Enter a valid http:// or https:// server URL.');
      return;
    }
    if (token.isEmpty) {
      setState(() => _error = 'Bearer token is required.');
      return;
    }

    setState(() {
      _connecting = true;
      _error = null;
    });

    final config = ConnectionConfig(url: url, token: token);
    final api = LiteCodeApi(config);
    try {
      await api.checkHealth();
      await widget.storage.save(config);
      if (!mounted) return;
      widget.onConnected(config);
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() => _error = e.toString());
    } finally {
      api.close();
      if (mounted) {
        setState(() => _connecting = false);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: SafeArea(
        child: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 28),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 420),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  const Center(child: LiteCodeLogo(size: 58)),
                  const SizedBox(height: 16),
                  const Text(
                    'Connect to LiteCode',
                    textAlign: TextAlign.center,
                    style: TextStyle(
                      color: LiteCodeColors.foreground,
                      fontSize: 22,
                      fontWeight: FontWeight.w600,
                      letterSpacing: -0.4,
                    ),
                  ),
                  const SizedBox(height: 6),
                  const Text(
                    'Pair over local Wi-Fi (LAN) or Tailscale using a Bearer token from Desktop Settings.',
                    textAlign: TextAlign.center,
                    style: TextStyle(
                      color: LiteCodeColors.mutedForeground,
                      fontSize: 13,
                      height: 1.4,
                    ),
                  ),
                  const SizedBox(height: 24),
                  Container(
                    padding: const EdgeInsets.all(16),
                    decoration: BoxDecoration(
                      color: LiteCodeColors.card,
                      borderRadius: BorderRadius.circular(14),
                      border: Border.all(color: LiteCodeColors.border),
                    ),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        FilledButton.icon(
                          onPressed: _connecting ? null : _scanQr,
                          icon: const Icon(Icons.qr_code_scanner_rounded, size: 18),
                          label: const Text('Scan Pairing QR'),
                        ),
                        const SizedBox(height: 10),
                        OutlinedButton.icon(
                          onPressed: _connecting ? null : _pastePairingJson,
                          icon: const Icon(Icons.content_paste_rounded, size: 17),
                          label: const Text('Paste Pairing JSON'),
                        ),
                        const Padding(
                          padding: EdgeInsets.symmetric(vertical: 18),
                          child: Row(
                            children: [
                              Expanded(child: Divider()),
                              Padding(
                                padding: EdgeInsets.symmetric(horizontal: 12),
                                child: Text(
                                  'OR ENTER MANUALLY',
                                  style: TextStyle(
                                    color: LiteCodeColors.mutedForeground,
                                    fontSize: 10.5,
                                    fontWeight: FontWeight.w600,
                                    letterSpacing: 0.8,
                                  ),
                                ),
                              ),
                              Expanded(child: Divider()),
                            ],
                          ),
                        ),
                        TextField(
                          controller: _urlController,
                          keyboardType: TextInputType.url,
                          autocorrect: false,
                          style: const TextStyle(fontFamily: 'monospace', fontSize: 13),
                          decoration: const InputDecoration(
                            labelText: 'Server URL',
                            hintText: 'http://192.168.1.10:27480',
                            prefixIcon: Icon(Icons.lan_outlined, size: 18),
                          ),
                        ),
                        const SizedBox(height: 12),
                        TextField(
                          controller: _tokenController,
                          obscureText: _obscureToken,
                          autocorrect: false,
                          style: const TextStyle(fontFamily: 'monospace', fontSize: 13),
                          decoration: InputDecoration(
                            labelText: 'Bearer Token',
                            hintText: 'From Settings → Remote or litecode -pair',
                            prefixIcon: const Icon(Icons.key_rounded, size: 18),
                            suffixIcon: IconButton(
                              icon: Icon(
                                _obscureToken
                                    ? Icons.visibility_outlined
                                    : Icons.visibility_off_outlined,
                                size: 18,
                              ),
                              onPressed: () =>
                                  setState(() => _obscureToken = !_obscureToken),
                            ),
                          ),
                        ),
                        if (_error != null) ...[
                          const SizedBox(height: 12),
                          Container(
                            padding: const EdgeInsets.symmetric(
                              horizontal: 12,
                              vertical: 10,
                            ),
                            decoration: BoxDecoration(
                              color: LiteCodeColors.destructive.withValues(alpha: 0.12),
                              borderRadius: BorderRadius.circular(10),
                              border: Border.all(
                                color: LiteCodeColors.destructive.withValues(alpha: 0.35),
                              ),
                            ),
                            child: Row(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                const Icon(
                                  Icons.error_outline_rounded,
                                  size: 16,
                                  color: LiteCodeColors.destructive,
                                ),
                                const SizedBox(width: 8),
                                Expanded(
                                  child: Text(
                                    _error!,
                                    style: const TextStyle(
                                      color: LiteCodeColors.destructive,
                                      fontSize: 12.5,
                                    ),
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ],
                        const SizedBox(height: 16),
                        FilledButton(
                          onPressed: _connecting ? null : _connect,
                          child: _connecting
                              ? const SizedBox(
                                  height: 18,
                                  width: 18,
                                  child: CircularProgressIndicator(
                                    strokeWidth: 2,
                                    color: LiteCodeColors.primaryForeground,
                                  ),
                                )
                              : const Text('Connect'),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _QrScannerPage extends StatefulWidget {
  const _QrScannerPage();

  @override
  State<_QrScannerPage> createState() => _QrScannerPageState();
}

class _QrScannerPageState extends State<_QrScannerPage> {
  bool _handled = false;

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(
        title: const Text('Scan Pairing QR'),
        bottom: PreferredSize(
          preferredSize: const Size.fromHeight(1),
          child: Container(height: 1, color: LiteCodeColors.border),
        ),
      ),
      body: Stack(
        fit: StackFit.expand,
        children: [
          MobileScanner(
            onDetect: (capture) {
              if (_handled) return;
              for (final barcode in capture.barcodes) {
                final value = barcode.rawValue;
                if (value != null && value.isNotEmpty) {
                  _handled = true;
                  Navigator.of(context).pop(value);
                  return;
                }
              }
            },
          ),
          IgnorePointer(
            child: Center(
              child: Container(
                width: 240,
                height: 240,
                decoration: BoxDecoration(
                  borderRadius: BorderRadius.circular(18),
                  border: Border.all(
                    color: LiteCodeColors.accentBlue,
                    width: 2,
                  ),
                ),
              ),
            ),
          ),
          const Positioned(
            left: 24,
            right: 24,
            bottom: 36,
            child: Text(
              'Point your camera at the QR code in LiteCode Desktop Settings',
              textAlign: TextAlign.center,
              style: TextStyle(
                color: LiteCodeColors.foreground,
                fontSize: 13,
                shadows: [Shadow(blurRadius: 8, color: Colors.black)],
              ),
            ),
          ),
        ],
      ),
    );
  }
}
