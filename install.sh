#!/usr/bin/env bash
# install.sh — установка зависимостей и сборка EpgGo_Grabber.
# Использование:  sudo ./install.sh [--cron] [--nginx] [--out-dir /var/www/html]
#   --cron      добавить запуск в cron (04:00 и 12:00 по времени сервера)
#   --nginx     поставить nginx и отдавать итоговые файлы по HTTP
#   --playlist-url URL  ссылка на мастер-плейлист (сохраняется в playlist_url.txt)
#   --out-dir   куда писать final_epg.xml.gz и final_epgRU.xml.gz (по умолчанию /var/www/html)
# Скрипт можно запускать повторно: уже сделанное пропускается.
set -euo pipefail

cd "$(dirname "$0")"
APP_DIR="$(pwd)"
OUT_DIR="/var/www/html"
WANT_CRON=0
WANT_NGINX=0
PLAYLIST_URL=""
GO_VERSION="1.22.10"

while [ $# -gt 0 ]; do
  case "$1" in
    --cron)    WANT_CRON=1 ;;
    --nginx)   WANT_NGINX=1 ;;
    --playlist-url) PLAYLIST_URL="${2:?--playlist-url требует ссылку}"; shift ;;
    --out-dir) OUT_DIR="${2:?--out-dir требует путь}"; shift ;;
    -h|--help) sed -n 2,8p "$0"; exit 0 ;;
    *) echo "неизвестный параметр: $1"; exit 1 ;;
  esac
  shift
done

log() { echo "[install] $*"; }
SUDO=""
if [ "$(id -u)" -ne 0 ]; then
  command -v sudo >/dev/null 2>&1 && SUDO="sudo" || { echo "нужен root или sudo"; exit 1; }
fi

# ---------- 1. системные пакеты ----------
PKGS="curl ca-certificates gzip tar make git cron"
[ "$WANT_NGINX" = 1 ] && PKGS="$PKGS nginx"
if command -v apt-get >/dev/null 2>&1; then
  log "apt: $PKGS"
  $SUDO apt-get update -qq
  $SUDO apt-get install -y -qq $PKGS
elif command -v dnf >/dev/null 2>&1; then
  log "dnf: $PKGS"
  $SUDO dnf install -y -q ${PKGS/cron/cronie}
  $SUDO systemctl enable --now crond >/dev/null 2>&1 || true
elif command -v yum >/dev/null 2>&1; then
  log "yum: $PKGS"
  $SUDO yum install -y -q ${PKGS/cron/cronie}
  $SUDO systemctl enable --now crond >/dev/null 2>&1 || true
else
  echo "не найден apt/dnf/yum: поставьте вручную $PKGS и Go >= 1.21"
fi

# ---------- 2. Go >= 1.21 ----------
need_go=1
if command -v go >/dev/null 2>&1; then
  v="$(go version | sed -E 's/.*go([0-9]+)\.([0-9]+).*/\1 \2/')"
  set -- $v
  if [ "$1" -gt 1 ] || { [ "$1" -eq 1 ] && [ "$2" -ge 21 ]; }; then need_go=0; fi
fi
if [ "$need_go" = 1 ]; then
  case "$(uname -m)" in
    x86_64|amd64)  GOARCH=amd64 ;;
    aarch64|arm64) GOARCH=arm64 ;;
    *) echo "неизвестная архитектура $(uname -m): поставьте Go вручную"; exit 1 ;;
  esac
  log "ставлю Go $GO_VERSION ($GOARCH) в /usr/local/go"
  curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${GOARCH}.tar.gz" -o /tmp/go.tgz
  $SUDO rm -rf /usr/local/go
  $SUDO tar -C /usr/local -xzf /tmp/go.tgz
  rm -f /tmp/go.tgz
  $SUDO ln -sf /usr/local/go/bin/go /usr/local/bin/go
fi
log "$(go version)"

# ---------- 3. сборка ----------
log "сборка бинарников"
make all
log "тесты"
go test ./... >/dev/null && log "тесты прошли"

# ---------- 4. конфиги из примеров ----------
[ -f sources.txt ]       || { cp sources.example.txt sources.txt;           log "создан sources.txt (добавьте свои источники)"; }
[ -f name_aliases.txt ]  || { cp name_aliases.example.txt name_aliases.txt; log "создан name_aliases.txt"; }
[ -n "$PLAYLIST_URL" ] && { echo "$PLAYLIST_URL" > playlist_url.txt; chmod 600 playlist_url.txt; log "ссылка на плейлист сохранена в playlist_url.txt"; }
[ -f playlist.m3u8 ]     || { cp playlist.example.m3u8 playlist.m3u8;       log "создан ТЕСТОВЫЙ playlist.m3u8: замените своим"; }

# ---------- 5. папка результата ----------
$SUDO mkdir -p "$OUT_DIR"
$SUDO chown "$(id -un)" "$OUT_DIR" 2>/dev/null || true
log "результат будет в $OUT_DIR"

# параметры запуска для cron и ручного запуска
cat > env.sh <<EOF
# подключается из run_all.sh и cron
export EPG_OUT="$OUT_DIR/final_epg.xml.gz"
export EPG_OUT_RU="$OUT_DIR/final_epgRU.xml.gz"
export EPG_GZ="\$EPG_OUT"
export EPG_KEEP_DAYS_BACK=3
export EPG_KEEP_DAYS_AHEAD=4
EOF
log "записан env.sh"

# ---------- 6. nginx (по желанию) ----------
if [ "$WANT_NGINX" = 1 ]; then
  $SUDO systemctl enable --now nginx >/dev/null 2>&1 || true
  log "nginx запущен: файлы в $OUT_DIR отдаются по http://<сервер>/final_epgRU.xml.gz (если OUT_DIR = корень nginx)"
fi

# ---------- 7. cron (по желанию) ----------
if [ "$WANT_CRON" = 1 ]; then
  LINE="0 4,12 * * * cd $APP_DIR && ./run_all.sh >> $APP_DIR/epg_cron.log 2>&1"
  if crontab -l 2>/dev/null | grep -qF "$APP_DIR && ./run_all.sh"; then
    log "cron уже настроен"
  else
    ( crontab -l 2>/dev/null; echo "$LINE" ) | crontab -
    log "добавлено в cron: $LINE"
  fi
fi

echo
log "готово. Дальше:"
echo "  1) плейлист: впишите ссылку в $APP_DIR/playlist_url.txt или положите файл $APP_DIR/playlist.m3u8"
echo "  2) впишите свои источники в sources.txt"
echo "  3) запуск:  ./run_all.sh"
