#!/usr/bin/env bash
# Runs scripts/backup.sh once a day at BACKUP_HOUR_UTC (default 02:00 UTC).
# Set BACKUP_RUN_ON_START=1 to take an immediate backup when the container starts.
set -euo pipefail

hour="${BACKUP_HOUR_UTC:-2}"
if ! [[ "$hour" =~ ^([0-9]|1[0-9]|2[0-3])$ ]]; then
  echo "backup-scheduler: BACKUP_HOUR_UTC must be 0-23, got '$hour'" >&2
  exit 2
fi

run_backup() {
  if /usr/local/bin/backup.sh; then
    echo "backup-scheduler: backup OK at $(date -u +%FT%TZ)"
  else
    # Keep the scheduler alive; monitoring should alert on stale backups
    # (see docs/BACKUP_RESTORE.md "Monitoring").
    echo "backup-scheduler: backup FAILED at $(date -u +%FT%TZ)" >&2
  fi
}

if [[ "${BACKUP_RUN_ON_START:-0}" == "1" ]]; then
  run_backup
fi

while true; do
  now=$(date -u +%s)
  next=$(date -u -d "today ${hour}:00" +%s)
  if (( next <= now )); then
    next=$(date -u -d "tomorrow ${hour}:00" +%s)
  fi
  echo "backup-scheduler: next backup at $(date -u -d "@$next" +%FT%TZ)"
  sleep $(( next - now ))
  run_backup
done
