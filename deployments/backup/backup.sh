#!/bin/sh
# Copies every database of the PostgreSQL server (ТЗ 4.2). Each run makes a directory
# /backups/<UTC time> with one dump per database and the roles.
#
#   backup.sh        repeats every BACKUP_INTERVAL seconds; the data lost in a failure is at most that
#   backup.sh once   makes one copy and exits
#
# The connection comes from PGHOST, PGUSER and PGPASSWORD.
set -u

DIR=${BACKUP_DIR:-/backups}
INTERVAL=${BACKUP_INTERVAL:-600}
KEEP_HOURS=${BACKUP_KEEP_HOURS:-72}

log() { echo "$(date -u +%FT%TZ) $*"; }

copy() {
	dir=$1
	pg_dumpall --globals-only >"$dir/globals.sql" || return 1
	databases=$(psql -d postgres -Atc "SELECT datname FROM pg_database WHERE NOT datistemplate") || return 1
	for db in $databases; do
		case $db in *_verify) continue ;; esac
		pg_dump --format=custom --file="$dir/$db.dump" "$db" || return 1
	done
}

backup() {
	stamp=$(date -u +%Y%m%dT%H%M%SZ)
	# An unfinished copy keeps a name that restore never picks.
	tmp="$DIR/.partial-$stamp"
	mkdir -p "$tmp" || return 1
	if copy "$tmp" && mv "$tmp" "$DIR/$stamp"; then
		log "backup $stamp done, $(du -sh "$DIR/$stamp" | cut -f1)"
		touch /tmp/last-success
		# Old copies go only after a new one has succeeded.
		find "$DIR" -mindepth 1 -maxdepth 1 -type d -name '2*' -mmin +$((KEEP_HOURS * 60)) -exec rm -rf {} +
		return 0
	fi
	rm -rf "$tmp"
	log "backup $stamp FAILED" >&2
	return 1
}

if [ "${1:-}" = once ]; then
	backup
	exit
fi
log "a backup every ${INTERVAL}s, kept for ${KEEP_HOURS}h in $DIR"
while true; do
	# After a failure try again soon: the window of possible loss is already open.
	if backup; then sleep "$INTERVAL"; else sleep 60; fi
done
