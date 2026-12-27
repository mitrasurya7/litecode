import 'package:flutter/services.dart';

class LocalNotifications {
  static const _channel =
      MethodChannel('com.litecode.litecode_mobile/notifications');
  static const _channelPermissions = 'litecode_permissions';
  static const _channelCompleted = 'litecode_completed';

  static void Function(String sessionId)? _onTap;
  static bool _handlerRegistered = false;

  static void setTapHandler(void Function(String sessionId)? handler) {
    _onTap = handler;
    if (!_handlerRegistered) {
      _handlerRegistered = true;
      _channel.setMethodCallHandler((call) async {
        if (call.method == 'onNotificationTap') {
          final sid = call.arguments as String?;
          if (sid != null && sid.isNotEmpty) {
            _onTap?.call(sid);
          }
        }
      });
    }
  }

  static Future<bool> requestPermission() async {
    try {
      final granted = await _channel.invokeMethod<bool>('requestPermission');
      return granted ?? false;
    } on MissingPluginException {
      return false;
    } on PlatformException {
      return false;
    }
  }

  static Future<String?> consumeInitialSessionId() async {
    try {
      return await _channel.invokeMethod<String>('consumeInitialSessionId');
    } on MissingPluginException {
      return null;
    } on PlatformException {
      return null;
    }
  }

  static int _idFor(String sessionId, String kind) =>
      (sessionId.hashCode ^ kind.hashCode) & 0x7fffffff;

  static Future<void> showPermissionNeeded({
    required String sessionId,
    required String title,
    String? detail,
  }) async {
    final body = (detail != null && detail.trim().isNotEmpty)
        ? detail.trim()
        : 'Agent needs permission to continue in "$title".';
    try {
      await _channel.invokeMethod<void>('show', <String, dynamic>{
        'id': _idFor(sessionId, 'permission'),
        'channelId': _channelPermissions,
        'title': 'Needs permission · $title',
        'body': body,
        'sessionId': sessionId,
        'highPriority': true,
      });
    } on MissingPluginException {
      // Ignored on unsupported platforms / widget tests.
    } on PlatformException {
      // Ignore transient notification errors.
    }
  }

  static Future<void> showSessionCompleted({
    required String sessionId,
    required String title,
  }) async {
    try {
      await _channel.invokeMethod<void>('show', <String, dynamic>{
        'id': _idFor(sessionId, 'completed'),
        'channelId': _channelCompleted,
        'title': 'Completed · $title',
        'body': 'Agent finished running.',
        'sessionId': sessionId,
        'highPriority': false,
      });
    } on MissingPluginException {
      // Ignored on unsupported platforms / widget tests.
    } on PlatformException {
      // Ignore transient notification errors.
    }
  }

  static Future<void> cancelPermission(String sessionId) async {
    try {
      await _channel.invokeMethod<void>('cancel', <String, dynamic>{
        'id': _idFor(sessionId, 'permission'),
      });
    } on MissingPluginException {
      // Ignored.
    } on PlatformException {
      // Ignored.
    }
  }
}
