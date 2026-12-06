package com.anydask.app

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.media.MediaRecorder
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.text.InputType
import android.util.Base64
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.webkit.JavascriptInterface
import android.webkit.PermissionRequest
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import java.io.File

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private lateinit var nativeOverlay: ScrollView
    private lateinit var statusText: TextView
    private lateinit var urlInput: EditText
    private lateinit var tokenInput: EditText
    private lateinit var chipsContainer: LinearLayout
    private lateinit var connectBtn: Button

    private var isLandscape = false
    private var mediaRecorder: MediaRecorder? = null
    private var voiceFile: File? = null
    private var isRecordingVoice = false
    private val mainHandler = Handler(Looper.getMainLooper())
    private var pageLoadedOk = false
    private var hadLoadError = false
    private var loadTimeoutRunnable: Runnable? = null

    companion object {
        private const val PREFS_NAME = "anydask_native_prefs"
        private const val KEY_LAST_URL = "last_host_url"
        private const val KEY_KNOWN_URLS = "known_host_urls"
        private const val REQ_AUDIO = 1001
    }

    private fun dp(v: Int): Int =
        TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), resources.displayMetrics).toInt()

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        enableImmersiveMode()

        if (ContextCompat.checkSelfPermission(this, Manifest.permission.RECORD_AUDIO)
            != PackageManager.PERMISSION_GRANTED
        ) {
            ActivityCompat.requestPermissions(this, arrayOf(Manifest.permission.RECORD_AUDIO), REQ_AUDIO)
        }

        val root = FrameLayout(this).apply {
            setBackgroundColor(Color.parseColor("#060811"))
        }

        webView = WebView(this).apply {
            setBackgroundColor(Color.BLACK)
            overScrollMode = View.OVER_SCROLL_NEVER
            isHorizontalScrollBarEnabled = false
            isVerticalScrollBarEnabled = false

            settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                @Suppress("DEPRECATION")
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
                        hadLoadError = false
                        scheduleLoadTimeout(url)
                    }
                }

                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    if (!url.isNullOrBlank() && url.startsWith("http") && !hadLoadError) {
                        pageLoadedOk = true
                        cancelLoadTimeout()
                        saveKnownUrl(url)
                        runOnUiThread {
                            nativeOverlay.visibility = View.GONE
                        }
                    }
                }

                override fun onReceivedError(
                    view: WebView?,
                    request: WebResourceRequest?,
                    error: WebResourceError?
                ) {
                    super.onReceivedError(view, request, error)
                    if (request == null || request.isForMainFrame) {
                        hadLoadError = true
                        cancelLoadTimeout()
                        val desc = error?.description?.toString() ?: "Host offline ou inacessível"
                        val failed = request?.url?.toString() ?: ""
                        showNativePicker(failed, "Não foi possível conectar ($desc). Verifique se o Host está aberto no computador e se o Tailscale/Wi-Fi está ligado.")
                    }
                }

                @Suppress("DEPRECATION")
                override fun onReceivedError(
                    view: WebView?,
                    errorCode: Int,
                    description: String?,
                    failingUrl: String?
                ) {
                    super.onReceivedError(view, errorCode, description, failingUrl)
                    hadLoadError = true
                    cancelLoadTimeout()
                    showNativePicker(
                        failingUrl ?: "",
                        "Não foi possível conectar (${description ?: "erro $errorCode"}). Verifique se o Host está aberto e se o Tailscale/Wi-Fi está ativo."
                    )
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

        nativeOverlay = buildNativeOverlay()

        root.addView(
            webView,
            FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )
        )
        root.addView(
            nativeOverlay,
            FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )
        )

        setContentView(root)

        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val savedUrl = prefs.getString(KEY_LAST_URL, null)
        if (!savedUrl.isNullOrBlank() && savedUrl.startsWith("http") && !savedUrl.contains("100.x.y.z")) {
            startConnecting(savedUrl)
        } else {
            showNativePicker("", "Informe o endereço do seu PC ou Mac (Tailscale ou Wi-Fi local) e o token exibido no terminal.")
        }
    }

    private fun buildNativeOverlay(): ScrollView {
        val scroll = ScrollView(this).apply {
            isFillViewport = true
            background = GradientDrawable(
                GradientDrawable.Orientation.TOP_BOTTOM,
                intArrayOf(Color.parseColor("#161A33"), Color.parseColor("#060811"))
            )
        }

        val wrapper = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(dp(22), dp(36), dp(22), dp(36))
        }

        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(22), dp(24), dp(22), dp(24))
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#CC141724"))
                cornerRadius = dp(28).toFloat()
                setStroke(dp(1), Color.parseColor("#44FFFFFF"))
            }
        }

        val badge = TextView(this).apply {
            text = "LIQUID GLASS REMOTE"
            setTextColor(Color.parseColor("#9CEBFF"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 10f)
            typeface = Typeface.DEFAULT_BOLD
            letterSpacing = 0.14f
            setPadding(dp(12), dp(5), dp(12), dp(5))
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#2264D2FF"))
                cornerRadius = dp(99).toFloat()
                setStroke(dp(1), Color.parseColor("#4864D2FF"))
            }
        }

        val title = TextView(this).apply {
            text = "AnyDask"
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 26f)
            typeface = Typeface.DEFAULT_BOLD
            setPadding(0, dp(12), 0, dp(4))
        }

        statusText = TextView(this).apply {
            text = "Conectando..."
            setTextColor(Color.parseColor("#B8EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
            gravity = Gravity.CENTER
            setPadding(0, dp(4), 0, dp(16))
        }

        chipsContainer = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(0, 0, 0, dp(10))
        }

        val inputBg = {
            GradientDrawable().apply {
                setColor(Color.parseColor("#1AFFFFFF"))
                cornerRadius = dp(14).toFloat()
                setStroke(dp(1), Color.parseColor("#33FFFFFF"))
            }
        }

        val urlLabel = TextView(this).apply {
            text = "Endereço do Host (ex: 100.x.y.z:8787 ou 192.168.0.108:8787)"
            setTextColor(Color.parseColor("#A6EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(6) }
        }

        urlInput = EditText(this).apply {
            hint = "http://192.168.0.108:8787"
            setHintTextColor(Color.parseColor("#66FFFFFF"))
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            setSingleLine(true)
            setPadding(dp(14), dp(12), dp(14), dp(12))
            background = inputBg()
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(12) }
        }

        val tokenLabel = TextView(this).apply {
            text = "Token de Pareamento (opcional se já incluído na URL)"
            setTextColor(Color.parseColor("#A6EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(6) }
        }

        tokenInput = EditText(this).apply {
            hint = "Cole o token exibido no terminal do PC ou Mac"
            setHintTextColor(Color.parseColor("#66FFFFFF"))
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
            setSingleLine(true)
            setPadding(dp(14), dp(12), dp(14), dp(12))
            background = inputBg()
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(16) }
        }

        connectBtn = Button(this).apply {
            text = "Conectar"
            isAllCaps = false
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            typeface = Typeface.DEFAULT_BOLD
            setPadding(dp(18), dp(13), dp(18), dp(13))
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#0A84FF"))
                cornerRadius = dp(14).toFloat()
            }
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            )
            setOnClickListener {
                val rawUrl = urlInput.text.toString().trim()
                val tok = tokenInput.text.toString().trim()
                if (rawUrl.isEmpty()) {
                    statusText.text = "Digite o endereço IP e porta do computador."
                    return@setOnClickListener
                }
                var full = rawUrl
                if (!full.startsWith("http://", true) && !full.startsWith("https://", true)) {
                    full = "http://$full"
                }
                if (tok.isNotEmpty() && !full.contains("token=")) {
                    full = full.trimEnd('/') + "/?token=$tok"
                }
                startConnecting(full)
            }
        }

        card.addView(badge)
        card.addView(title)
        card.addView(statusText)
        card.addView(chipsContainer, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT
        ))
        card.addView(urlLabel)
        card.addView(urlInput)
        card.addView(tokenLabel)
        card.addView(tokenInput)
        card.addView(connectBtn)

        wrapper.addView(
            card,
            LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            )
        )
        scroll.addView(wrapper)
        return scroll
    }

    private fun startConnecting(targetUrl: String) {
        runOnUiThread {
            val cleanDisplay = targetUrl.replace(Regex("/\\?token=.*$"), "")
            statusText.text = "Conectando em $cleanDisplay..."
            refreshChips()
            nativeOverlay.visibility = View.VISIBLE
            webView.stopLoading()
            webView.loadUrl(targetUrl)
        }
    }

    private fun showNativePicker(failedUrl: String, reason: String) {
        runOnUiThread {
            statusText.text = reason
            if (failedUrl.isNotBlank() && !failedUrl.contains("100.x.y.z")) {
                val base = failedUrl.substringBefore("?").trimEnd('/')
                val tok = if (failedUrl.contains("token=")) failedUrl.substringAfter("token=").substringBefore("&") else ""
                if (urlInput.text.isNullOrBlank()) urlInput.setText(base)
                if (tok.isNotBlank() && tokenInput.text.isNullOrBlank()) tokenInput.setText(tok)
            }
            refreshChips()
            nativeOverlay.visibility = View.VISIBLE
        }
    }

    private fun refreshChips() {
        chipsContainer.removeAllViews()
        val known = getKnownUrls()
        if (known.isEmpty()) return

        val header = TextView(this).apply {
            text = "Máquinas recentes (toque para conectar)"
            setTextColor(Color.parseColor("#99EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(6) }
        }
        chipsContainer.addView(header)

        for (u in known) {
            val label = u.replace(Regex("^https?://"), "").replace(Regex("/\\?token=.*$"), "")
            val chipBtn = Button(this).apply {
                text = label
                isAllCaps = false
                setTextColor(Color.WHITE)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                setPadding(dp(14), dp(10), dp(14), dp(10))
                background = GradientDrawable().apply {
                    setColor(Color.parseColor("#2464D2FF"))
                    cornerRadius = dp(12).toFloat()
                    setStroke(dp(1), Color.parseColor("#6664D2FF"))
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(8) }
                setOnClickListener {
                    startConnecting(u)
                }
            }
            chipsContainer.addView(chipBtn)
        }
    }

    private fun scheduleLoadTimeout(targetUrl: String) {
        cancelLoadTimeout()
        val r = Runnable {
            if (!pageLoadedOk) {
                hadLoadError = true
                webView.stopLoading()
                showNativePicker(
                    targetUrl,
                    "Tempo esgotado ao conectar. Confira se o Host está aberto no PC/Mac e se o Tailscale ou Wi-Fi está ativo."
                )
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
        if (!clean.startsWith("http") || clean.contains("100.x.y.z")) return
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
        if (!pageLoadedOk || nativeOverlay.visibility == View.VISIBLE) {
            if (!pageLoadedOk) {
                webView.stopLoading()
                cancelLoadTimeout()
                showNativePicker(webView.url ?: "", "Escolha uma máquina ou informe outro endereço.")
                return
            }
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
            startConnecting(url)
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
