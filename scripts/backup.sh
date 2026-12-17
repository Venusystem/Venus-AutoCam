#!/usr/bin/env bash
# Venus Guard PostgreSQL backup.
#
# Produces, in BACKUP_DIR:
#   venusguard-<UTC timestamp>.dump[.age|.gpg]        pg_dump custom format
#   venusguard-<UTC timestamp>.dump[.age|.gpg].sha256  checksum of the file as stored
#   venusguard-<UTC timestamp>.globals.sql[...]        roles (no passwords), if BACKUP_GLOBALS=1
#   latest.json                                        metadata of the newest successful backup
#
# Connection: standard libpq variables (PGHOST, PGPORT, PGUSER, PGPASSWORD,
# PGDATABASE) or DATABASE_URL. Prefer PG* variables: a URL containing a password
# is visible in the process list while pg_dump runs.
#
# Environment:
#   BACKUP_DIR                 destination directory (required)
#   BACKUP_RETENTION_DAYS      delete backups older than N days (default 14; 0 = keep all)
#   BACKUP_PREFIX              file prefix (default venusguard)
#   BACKUP_AGE_RECIPIENT       age public key (age1...) or path to an age recipients file
#   BACKUP_GPG_RECIPIENT       gpg key id / email to encrypt to (used if no age recipient)
#   BACKUP_GPG_PUBLIC_KEY_FILE armored public key to import before encrypting (optional)
#   BACKUP_GLOBALS             1 = also dump roles with pg_dumpall --globals-only --no-role-passwords
#   PG_BIN                     directory containing pg_dump/pg_restore (default: PATH)
#
# Exit status is non-zero on any failure; partial files are removed.
set -euo pipefail
umask 077

log() { printf '%s backup: %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }
die() { log "ERROR: $*"; exit 1; }

BACKUP_DIR="${BACKUP_DIR:?BACKUP_DIR is required}"
RETENTION="${BACKUP_RETENTION_DAYS:-14}"
PREFIX="${BACKUP_PREFIX:-venusguard}"
PG_BIN="${PG_BIN:-}"
pgbin() { if [[ -n "$PG_BIN" ]]; then printf '%s/%s' "$PG_BIN" "$1"; else printf '%s' "$1"; fi; }

[[ "$RETENTION" =~ ^[0-9]+$ ]] || die "BACKUP_RETENTION_DAYS must be a non-negative integer"
[[ "$PREFIX" =~ ^[A-Za-z0-9_.-]+$ ]] || die "BACKUP_PREFIX contains unsupported characters"

conn_args=()
if [[ -n "${DATABASE_URL:-}" ]]; then
  conn_args=(--dbname="$DATABASE_URL")
fi

# Encryption mode.
enc="none"
if [[ -n "${BACKUP_AGE_RECIPIENT:-}" ]]; then
  command -v age >/dev/null || die "BACKUP_AGE_RECIPIENT set but 'age' is not installed"
  enc="age"
elif [[ -n "${BACKUP_GPG_RECIPIENT:-}" ]]; then
  command -v gpg >/dev/null || die "BACKUP_GPG_RECIPIENT set but 'gpg' is not installed"
  enc="gpg"
  if [[ -n "${BACKUP_GPG_PUBLIC_KEY_FILE:-}" ]]; then
    gpg --batch --quiet --import "$BACKUP_GPG_PUBLIC_KEY_FILE" || die "cannot import $BACKUP_GPG_PUBLIC_KEY_FILE"
  fi
fi

encrypt() { # encrypt <in> <out>
  case "$enc" in
    age)
      if [[ -f "$BACKUP_AGE_RECIPIENT" ]]; then
        age --encrypt --recipients-file "$BACKUP_AGE_RECIPIENT" --output "$2" "$1"
      else
        age --encrypt --recipient "$BACKUP_AGE_RECIPIENT" --output "$2" "$1"
      fi ;;
    gpg)
      gpg --batch --yes --quiet --trust-model always --encrypt \
        --recipient "$BACKUP_GPG_RECIPIENT" --output "$2" "$1" ;;
    *) die "internal: encrypt called with enc=$enc" ;;
  esac
}
suffix() { case "$enc" in age) printf '.age' ;; gpg) printf '.gpg' ;; *) printf '' ;; esac; }

mkdir -p "$BACKUP_DIR"
work="$(mktemp -d "$BACKUP_DIR/.inprogress.XXXXXX")"
cleanup() { rm -rf -- "$work"; }
trap cleanup EXIT

stamp="$(date -u +%Y%m%dT%H%M%SZ)"
base="$PREFIX-$stamp"
plain="$work/$base.dump"

log "starting pg_dump (custom format) -> $base.dump$(suffix)"
start=$(date +%s)
"$(pgbin pg_dump)" "${conn_args[@]}" --format=custom --compress=6 --no-password \
  --file="$plain"

# Sanity check: the archive must be readable and contain table data entries.
toc="$work/toc.txt"
"$(pgbin pg_restore)" --list "$plain" > "$toc" || die "pg_restore --list failed; dump is unreadable"
tables=$(grep -c ' TABLE DATA ' "$toc" || true)
log "archive OK: $tables TABLE DATA entries"

files=("$base.dump")
if [[ "${BACKUP_GLOBALS:-0}" == "1" ]]; then
  # Requires a superuser (the Compose POSTGRES_USER is one). Role passwords are excluded.
  if "$(pgbin pg_dumpall)" "${conn_args[@]}" --globals-only --no-role-passwords --no-password \
       --file="$work/$base.globals.sql" 2>"$work/globals.err"; then
    files+=("$base.globals.sql")
  else
    log "WARNING: pg_dumpall --globals-only failed (not superuser?): $(head -c 300 "$work/globals.err")"
  fi
fi

final_names=()
for f in "${files[@]}"; do
  src="$work/$f"
  if [[ "$enc" != "none" ]]; then
    encrypt "$src" "$src$(suffix)"
    rm -f -- "$src"
    f="$f$(suffix)"
    src="$work/$f"
  fi
  (cd "$work" && sha256sum -- "$f" > "$f.sha256")
  final_names+=("$f" "$f.sha256")
done

# Publish atomically (rename within the same filesystem).
for f in "${final_names[@]}"; do
  mv -- "$work/$f" "$BACKUP_DIR/$f"
done
size=$(stat -c %s "$BACKUP_DIR/$base.dump$(suffix)")
elapsed=$(( $(date +%s) - start ))
cat > "$BACKUP_DIR/latest.json.tmp" <<EOF
{"file":"$base.dump$(suffix)","created_at":"$(date -u +%FT%TZ)","bytes":$size,"table_data_entries":$tables,"encryption":"$enc","seconds":$elapsed}
EOF
mv -- "$BACKUP_DIR/latest.json.tmp" "$BACKUP_DIR/latest.json"
log "wrote $BACKUP_DIR/$base.dump$(suffix) ($size bytes, ${elapsed}s, encryption=$enc)"

# Retention: only touch files matching our own naming pattern.
if (( RETENTION > 0 )); then
  deleted=$(find "$BACKUP_DIR" -maxdepth 1 -type f -name "$PREFIX-*" -mtime "+$RETENTION" -print -delete | wc -l)
  log "retention ${RETENTION}d: deleted $deleted old file(s)"
fi
