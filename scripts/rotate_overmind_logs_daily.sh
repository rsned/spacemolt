#!/usr/bin/env bash
# Daily overmind log rotation (cron). Rotates every data/overmind/*-overmind.log
# in place via rotate_overmind_log.sh (no overmind restart), then prunes
# archives older than KEEP_DAYS.
#
# crontab: 15 23 * * * /home/robert/spacemolt/spacemolt/scripts/rotate_overmind_logs_daily.sh
#   23:15 local, before the 00:00 Back In Time backup, so it backs up small live logs.
set -euo pipefail

KEEP_DAYS=${KEEP_DAYS:-30}
repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"
archive=data/overmind/log-archive
mkdir -p "$archive"

exec >>"$archive/rotate.log" 2>&1
echo "== $(date -u +%Y-%m-%dT%H:%M:%SZ) rotation start"

# Skip empty logs; nice/ionice so the fleet does not feel the compression.
logs=()
for f in data/overmind/*-overmind.log; do
  [ -s "$f" ] && logs+=("$f")
done
if [ ${#logs[@]} -gt 0 ]; then
  nice -n19 ionice -c2 -n7 scripts/rotate_overmind_log.sh "${logs[@]}"
fi

find "$archive" -name '*.log.zst' -mtime "+$KEEP_DAYS" -print -delete
echo "== $(date -u +%Y-%m-%dT%H:%M:%SZ) rotation done"
