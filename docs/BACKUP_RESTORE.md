# Backup and restore

Scope: the cloud PostgreSQL database (all tenants, users, incidents,
notifications, audit). Edge agents keep their own SQLite state/outbox on the
site PC; it is rebuilt automatically and is not backed up centrally (see §6).

## 1. What is backed up

`scripts/backup.sh` (run nightly by the Compose `backup` profile):

- `pg_dump --format=custom` of the `venusguard` database — consistent snapshot,
  includes schema, RLS policies, sequences and data;
- verified immediately with `pg_restore --list` (must contain TABLE DATA entries);
- optional roles dump (`pg_dumpall --globals-only --no-role-passwords`);
- optional encryption with **age** (`BACKUP_AGE_RECIPIENT`) or **gpg**
  (`BACKUP_GPG_RECIPIENT`, public key in `deploy/backup/keys`). Only public keys
  are on the server; the private key is kept offline (password manager / HSM /
  printed and in a safe) by two named people;
- a `.sha256` per file and `latest.json` (time, size, table count, encryption);
- files are created mode 0600 in a private temp dir and renamed atomically;
- retention: files matching `venusguard-*` older than `BACKUP_RETENTION_DAYS`
  (default 14) are deleted; nothing else in the directory is touched.

Settings (in `.env`): `BACKUP_RETENTION_DAYS`, `BACKUP_HOUR_UTC` (default 2),
`BACKUP_HOST_DIR` (default `./backups`), `BACKUP_AGE_RECIPIENT`,
`BACKUP_GPG_RECIPIENT`, `BACKUP_GPG_PUBLIC_KEY_FILE`, `BACKUP_GLOBALS`.

Targets: **RPO 24 h** (nightly), **RTO 2 h** for a single-VM deployment. For a
smaller RPO add PostgreSQL WAL archiving / PITR (e.g. pgBackRest or a managed
database) — not part of this repository yet.

## 2. Off-host copies (required)

A backup on the same VM does not survive losing the VM. Copy
`BACKUP_HOST_DIR` off-host daily, e.g. with `rclone sync` or `restic` to
object storage in another region with object-lock/versioning, using
credentials that can write but not delete. Encrypt (age/gpg) before the data
leaves the host.

## 3. Taking a backup manually

```bash
docker compose --profile backup run --rm --entrypoint backup.sh backup
cat backups/latest.json
```

Without Compose (any host with PostgreSQL 16 client tools):

```bash
PGHOST=... PGUSER=venus PGDATABASE=venusguard PGPASSWORD=... \
BACKUP_DIR=/srv/backups BACKUP_AGE_RECIPIENT=age1... scripts/backup.sh
```

## 4. Restoring

`scripts/restore.sh` never drops anything. It restores into an **existing,
empty** database, verifies the checksum, decrypts, restores in a single
transaction (all or nothing) and prints exact row counts for every table plus
the number of RLS-enabled tables and policies. Without `--confirm` it is a dry run.

### 4.1 Restore drill (non-destructive; do this monthly)

```bash
docker compose exec db createdb -U venus venusguard_drill
docker compose --profile backup run --rm \
  -e AGE_IDENTITY_FILE=/keys/drill.agekey -v /secure/drill.agekey:/keys/drill.agekey:ro \
  --entrypoint restore.sh backup \
  --file /backups/venusguard-20261217T020000Z.dump.age --target-db venusguard_drill --confirm
# compare counts with production for the same tables (expect production >= backup)
docker compose exec db dropdb -U venus venusguard_drill
```

Record date, file, duration and counts in `docs/TEST_PLAN.md` (BR-2).

### 4.2 Disaster recovery (production database lost or corrupted)

1. Stop writers: `docker compose stop cloud web` (agents buffer events locally
   and resend later — nothing is lost on the edge while the cloud is down).
2. Choose the backup (normally the newest; earlier if corruption predates it).
3. Create an empty database and restore:
   ```bash
   docker compose exec db createdb -U venus venusguard_restored
   docker compose --profile backup run --rm ... --entrypoint restore.sh backup \
     --file /backups/<file> --target-db venusguard_restored --confirm --counts-out /backups/restored-counts.tsv
   ```
4. Swap: `ALTER DATABASE venusguard RENAME TO venusguard_broken_<date>;`
   `ALTER DATABASE venusguard_restored RENAME TO venusguard;` (no connections may
   be open to either database).
5. `docker compose up -d migrate cloud web` and check `/healthz`, the admin
   overview and one company dashboard.
6. Agents reconnect and replay their outboxes; the cloud's per-agent sequence
   dedupe ignores events it already has. Events newer than the backup are
   re-ingested from agent outboxes if the agents still hold them; data not held
   by agents (user changes, acknowledgements, notifications) since the backup
   is lost — communicate the window to customers.
7. Keep `venusguard_broken_<date>` until the incident review is complete.

### 4.3 Restoring into a different cluster

The dump keeps object ownership. If the original roles do not exist, either
restore `*.globals.sql` first (roles without passwords; set passwords
afterwards) or use `--no-owner` and re-apply ownership/grants. **RLS relies on
the application role not owning the tables (or on `FORCE ROW LEVEL SECURITY`)**
— after `--no-owner` re-check ownership, then run the tenant-isolation test
suite against the restored database before using it.

Row counts are taken as the restoring user; a superuser or table owner
bypasses RLS (without FORCE), so counts are complete. If you restore as a
non-owner role, counts of RLS tables will be filtered.

## 5. Verification and testing

- Automated: `make backup-test` (`scripts/test-backup-restore.sh`) creates a
  throw-away PostgreSQL 16 cluster on port 5544 with a multi-tenant RLS schema
  (6 tables, 7,122 rows), backs it up plain, age- and gpg-encrypted, restores
  each into a fresh database and compares per-table row counts, a content
  checksum, sequence values and RLS policies; it also checks that dry runs and
  non-empty targets are refused, tampered files are rejected and retention only
  deletes old `venusguard-*` files. It runs in CI (`scripts` job).
- Manual: monthly restore drill (§4.1) on production backups; quarterly full DR
  exercise (§4.2) on a staging VM, timed against the RTO.

## 6. Edge data

Each agent stores its state, outbox, DPAPI-protected token and credential vault
under `C:\ProgramData\VenusGuard`. If a site PC is lost: install on a new PC,
enroll with a new code (new agent identity), re-enter camera credentials, and
revoke the old agent in the web app. Do not copy `edge.db` between machines
(sequence numbers are tied to the agent identity; DPAPI data is machine-bound).

## 7. Monitoring backups

Alert if `backups/latest.json.created_at` is older than 26 hours, if the
backup container logs `backup FAILED`, or if the newest file is much smaller
than the previous one. The off-host copy job should alert separately.
