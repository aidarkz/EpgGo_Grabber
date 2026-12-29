#!/bin/bash
# Find EPG channel ids by (part of) name in every downloaded source.
# Usage: ./find_channel.sh "sport plus"      (run ./epg_download_bin first)
# Output: file <TAB> channel id <TAB> display-name
cd "$(dirname "$0")"
q="$1"
[ -z "$q" ] && { echo "usage: $0 \"part of channel name\""; exit 1; }
[ -d epg_sources ] || { echo "epg_sources/ not found - run ./epg_download_bin first"; exit 1; }
for f in epg_sources/*; do
  zcat -f "$f" 2>/dev/null | awk -v q="$q" -v f="$(basename "$f")" '
    BEGIN { q = tolower(q) }
    /<channel[ >]/ { if (match($0, /id="[^"]*"/)) id = substr($0, RSTART + 4, RLENGTH - 5) }
    /<display-name/ { n = $0; gsub(/<[^>]*>/, "", n); gsub(/^[ \t]+|[ \t]+$/, "", n)
                      if (index(tolower(n), q) > 0 || index(tolower(id), q) > 0) print f "\t" id "\t" n }'
done
