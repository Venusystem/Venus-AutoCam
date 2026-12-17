#!/usr/bin/env bash
# Scripted backup/restore round-trip test using local PostgreSQL binaries.
#
#   PG_BIN=/usr/lib/postgresql/16/bin bash scripts/test-backup-restore.sh
#
# 1. initdb a throw-away cluster in a temp dir, listening on 127.0.0.1:${TEST_PGPORT:-5544}
# 2. create a multi-tenant sample schema (companies/sites/agents/devices/incidents/
#    audit) with RLS enabled, a sequence, an identity column and sample rows
# 3. run scripts/backup.sh (plain, then age- and gpg-encrypted if installed)
# 4. run scripts/restore.sh into fresh databases
# 5. compare per-table row counts, RLS policies, sequence values and a content checksum
#
# Must not run as root (initdb refuses); as root it re-executes itself as the
# `postgres` user. Everything is removed afterwards.
set -euo pipefail

PG_BIN="${PG_BIN:-/usr/lib/postgresql/16/bin}"
PORT="${TEST_PGPORT:-5544}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [[ "$(id -u)" == "0" ]]; then
  id postgres >/dev/null 2>&1 || { echo "run as a non-root user (no 'postgres' user found)" >&2; exit 1; }
  exec runuser -u postgres -- env PG_BIN="$PG_BIN" TEST_PGPORT="$PORT" PATH="$PATH" bash "$here/test-backup-restore.sh" "$@"
fi

for b in initdb pg_ctl psql pg_dump pg_restore createdb; do
  [[ -x "$PG_BIN/$b" ]] || { echo "missing $PG_BIN/$b" >&2; exit 1; }
done

tmp="$(mktemp -d)"
data="$tmp/data" sock="$tmp/sock" backups="$tmp/backups"
mkdir -p "$sock" "$backups"
cleanup() {
  "$PG_BIN/pg_ctl" -D "$data" -m immediate stop >/dev/null 2>&1 || true
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'echo "FAIL: command failed at line $LINENO" >&2' ERR

step() { printf '\n=== %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

step "initdb + start on port $PORT"
"$PG_BIN/initdb" -D "$data" -U venus --auth=trust -E UTF8 --no-locale >/dev/null
"$PG_BIN/pg_ctl" -D "$data" -l "$tmp/pg.log" -w \
  -o "-p $PORT -k $sock -c listen_addresses=127.0.0.1 -c fsync=off" start >/dev/null
export PGHOST="$sock" PGPORT="$PORT" PGUSER=venus
"$PG_BIN/psql" -X -q -d postgres -c 'select version()' -At

step "create source database with sample tenant data"
"$PG_BIN/createdb" venusguard
"$PG_BIN/psql" -X -q -v ON_ERROR_STOP=1 -d venusguard <<'SQL'
create role venus_app nologin;
create table companies (id text primary key, name text not null, status text not null default 'active');
create table sites (company_id text not null references companies(id), id text not null, name text not null,
                    primary key (company_id, id));
create table agents (id text primary key, company_id text not null references companies(id),
                     site_id text not null, token_hash bytea not null, last_seen timestamptz);
create table devices (company_id text not null, agent_id text not null references agents(id),
                      device_id text not null, kind text not null check (kind in ('camera','nvr')),
                      health text not null, primary key (agent_id, device_id));
create table incidents (id bigint generated always as identity primary key, company_id text not null,
                        device_id text not null, state text not null, started_at timestamptz not null,
                        detail jsonb not null default '{}');
create sequence audit_seq;
create table audit (id bigint primary key default nextval('audit_seq'), company_id text, action text not null,
                    detail jsonb, at timestamptz not null default now());
create index on incidents (company_id, state);

alter table sites enable row level security;
alter table devices enable row level security;
alter table incidents enable row level security;
create policy tenant_sites on sites using (company_id = current_setting('venus.company_id', true));
create policy tenant_devices on devices using (company_id = current_setting('venus.company_id', true));
create policy tenant_incidents on incidents using (company_id = current_setting('venus.company_id', true));
grant select, insert, update on sites, devices, incidents to venus_app;

insert into companies select 'c'||g, 'Company '||g from generate_series(1,5) g;
insert into sites select 'c'||(g%5+1), 's'||g, 'Site '||g from generate_series(1,20) g;
insert into agents select 'a'||g, 'c'||(g%5+1), 's'||g, sha256(('tok'||g)::bytea), now() from generate_series(1,20) g;
insert into devices select 'c'||(g%20%5+1), 'a'||(g%20+1), 'cam-'||g,
       case when g%17=0 then 'nvr' else 'camera' end,
       (array['healthy','offline','degraded','unverified'])[g%4+1] from generate_series(1,1300) g;
insert into incidents (company_id, device_id, state, started_at, detail)
  select 'c'||(g%5+1), 'cam-'||g, (array['suspected','confirmed','resolved'])[g%3+1],
         now() - (g||' minutes')::interval, jsonb_build_object('check','tcp','n',g)
  from generate_series(1,5000) g;
insert into audit (company_id, action, detail) select 'c'||(g%5+1), 'login', '{}' from generate_series(1,777) g;
SQL

checksum_sql="select md5(string_agg(t, '|' order by t)) from (
  select 'c:'||id||name||status t from companies union all
  select 's:'||company_id||id||name from sites union all
  select 'a:'||id||company_id||encode(token_hash,'hex') from agents union all
  select 'd:'||agent_id||device_id||kind||health from devices union all
  select 'i:'||id||company_id||state||detail::text from incidents union all
  select 'u:'||id||action from audit) x"
src_sum=$("$PG_BIN/psql" -X -At -d venusguard -c "$checksum_sql")
src_seq=$("$PG_BIN/psql" -X -At -d venusguard -c "select last_value from audit_seq")

run_case() { # run_case <label> <extra env...>
  local label="$1"; shift
  step "backup ($label)"
  rm -rf -- "${backups:?}"/*
  env "$@" BACKUP_DIR="$backups" PGDATABASE=venusguard PG_BIN="$PG_BIN" BACKUP_RETENTION_DAYS=7 \
    BACKUP_GLOBALS=1 bash "$here/backup.sh"
  ls -l "$backups"
  local dump="" f
  for f in "$backups"/venusguard-*.dump*; do
    [[ "$f" == *.sha256 ]] || { dump="$f"; break; }
  done
  [[ -n "$dump" ]] || fail "no dump produced"
  [[ -f "$dump.sha256" ]] || fail "no checksum produced"
  local mode
  mode=$(stat -c %a "$dump")
  [[ "$mode" == "600" ]] || fail "backup file mode is $mode, expected 600"
  cat "$backups/latest.json"

  local db="restored_${label//-/_}"
  step "restore refuses without --confirm ($label)"
  "$PG_BIN/createdb" "$db"
  env "$@" PG_BIN="$PG_BIN" bash "$here/restore.sh" --file "$dump" --target-db "$db" 2>&1 | tail -n1
  local n
  n=$("$PG_BIN/psql" -X -At -d "$db" -c "select count(*) from pg_tables where schemaname='public'")
  [[ "$n" == "0" ]] || fail "dry run modified the target"

  step "restore source counts snapshot"
  # Counts of the source, in restore.sh's format, to compare against.
  "$PG_BIN/psql" -X -At -F $'\t' -d venusguard > "$tmp/expected.tsv" <<'SQL'
select format('%I.%I', n.nspname, c.relname),
       (xpath('/row/n/text()', query_to_xml(format('select count(*) as n from %I.%I', n.nspname, c.relname), false, true, '')))[1]::text::bigint
from pg_class c join pg_namespace n on n.oid = c.relnamespace
where c.relkind in ('r','p') and n.nspname not in ('pg_catalog','information_schema') and n.nspname not like 'pg_toast%'
order by 1;
SQL

  step "restore --confirm into fresh database '$db' ($label)"
  env "$@" PG_BIN="$PG_BIN" bash "$here/restore.sh" --file "$dump" --target-db "$db" --confirm \
    --expect-counts "$tmp/expected.tsv"

  step "compare content checksum, sequences, RLS ($label)"
  local dst_sum dst_seq pol
  dst_sum=$("$PG_BIN/psql" -X -At -d "$db" -c "$checksum_sql")
  dst_seq=$("$PG_BIN/psql" -X -At -d "$db" -c "select last_value from audit_seq")
  pol=$("$PG_BIN/psql" -X -At -d "$db" -c "select count(*) from pg_policies")
  echo "content md5 source=$src_sum restored=$dst_sum"
  echo "audit_seq   source=$src_seq restored=$dst_seq"
  echo "policies    restored=$pol (expected 3)"
  [[ "$src_sum" == "$dst_sum" ]] || fail "content checksum differs"
  [[ "$src_seq" == "$dst_seq" ]] || fail "sequence value differs"
  [[ "$pol" == "3" ]] || fail "RLS policies missing"

  step "restore refuses a non-empty target ($label)"
  if env "$@" PG_BIN="$PG_BIN" bash "$here/restore.sh" --file "$dump" --target-db "$db" --confirm 2>"$tmp/err"; then
    fail "restore into non-empty database was not refused"
  fi
  tail -n1 "$tmp/err"

  step "tampered backup is rejected ($label)"
  local tampered
  tampered="$tmp/tampered-$(basename "$dump")"
  cp "$dump" "$tampered"; printf 'x' >> "$tampered"
  sed "s#  .*#  $(basename "$tampered")#" "$dump.sha256" > "$tampered.sha256"
  # the checksum file still holds the ORIGINAL hash -> mismatch expected
  "$PG_BIN/createdb" "${db}_t"
  if env "$@" PG_BIN="$PG_BIN" bash "$here/restore.sh" --file "$tampered" --target-db "${db}_t" --confirm 2>"$tmp/err"; then
    fail "tampered backup was accepted"
  fi
  tail -n1 "$tmp/err"
  echo "PASS ($label)"
}

run_case plain

if command -v age >/dev/null && command -v age-keygen >/dev/null; then
  age-keygen -o "$tmp/age.key" 2>/dev/null
  recipient=$(age-keygen -y "$tmp/age.key")
  run_case age BACKUP_AGE_RECIPIENT="$recipient" AGE_IDENTITY_FILE="$tmp/age.key"
  # The encrypted file must not be a readable archive without the key.
  enc=$(find "$backups" -maxdepth 1 -name 'venusguard-*.dump.age' | head -n1)
  if "$PG_BIN/pg_restore" --list "$enc" >/dev/null 2>&1; then fail "encrypted dump is readable as plain archive"; fi
  echo "encrypted archive is opaque without the identity: OK"
else
  echo "SKIP age-encrypted case: age not installed"
fi

if command -v gpg >/dev/null; then
  export GNUPGHOME="$tmp/gnupg"; mkdir -m 700 "$GNUPGHOME"
  gpg --batch --quiet --passphrase '' --quick-gen-key 'Venus Backup Test <backup-test@invalid>' ed25519 cert never
  fpr=$(gpg --batch --list-keys --with-colons backup-test@invalid | awk -F: '/^fpr/{print $10; exit}')
  gpg --batch --quiet --passphrase '' --quick-add-key "$fpr" cv25519 encr never
  run_case gpg BACKUP_GPG_RECIPIENT=backup-test@invalid
else
  echo "SKIP gpg-encrypted case: gpg not installed"
fi

step "retention deletes only old files with our prefix"
touch -d '30 days ago' "$backups/venusguard-20000101T000000Z.dump" "$backups/unrelated-old.txt"
BACKUP_DIR="$backups" PGDATABASE=venusguard PG_BIN="$PG_BIN" BACKUP_RETENTION_DAYS=7 bash "$here/backup.sh"
[[ ! -e "$backups/venusguard-20000101T000000Z.dump" ]] || fail "old backup not pruned"
[[ -e "$backups/unrelated-old.txt" ]] || fail "retention deleted an unrelated file"
echo "retention OK"

printf '\nALL BACKUP/RESTORE TESTS PASSED\n'
