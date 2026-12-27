import 'package:flutter/services.dart';

class PickedDeviceFile {
  final String path;
  final String name;
  final String mimeType;
  final int size;
  final bool tooLarge;

  const PickedDeviceFile({
    required this.path,
    required this.name,
    required this.mimeType,
    required this.size,
    this.tooLarge = false,
  });

  bool get isSupportedImage {
    final mime = mimeType.toLowerCase();
    if (mime == 'image/png' ||
        mime == 'image/jpeg' ||
        mime == 'image/jpg' ||
        mime == 'image/gif' ||
        mime == 'image/webp') {
      return true;
    }
    final lower = name.toLowerCase();
    return lower.endsWith('.png') ||
        lower.endsWith('.jpg') ||
        lower.endsWith('.jpeg') ||
        lower.endsWith('.gif') ||
        lower.endsWith('.webp');
  }
}

class DeviceFilePicker {
  static const _channel = MethodChannel('com.litecode.litecode_mobile/file_picker');

  static Future<List<PickedDeviceFile>> pickFiles({
    String mimeType = '*/*',
    bool allowMultiple = true,
  }) async {
    final raw = await _channel.invokeMethod<List<dynamic>>(
      'pickFiles',
      <String, dynamic>{
        'mimeType': mimeType,
        'allowMultiple': allowMultiple,
      },
    );
    if (raw == null) return const [];
    final out = <PickedDeviceFile>[];
    for (final item in raw) {
      if (item is! Map) continue;
      out.add(PickedDeviceFile(
        path: (item['path'] as String?) ?? '',
        name: (item['name'] as String?) ?? 'attachment',
        mimeType: (item['mimeType'] as String?) ?? 'application/octet-stream',
        size: (item['size'] as num?)?.toInt() ?? 0,
        tooLarge: (item['tooLarge'] as bool?) ?? false,
      ));
    }
    return out;
  }
}
