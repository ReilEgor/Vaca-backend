#!/bin/sh
# Brings a backup of backup.sh back.
#
#   restore.sh <name|latest> verify   restores into temporary databases and drops them; changes nothing
#   restore.sh <name|latest> --yes    REPLACES the databases; stop the application services first
set -eu

DIR=${BACKUP_DIR:-/backups}
name=${1:?usage: restore.sh <name|latest> verify|--yes}
mode=${2:?usage: restore.sh <name|latest> verify|--yes}

if [ "$name" = latest ]; then
	name=$(find "$DIR" -mindepth 1 -maxdepth 1 -type d -name '2*' | sort | tail -n 1)
	name=${name##*/}
fi
src="$DIR/$name"
[ -n "$name" ] && [ -f "$src/globals.sql" ] || {
	echo "error: no backup $src" >&2
	exit 1
}
started=$(date +%s)

case $mode in
verify)
	for dump in "$src"/*.dump; do
		db=$(basename "$dump" .dump)
		scratch="${db}_verify"
		dropdb --if-exists --force "$scratch"
		createdb "$scratch"
		pg_restore --exit-on-error --no-owner --dbname="$scratch" "$dump"
		tables=$(psql -d "$scratch" -Atc "SELECT COUNT(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')")
		# Counts the rows for real: the statistics of a fresh database are empty.
		rows=$(psql -d "$scratch" -Atc "SELECT COALESCE(SUM((xpath('/row/c/text()', query_to_xml(format('SELECT COUNT(*) AS c FROM %I.%I', schemaname, tablename), false, true, '')))[1]::text::bigint), 0) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')")
		dropdb --force "$scratch"
		echo "$db: $tables tables, $rows rows restore cleanly"
	done
	;;
--yes)
	# Existing roles make errors here, which are expected.
	psql -d postgres -q -f "$src/globals.sql" >/dev/null 2>&1 || true
	for dump in "$src"/*.dump; do
		db=$(basename "$dump" .dump)
		if [ "$db" = postgres ]; then
			pg_restore --clean --if-exists --single-transaction --dbname=postgres "$dump"
		else
			dropdb --if-exists --force "$db"
			pg_restore --exit-on-error --create --dbname=template1 "$dump"
		fi
		echo "$db: restored"
	done
	;;
*)
	echo "error: the second argument must be verify or --yes" >&2
	exit 1
	;;
esac
echo "backup $name, $mode, took $(($(date +%s) - started))s"
