import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'models.dart';

class ConnectionStorage {
  static const _keyUrl = 'litecode_server_url';
  static const _keyToken = 'litecode_bearer_token';

  final FlutterSecureStorage _storage;

  const ConnectionStorage([this._storage = const FlutterSecureStorage()]);

  Future<ConnectionConfig?> load() async {
    final url = await _storage.read(key: _keyUrl);
    final token = await _storage.read(key: _keyToken);
    if (url == null || url.isEmpty || token == null || token.isEmpty) {
      return null;
    }
    return ConnectionConfig(url: url, token: token);
  }

  Future<void> save(ConnectionConfig config) async {
    await _storage.write(key: _keyUrl, value: config.normalizedUrl);
    await _storage.write(key: _keyToken, value: config.token.trim());
  }

  Future<void> clear() async {
    await _storage.delete(key: _keyUrl);
    await _storage.delete(key: _keyToken);
  }
}
