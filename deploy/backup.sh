#!/usr/bin/env bash
set -euo pipefail

# Hot-backup script for LiteCount SQLite WAL database.
# Uses sqlite3 ".backup" so live reads/writes remain safe without stopping statsd.

DB_PATH="${DB_PATH:-/var/lib/litecount/stats.db}"
BACKUP_DIR="${BACKUP_DIR:-/var/backups/litecount}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"

if ! command -v sqlite3 >/dev/null 2>&1; then
  echo "error: sqlite3 CLI is required for online .backup" >&2
  exit 1
fi

if [[ ! -f "${DB_PATH}" ]]; then
  echo "error: database file not found: ${DB_PATH}" >&2
  exit 1
fi

mkdir -p "${BACKUP_DIR}"
chmod 700 "${BACKUP_DIR}"

STAMP="$(date -u +%Y%m%d-%H%M%S)"
TMP_BACKUP="${BACKUP_DIR}/stats-${STAMP}.db"
FINAL_BACKUP="${TMP_BACKUP}.gz"

sqlite3 "${DB_PATH}" ".timeout 5000" ".backup '${TMP_BACKUP}'"
gzip -f "${TMP_BACKUP}"
chmod 600 "${FINAL_BACKUP}"

find "${BACKUP_DIR}" -type f -name 'stats-*.db.gz' -mtime +"${RETENTION_DAYS}" -delete

echo "backup completed: ${FINAL_BACKUP}"
