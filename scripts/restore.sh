#!/usr/bin/env bash
# Venus Guard PostgreSQL restore.
#
# Restores a backup produced by scripts/backup.sh into a TARGET database and
# prints verification row counts. It never drops anything: the target must be
# an existing, EMPTY database (create it first, e.g. `createdb venusguard_restore`),
# unless --allow-nonempty is given.
#
# Usage:
#   restore.sh --file BACKUP [--target-db NAME_OR_URL] --confirm
#              [--no-owner] [--allow-nonempty] [--counts-out FILE] [--expect-counts FILE]
#
#   --file           .dump, .dump.age or .dump.gpg. A sibling .sha256 is verified if present.
#   --target-db      database name or postgres:// URL (default: $PGDATABASE).
#                    Other connection settings come from PG* variables.
#   --confirm        required; without it the script only prints what it would do.
#   --no-owner       do not restore object ownership (use when restoring into a cluster
#                    where the original roles do not exist; RLS relies on the app role NOT
#                    owning tables, so re-check ownership/grants afterwards).
#   --counts-out     write "schema.table<TAB>rows" for every table to FILE.
#   --expect-counts  compare against a previous --counts-out file; exit 3 on mismatch.
#
# Decryption: AGE_IDENTITY_FILE=/path/to/age.key for .age files; gpg uses its
# normal keyring/agent for .gpg files.
set -euo pipefail
umask 077

log() { printf '%s restore: %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }
die() { log "ERROR: $*"; exit 1; }
PG_BIN="${PG_BIN:-}"
pgbin() { if [[ -n "$PG_BIN" ]]; then printf '%s/%s' "$PG_BIN" "$1"; else printf '%s' "$1"; fi; }

file="" target="${PGDATABASE:-}" confirm=0 no_owner=0 allow_nonempty=0 counts_out="" expect=""
while (( $# )); do
  case "$1" in
    --file) file="${2:?}"; shift 2 ;;
    --target-db) target="${2:?}"; shift 2 ;;
    --confirm) confirm=1; shift ;;
    --no-owner) no_owner=1; shift ;;
    --allow-nonempty) allow_nonempty=1; shift ;;
    --counts-out) counts_out="${2:?}"; shift 2 ;;
    --expect-counts) expect="${2:?}"; shift 2 ;;
    -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done
[[ -n "$file" ]] || die "--file is required"
[[ -f "$file" ]] || die "backup file not found: $file"
[[ -n "$target" ]] || die "--target-db (or PGDATABASE) is required"

psql_t() { "$(pgbin psql)" --no-psqlrc --no-password -X -v ON_ERROR_STOP=1 -At --dbname="$target" "$@"; }

# 1. Integrity of the stored file.
if [[ -f "$file.sha256" ]]; then
  (cd "$(dirname "$file")" && sha256sum --check --status -- "$(basename "$file").sha256") \
    || die "checksum mismatch for $file"
  log "checksum OK"
else
  log "WARNING: no $file.sha256; integrity not verified"
fi

work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
archive="$file"
case "$file" in
  *.age)
    [[ -n "${AGE_IDENTITY_FILE:-}" ]] || die "AGE_IDENTITY_FILE is required to decrypt $file"
    archive="$work/restore.dump"
    age --decrypt --identity "$AGE_IDENTITY_FILE" --output "$archive" "$file" ;;
  *.gpg)
    archive="$work/restore.dump"
    gpg --batch --quiet --decrypt --output "$archive" "$file" ;;
esac

"$(pgbin pg_restore)" --list "$archive" > "$work/toc.txt" || die "archive unreadable"
expected_tables=$(grep -c ' TABLE DATA ' "$work/toc.txt" || true)
log "archive has $expected_tables TABLE DATA entries"

# 2. Target must exist and (by default) be empty.
psql_t -c 'select 1' >/dev/null || die "cannot connect to target database"
existing=$(psql_t -c "select count(*) from pg_class c join pg_namespace n on n.oid=c.relnamespace where c.relkind in ('r','p') and n.nspname not in ('pg_catalog','information_schema') and n.nspname not like 'pg_toast%'")
if (( existing > 0 && allow_nonempty == 0 )); then
  die "target database already has $existing table(s); refusing (use a fresh database or --allow-nonempty)"
fi
target_name=$(psql_t -c 'select current_database()')

if (( confirm == 0 )); then
  log "DRY RUN: would restore $file into database '$target_name' ($expected_tables tables). Re-run with --confirm."
  exit 0
fi

# 3. Restore in one transaction: all or nothing.
opts=(--exit-on-error --single-transaction --no-password --dbname="$target")
(( no_owner )) && opts+=(--no-owner)
log "restoring into '$target_name'..."
start=$(date +%s)
"$(pgbin pg_restore)" "${opts[@]}" "$archive"
log "pg_restore finished in $(( $(date +%s) - start ))s"

# 4. Verification: exact row counts for every table, plus RLS policy count.
counts="$work/counts.tsv"
psql_t -F $'\t' > "$counts" <<'SQL'
select format('%I.%I', n.nspname, c.relname),
       (xpath('/row/n/text()', query_to_xml(format('select count(*) as n from %I.%I', n.nspname, c.relname), false, true, '')))[1]::text::bigint
from pg_class c join pg_namespace n on n.oid = c.relnamespace
where c.relkind in ('r','p') and n.nspname not in ('pg_catalog','information_schema') and n.nspname not like 'pg_toast%'
order by 1;
SQL
restored_tables=$(wc -l < "$counts")
policies=$(psql_t -c 'select count(*) from pg_policies')
rls_tables=$(psql_t -c "select count(*) from pg_class where relrowsecurity and relkind in ('r','p')")
log "verification: $restored_tables tables restored (archive had $expected_tables data entries), $rls_tables RLS-enabled tables, $policies policies"
printf 'table\trows\n'; cat "$counts"
[[ -n "$counts_out" ]] && cp -- "$counts" "$counts_out"

if (( restored_tables < expected_tables )); then
  die "fewer tables restored ($restored_tables) than TABLE DATA entries in archive ($expected_tables)"
fi
if [[ -n "$expect" ]]; then
  if diff -u "$expect" "$counts" >&2; then
    log "row counts MATCH $expect"
  else
    log "row counts DIFFER from $expect"
    exit 3
  fi
fi
log "restore complete"
