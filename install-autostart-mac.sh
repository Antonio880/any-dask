#!/usr/bin/env bash
set -euo pipefail

REPO_DIR="$(cd "$(dirname "$0")" && pwd)"
PLIST_PATH="$HOME/Library/LaunchAgents/com.anydask.host.plist"
LOG_PATH="$HOME/Library/Logs/anydask-host.log"
BIN_PATH="$REPO_DIR/bin/anydask-host"

if [[ "${1:-}" == "--uninstall" ]]; then
  launchctl unload -w "$PLIST_PATH" 2>/dev/null || true
  rm -f "$PLIST_PATH"
  echo "Auto-start do AnyDask removido do macOS."
  exit 0
fi

if ! command -v go >/dev/null 2>&1; then
  echo "[ERRO] Go nao encontrado. Instale com: brew install go"
  exit 1
fi
if ! command -v ffmpeg >/dev/null 2>&1; then
  echo "[ERRO] FFmpeg nao encontrado. Instale com: brew install ffmpeg"
  exit 1
fi

mkdir -p "$REPO_DIR/bin" "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"

echo "Compilando AnyDask Host Agent para macOS ($(uname -m))..."
(cd "$REPO_DIR/host" && go build -o "$BIN_PATH" ./cmd/anydask-host)

cat > "$PLIST_PATH" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.anydask.host</string>
  <key>ProgramArguments</key>
  <array>
    <string>$BIN_PATH</string>
  </array>
  <key>WorkingDirectory</key>
  <string>$REPO_DIR</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>3</integer>
  <key>StandardOutPath</key>
  <string>$LOG_PATH</string>
  <key>StandardErrorPath</key>
  <string>$LOG_PATH</string>
</dict>
</plist>
EOF

launchctl unload -w "$PLIST_PATH" 2>/dev/null || true
launchctl load -w "$PLIST_PATH"

echo ""
echo "AnyDask instalado como LaunchAgent (auto-start + KeepAlive + anti-sleep via caffeinate)."
echo "Logs em: $LOG_PATH"
echo "Primeira vez no macOS: adicione '$BIN_PATH' em:"
echo "  Ajustes do Sistema -> Privacidade e Seguranca -> Gravacao de Tela e Acessibilidade"
echo "Para remover no futuro: ./install-autostart-mac.sh --uninstall"
