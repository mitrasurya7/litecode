package com.litecode.litecode_mobile

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.io.FileOutputStream

class MainActivity : FlutterActivity() {
    companion object {
        private const val CHANNEL = "com.litecode.litecode_mobile/file_picker"
        private const val REQUEST_PICK_FILES = 9401
        private const val MAX_FILE_BYTES = 10L * 1024L * 1024L // 10 MB
    }

    private var pendingResult: MethodChannel.Result? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL)
            .setMethodCallHandler { call, result ->
                if (call.method == "pickFiles") {
                    if (pendingResult != null) {
                        result.error("ALREADY_ACTIVE", "File picker is already open", null)
                        return@setMethodCallHandler
                    }
                    val mimeType = call.argument<String>("mimeType") ?: "*/*"
                    val allowMultiple = call.argument<Boolean>("allowMultiple") ?: true
                    pendingResult = result
                    try {
                        val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                            addCategory(Intent.CATEGORY_OPENABLE)
                            type = mimeType
                            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, allowMultiple)
                        }
                        @Suppress("DEPRECATION")
                        startActivityForResult(intent, REQUEST_PICK_FILES)
                    } catch (e: Exception) {
                        pendingResult = null
                        result.error("PICKER_ERROR", e.message ?: "Failed to open file picker", null)
                    }
                } else {
                    result.notImplemented()
                }
            }
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        if (requestCode != REQUEST_PICK_FILES) {
            super.onActivityResult(requestCode, resultCode, data)
            return
        }
        val result = pendingResult
        pendingResult = null
        if (result == null) return

        if (resultCode != Activity.RESULT_OK || data == null) {
            result.success(emptyList<Map<String, Any>>())
            return
        }

        val uris = mutableListOf<Uri>()
        val clip = data.clipData
        if (clip != null) {
            for (i in 0 until clip.itemCount) {
                clip.getItemAt(i)?.uri?.let { uris.add(it) }
            }
        } else {
            data.data?.let { uris.add(it) }
        }

        Thread {
            val items = mutableListOf<Map<String, Any>>()
            val dir = File(cacheDir, "picked_attachments").apply { mkdirs() }
            for (uri in uris) {
                val entry = copyUriToCache(uri, dir)
                if (entry != null) items.add(entry)
            }
            runOnUiThread { result.success(items) }
        }.start()
    }

    private fun copyUriToCache(uri: Uri, dir: File): Map<String, Any>? {
        val displayName = resolveDisplayName(uri)
        val mimeType = contentResolver.getType(uri) ?: "application/octet-stream"
        val safeName = displayName.replace(Regex("""[^A-Za-z0-9._-]"""), "_")
            .ifBlank { "attachment" }
        val target = File(dir, "${System.currentTimeMillis()}_${safeName.takeLast(64)}")

        var totalBytes = 0L
        var tooLarge = false
        try {
            contentResolver.openInputStream(uri)?.use { input ->
                FileOutputStream(target).use { output ->
                    val buf = ByteArray(16 * 1024)
                    while (true) {
                        val read = input.read(buf)
                        if (read <= 0) break
                        totalBytes += read
                        if (totalBytes > MAX_FILE_BYTES) {
                            tooLarge = true
                            break
                        }
                        output.write(buf, 0, read)
                    }
                }
            } ?: return null
        } catch (_: Exception) {
            target.delete()
            return null
        }

        if (tooLarge) {
            target.delete()
            return mapOf(
                "path" to "",
                "name" to displayName,
                "mimeType" to mimeType,
                "size" to totalBytes,
                "tooLarge" to true,
            )
        }

        return mapOf(
            "path" to target.absolutePath,
            "name" to displayName,
            "mimeType" to mimeType,
            "size" to totalBytes,
            "tooLarge" to false,
        )
    }

    private fun resolveDisplayName(uri: Uri): String {
        try {
            contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)
                ?.use { cursor ->
                    if (cursor.moveToFirst()) {
                        val idx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                        if (idx >= 0) {
                            val name = cursor.getString(idx)
                            if (!name.isNullOrBlank()) return name
                        }
                    }
                }
        } catch (_: Exception) {
        }
        return uri.lastPathSegment?.substringAfterLast('/')?.ifBlank { null }
            ?: "attachment_${System.currentTimeMillis()}"
    }
}
