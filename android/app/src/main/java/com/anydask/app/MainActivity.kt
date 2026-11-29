package com.anydask.app

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Color
import android.media.MediaRecorder
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.util.Base64
import android.view.View
import android.view.WindowManager
import android.webkit.JavascriptInterface
import android.webkit.PermissionRequest
import android.webkit.WebChromeClient
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import java.io.File

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private var isLandscape = false
    private var mediaRecorder: MediaRecorder? = null
    private var voiceFile: File? = null
    private var isRecordingVoice = false
    private val mainHandler = Handler(Looper.getMainLooper())
    private var pageLoadedOk = false
    private var loadTimeoutRunnable: Runnable? = null

    companion object {
        private const val PREFS_NAME = "anydask_native_prefs"
        private const val KEY_LAST_URL = "last_host_url"
        private const val KEY_KNOWN_URLS = "known_host_urls"
        // Replace with your own Tailscale/LAN Host URL & pairing token before building locally
        private const val TAILSCALE_URL = "http://100.x.y.z:8787"
        private const val LAN_URL = "http://192.168.0.100:8787"
        private const val REQ_AUDIO = 1001
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        enableImmersiveMode()

        // Request native microphone permission so Hold-to-Talk works smoothly over LAN/Tailscale
        if (ContextCompat.checkSelfPermission(this, Manifest.permission.RECORD_AUDIO)
            != PackageManager.PERMISSION_GRANTED
        ) {
            ActivityCompat.requestPermissions(this, arrayOf(Manifest.permission.RECORD_AUDIO), REQ_AUDIO)
        }

        webView = WebView(this).apply {
            setBackgroundColor(Color.BLACK)
            setLayerType(View.LAYER_TYPE_HARDWARE, null)
            overScrollMode = View.OVER_SCROLL_NEVER
            isHorizontalScrollBarEnabled = false
            isVerticalScrollBarEnabled = false

            settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                databaseEnabled = true
                cacheMode = WebSettings.LOAD_NO_CACHE
                mediaPlaybackRequiresUserGesture = false
                allowFileAccess = true
                mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
                useWideViewPort = true
                loadWithOverviewMode = true
                setSupportZoom(false)
                builtInZoomControls = false
                displayZoomControls = false
            }

            clearCache(true)
            addJavascriptInterface(NativeBridge(), "AnyDaskNative")

            webViewClient = object : WebViewClient() {
                override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                    super.onPageStarted(view, url, favicon)
                    if (!url.isNullOrBlank() && url.startsWith("http")) {
                        pageLoadedOk = false
                        scheduleLoadTimeout(url)
                    }
                }

                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    if (!url.isNullOrBlank() && url.startsWith("http")) {
                        pageLoadedOk = true
                        cancelLoadTimeout()
                        saveKnownUrl(url)
                    }
                }

                override fun onReceivedError(
                    view: WebView?,
                    errorCode: Int,
                    description: String?,
                    failingUrl: String?
                ) {
                    super.onReceivedError(view, errorCode, description, failingUrl)
                    cancelLoadTimeout()
                    showOfflineHostPicker(failingUrl ?: "", description ?: "Host offline ou inacessível")
                }
            }

            webChromeClient = object : WebChromeClient() {
                override fun getDefaultVideoPoster(): Bitmap {
                    return Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
                }

                override fun onPermissionRequest(request: PermissionRequest?) {
                    runOnUiThread {
                        request?.grant(request.resources)
                    }
                }
            }
        }

        setContentView(webView)

        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val savedUrl = prefs.getString(KEY_LAST_URL, null)
        val startUrl = if (!savedUrl.isNullOrBlank()) savedUrl else TAILSCALE_URL
        if (startUrl.contains("100.x.y.z")) {
            showOfflineHostPicker("", "Informe o endereço do seu computador (Tailscale ou LAN)")
        } else {
            webView.loadUrl(startUrl)
        }
    }

    private fun scheduleLoadTimeout(targetUrl: String) {
        cancelLoadTimeout()
        val r = Runnable {
            if (!pageLoadedOk) {
                webView.stopLoading()
                showOfflineHostPicker(targetUrl, "Tempo esgotado ao alcançar o host. Escolha outra máquina ou tente novamente.")
            }
        }
        loadTimeoutRunnable = r
        mainHandler.postDelayed(r, 6500L)
    }

    private fun cancelLoadTimeout() {
        loadTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
        loadTimeoutRunnable = null
    }

    private fun saveKnownUrl(url: String) {
        val clean = url.trim()
        if (!clean.startsWith("http")) return
        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val current = prefs.getStringSet(KEY_KNOWN_URLS, emptySet())?.toMutableSet() ?: mutableSetOf()
        current.add(clean)
        prefs.edit()
            .putString(KEY_LAST_URL, clean)
            .putStringSet(KEY_KNOWN_URLS, current)
            .apply()
    }

    private fun getKnownUrls(): List<String> {
        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val set = prefs.getStringSet(KEY_KNOWN_URLS, emptySet()) ?: emptySet()
        val list = set.filter { it.startsWith("http") && !it.contains("100.x.y.z") }.toMutableList()
        val last = prefs.getString(KEY_LAST_URL, null)
        if (!last.isNullOrBlank() && last.startsWith("http") && !last.contains("100.x.y.z")) {
            list.remove(last)
            list.add(0, last)
        }
        return list
    }

    private fun showOfflineHostPicker(failedUrl: String, reason: String) {
        val known = getKnownUrls()
        val escapedReason = reason.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
        val escapedFailed = failedUrl.replace("\"", "&quot;")
        val chipsHtml = known.joinToString("") { u ->
            val label = u.replace(Regex("^https?://"), "").replace(Regex("/\\?token=.*$"), "")
            val safeU = u.replace("'", "\\'")
            "<button class='chip' onclick=\"openUrl('$safeU')\">$label</button>"
        }

        val html = """
            <!DOCTYPE html>
            <html lang="pt-BR">
            <head>
              <meta charset="UTF-8" />
              <meta name="viewport" content="width=device-width, initial-scale=1.0, user-scalable=no" />
              <style>
                * { box-sizing: border-box; font-family: -apple-system, BlinkMacSystemFont, Roboto, sans-serif; }
                body {
                  margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
                  padding: 20px; color: #fff;
                  background: radial-gradient(circle at 50% 25%, #1d203c, #05060b 70%);
                }
                .card {
                  width: min(92vw, 400px); padding: 24px 20px; border-radius: 28px; text-align: center;
                  background: linear-gradient(155deg, rgba(255,255,255,0.14), rgba(20,22,34,0.82));
                  border: 1px solid rgba(255,255,255,0.24);
                  box-shadow: 0 24px 56px rgba(0,0,0,0.6), inset 0 1px 0 rgba(255,255,255,0.34);
                }
                .badge {
                  display: inline-block; font-size: 10px; font-weight: 700; letter-spacing: 0.14em;
                  padding: 4px 10px; border-radius: 999px; color: #9cebff;
                  background: rgba(100,210,255,0.12); border: 1px solid rgba(100,210,255,0.28);
                }
                h1 { margin: 10px 0 6px; font-size: 24px; letter-spacing: -0.02em; }
                p { margin: 0 0 16px; font-size: 13px; color: rgba(235,235,245,0.7); line-height: 1.4; }
                .chips { display: flex; flex-wrap: wrap; justify-content: center; gap: 8px; margin-bottom: 16px; }
                .chip {
                  border: 1px solid rgba(100,210,255,0.38); background: rgba(100,210,255,0.14);
                  color: #fff; border-radius: 999px; padding: 8px 14px; font-size: 12.5px; font-weight: 600;
                }
                input {
                  width: 100%; border-radius: 14px; border: 1px solid rgba(255,255,255,0.2);
                  background: rgba(255,255,255,0.08); color: #fff; padding: 11px 13px;
                  font-size: 14px; margin-bottom: 10px; outline: none;
                }
                .row { display: flex; gap: 8px; }
                .btn {
                  flex: 1; border: none; border-radius: 14px; padding: 12px; font-size: 14px;
                  font-weight: 600; color: #fff; background: #0A84FF;
                }
                .btn-sec { background: rgba(255,255,255,0.14); }
              </style>
            </head>
            <body>
              <div class="card">
                <div class="badge">LIQUID GLASS REMOTE</div>
                <h1>AnyDask</h1>
                <p>$escapedReason</p>
                ${if (chipsHtml.isNotEmpty()) "<div class='chips'>$chipsHtml</div>" else ""}
                <input id="u" type="text" placeholder="http://100.x.y.z:8787/?token=..." value="$escapedFailed" />
                <div class="row">
                  <button class="btn" onclick="go()">Conectar</button>
                </div>
              </div>
              <script>
                function openUrl(u) { window.AnyDaskNative.openHostUrl(u); }
                function go() {
                  var v = document.getElementById('u').value.trim();
                  if (!v) return;
                  if (!/^https?:\/\//i.test(v)) v = 'http://' + v;
                  window.AnyDaskNative.openHostUrl(v);
                }
              </script>
            </body>
            </html>
        """.trimIndent()

        runOnUiThread {
            webView.loadDataWithBaseURL("about:blank", html, "text/html", "UTF-8", null)
        }
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) enableImmersiveMode()
    }

    private fun enableImmersiveMode() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        val controller = WindowInsetsControllerCompat(window, window.decorView)
        controller.hide(WindowInsetsCompat.Type.systemBars())
        controller.systemBarsBehavior =
            WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
    }

    private fun stopRecorderQuietly() {
        isRecordingVoice = false
        try {
            mediaRecorder?.stop()
        } catch (_: Exception) {
        }
        try {
            mediaRecorder?.release()
        } catch (_: Exception) {
        }
        mediaRecorder = null
    }

    override fun onDestroy() {
        cancelLoadTimeout()
        stopRecorderQuietly()
        super.onDestroy()
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (!pageLoadedOk) {
            webView.stopLoading()
            cancelLoadTimeout()
            showOfflineHostPicker(webView.url ?: "", "Escolha uma máquina para conectar")
            return
        }
        if (webView.canGoBack()) {
            webView.goBack()
        } else {
            super.onBackPressed()
        }
    }

    inner class NativeBridge {
        @JavascriptInterface
        fun isNativeApp(): Boolean = true

        @JavascriptInterface
        fun hasNativeVoice(): Boolean = true

        @JavascriptInterface
        fun rememberHostUrl(url: String) {
            saveKnownUrl(url)
        }

        @JavascriptInterface
        fun openHostUrl(url: String) {
            runOnUiThread {
                saveKnownUrl(url)
                webView.loadUrl(url)
            }
        }

        @JavascriptInterface
        fun startNativeVoice(): Boolean {
            if (ContextCompat.checkSelfPermission(this@MainActivity, Manifest.permission.RECORD_AUDIO)
                != PackageManager.PERMISSION_GRANTED
            ) {
                runOnUiThread {
                    ActivityCompat.requestPermissions(
                        this@MainActivity,
                        arrayOf(Manifest.permission.RECORD_AUDIO),
                        REQ_AUDIO
                    )
                }
                return false
            }
            return try {
                stopRecorderQuietly()
                val out = File(cacheDir, "anydask_voice_${System.currentTimeMillis()}.m4a")
                val mr = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                    MediaRecorder(this@MainActivity)
                } else {
                    @Suppress("DEPRECATION")
                    MediaRecorder()
                }
                mr.setAudioSource(MediaRecorder.AudioSource.MIC)
                mr.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
                mr.setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
                mr.setAudioSamplingRate(16000)
                mr.setAudioEncodingBitRate(32000)
                mr.setOutputFile(out.absolutePath)
                mr.prepare()
                mr.start()
                mediaRecorder = mr
                voiceFile = out
                isRecordingVoice = true
                true
            } catch (_: Exception) {
                stopRecorderQuietly()
                false
            }
        }

        @JavascriptInterface
        fun stopNativeVoice(cancel: Boolean) {
            val file = voiceFile
            val wasRec = isRecordingVoice
            stopRecorderQuietly()
            if (!wasRec || file == null || !file.exists()) return

            if (cancel) {
                file.delete()
                return
            }

            Thread {
                try {
                    val bytes = file.readBytes()
                    file.delete()
                    if (bytes.size > 512) {
                        val b64 = Base64.encodeToString(bytes, Base64.NO_WRAP)
                        runOnUiThread {
                            webView.evaluateJavascript(
                                "window.__onNativeVoiceAudio && window.__onNativeVoiceAudio('$b64','audio/mp4');",
                                null
                            )
                        }
                    }
                } catch (_: Exception) {
                    try { file.delete() } catch (_: Exception) {}
                }
            }.start()
        }

        @JavascriptInterface
        fun toggleOrientation() {
            runOnUiThread {
                isLandscape = !isLandscape
                requestedOrientation = if (isLandscape) {
                    ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
                } else {
                    ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
                }
                enableImmersiveMode()
            }
        }

        @JavascriptInterface
        fun haptic(ms: Long) {
            val dur = ms.coerceIn(5L, 80L)
            try {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                    val vm = getSystemService(Context.VIBRATOR_MANAGER_SERVICE) as VibratorManager
                    vm.defaultVibrator.vibrate(
                        VibrationEffect.createOneShot(dur, VibrationEffect.DEFAULT_AMPLITUDE)
                    )
                } else {
                    @Suppress("DEPRECATION")
                    val v = getSystemService(Context.VIBRATOR_SERVICE) as Vibrator
                    v.vibrate(VibrationEffect.createOneShot(dur, VibrationEffect.DEFAULT_AMPLITUDE))
                }
            } catch (_: Exception) {
            }
        }
    }
}
