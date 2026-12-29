#!/bin/bash
# run_all.sh — запускает все четыре этапа последовательно
# Использование:
#   ./run_all.sh           # все четыре этапа
#   ./run_all.sh 2         # начать с этапа 2
#   ./run_all.sh 3         # сборка и перевод
#   ./run_all.sh 4         # только перевод (final_epg.xml.gz -> final_epgRU.xml.gz)

set -e

WORK_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$WORK_DIR"
[ -f ./env.sh ] && . ./env.sh

FROM=${1:-1}

log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*"; }

clean() {
    case $FROM in
        1)
            log "cleaning: epg_sources/ epg_match/ matched.json"
            rm -rf epg_sources/ epg_match/ matched.json
            ;;
        2)
            log "cleaning: epg_match/ matched.json"
            rm -rf epg_match/ matched.json
            ;;
    esac
}

run_step() {
    local num=$1 bin=$2 desc=$3
    if [ "$num" -lt "$FROM" ]; then
        log "skip step $num: $desc"
        return
    fi
    echo ""
    echo "============================================================"
    log "step $num: $desc"
    echo "============================================================"
    t0=$(date +%s)
    "$WORK_DIR/$bin"
    t1=$(date +%s)
    log "✓ $bin done in $(( t1 - t0 )) sec"
}

final_cleanup() {
    log "cleaning up (always runs, even on failure)..."
    rm -rf epg_sources/ epg_match/ matched.json
    rm -f /tmp/epg_build_*.xml
}
trap final_cleanup EXIT

log "start (from step $FROM)"
clean

run_step 1 epg_download_bin "Скачивание EPG источников"
run_step 2 epg_match_bin    "Поиск совпадений с плейлистом"
run_step 3 epg_extract_bin  "Извлечение и сборка финального EPG"

# История размера EPG: одна строка на запуск в epg_history.log. Если каналов или
# программ стало заметно меньше, чем в прошлой строке (по умолчанию -5%), пишем
# предупреждение: так видно, что источник отдал пустой или обрезанный файл.
EPG_GZ="${EPG_GZ:-/var/www/html/final_epg.xml.gz}"
HIST="$WORK_DIR/epg_history.log"
if [ 3 -ge "$FROM" ] && [ -f "$EPG_GZ" ]; then
    ch=$(zcat "$EPG_GZ" | grep -c '<channel ' || true)
    pr=$(zcat "$EPG_GZ" | grep -c '<programme ' || true)
    if [ -f "$HIST" ]; then
        read -r _ _ pch ppr < <(tail -n 1 "$HIST" | tr '=' ' ' | awk '{print $1, $2, $4, $6}')
        if [ -n "$pch" ] && [ -n "$ppr" ] && [ "$pch" -gt 0 ] && [ "$ppr" -gt 0 ]; then
            if [ $(( ch * 100 )) -lt $(( pch * 95 )) ] || [ $(( pr * 100 )) -lt $(( ppr * 95 )) ]; then
                log "WARNING: EPG shrank more than 5%: channels $pch -> $ch, programmes $ppr -> $pr"
            fi
        fi
    fi
    echo "$(date '+%Y-%m-%d %H:%M') channels=$ch programmes=$pr" >> "$HIST"
    log "EPG size: channels=$ch programmes=$pr"
fi

# Шаг 4 не критичный: final_epg.xml.gz к этому моменту уже собран. Если перевод
# упал, прежний final_epgRU.xml.gz остаётся на месте (бинарник пишет через
# временный файл), поэтому не прерываем скрипт и только пишем предупреждение.
if [ 4 -ge "$FROM" ]; then
    echo ""
    echo "============================================================"
    log "step 4: Перевод названий программ на русский"
    echo "============================================================"
    t0=$(date +%s)
    if "$WORK_DIR/epg_translate_bin"; then
        t1=$(date +%s)
        log "✓ epg_translate_bin done in $(( t1 - t0 )) sec"
    else
        log "WARNING: epg_translate_bin failed, previous final_epgRU.xml.gz kept"
    fi
else
    log "skip step 4: Перевод названий программ на русский"
fi

log "ALL DONE"
