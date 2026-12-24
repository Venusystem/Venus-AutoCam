# syntax=docker/dockerfile:1
# Venus Guard backup runner: pg_dump 16 + age + gpg, nightly schedule.
FROM postgres:19-bookworm
RUN apt-get update \
 && apt-get install -y --no-install-recommends age gnupg ca-certificates \
 && rm -rf /var/lib/apt/lists/*
COPY scripts/backup.sh scripts/restore.sh /usr/local/bin/
COPY deploy/backup/backup-scheduler.sh /usr/local/bin/backup-scheduler.sh
RUN chmod 0755 /usr/local/bin/backup.sh /usr/local/bin/restore.sh /usr/local/bin/backup-scheduler.sh \
 && mkdir -p /backups && chown postgres:postgres /backups
USER postgres
ENV BACKUP_DIR=/backups GNUPGHOME=/tmp/gnupg
ENTRYPOINT ["/usr/local/bin/backup-scheduler.sh"]
