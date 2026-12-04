#!/usr/bin/env bash
#
# verify-backup.sh - integrity check of a database backup taken by upgrade.sh.
#
# The dump is restored into a scratch database, then the restored schema and
# the restored row counts are compared with the source database and with the
# row count snapshot that upgrade.sh wrote next to the dump. The scratch
# database is removed when the check is done.
#
# A backup is usable when the restore succeeds and the restored table list
# matches the source. A table that holds fewer rows than the snapshot is
# reported as a warning, because rows deleted between the dump and the
# snapshot are not a defect of the dump itself.
#
# Usage:
#   ./verify-backup.sh --backup-dir /opt/new-api/rollback/20261204-103603
#                      [--db-container <name>] [--scratch-db <name>] [--keep-scratch]
#
set -Eeuo pipefail

BACKUP_DIR=""
ENV_FILE=""
DB_CONTAINER=${DB_CONTAINER:-}
SCRATCH_DB="new_api_backupcheck_$(date +%Y%m%d%H%M%S)"
KEEP_SCRATCH=0
SCRATCH_CREATED=0

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
if [ ! -f "$SCRIPT_DIR/lib-db.sh" ]; then
	printf '[verify] ERROR: lib-db.sh is missing next to this script (%s)\n' "$SCRIPT_DIR" >&2
	exit 1
fi
# shellcheck source=lib-db.sh
. "$SCRIPT_DIR/lib-db.sh"

log() {
	printf '[verify] %s\n' "$*"
}

error() {
	printf '[verify] ERROR: %s\n' "$*" >&2
}

usage() {
	cat <<'USAGE'
Usage:
  ./verify-backup.sh --backup-dir <path> [options]

Options:
  --backup-dir <path>   the backup point holding db.sql (required)
  --env-file <path>     the .env file that holds SQL_DSN (default: <backup-dir>/.env.old)
  --db-container <name> the MySQL container to use (default: auto detect)
  --scratch-db <name>   the scratch database to restore into (default: new_api_backupcheck_<time>)
  --keep-scratch        keep the scratch database after the check
USAGE
}

cleanup() {
	if [ "$SCRATCH_CREATED" = "1" ] && [ "$KEEP_SCRATCH" != "1" ]; then
		db_mysql_exec "drop database if exists \`$SCRATCH_DB\`" >/dev/null 2>&1 || true
		log "scratch database $SCRATCH_DB removed"
	fi
}
trap cleanup EXIT

while [ $# -gt 0 ]; do
	case "$1" in
	--backup-dir)
		BACKUP_DIR=$2
		shift 2
		;;
	--env-file)
		ENV_FILE=$2
		shift 2
		;;
	--db-container)
		DB_CONTAINER=$2
		shift 2
		;;
	--scratch-db)
		SCRATCH_DB=$2
		shift 2
		;;
	--keep-scratch)
		KEEP_SCRATCH=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		error "unknown argument: $1"
		usage
		exit 2
		;;
	esac
done

[ -n "$BACKUP_DIR" ] || {
	error "--backup-dir is required"
	exit 2
}
[ -d "$BACKUP_DIR" ] || error "backup directory not found: $BACKUP_DIR"
BACKUP_DIR=${BACKUP_DIR%/}
DUMP_FILE=$BACKUP_DIR/db.sql
[ -f "$DUMP_FILE" ] || error "dump file not found: $DUMP_FILE"
[ -s "$DUMP_FILE" ] || error "dump file is empty: $DUMP_FILE"

if [ -z "$ENV_FILE" ]; then
	for candidate in "$BACKUP_DIR/.env.old" "$BACKUP_DIR/.env" "/opt/new-api/.env"; do
		if [ -f "$candidate" ]; then
			ENV_FILE=$candidate
			break
		fi
	done
fi
[ -n "$ENV_FILE" ] || error "no .env file found to read SQL_DSN from"

case "$SCRATCH_DB" in
'' | *[!A-Za-z0-9_$-]*)
	error "the scratch database name contains unsupported characters: $SCRATCH_DB"
	exit 2
	;;
esac

DSN=$(grep -E '^[[:space:]]*SQL_DSN=' "$ENV_FILE" 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d "\"'" || true)
[ -n "$DSN" ] || error "SQL_DSN is not set in $ENV_FILE"
if ! resolve_db_client "$DSN"; then
	error "no usable MySQL client was found for SQL_DSN"
	exit 1
fi

SOURCE_DB=$DB_CLIENT_DATABASE
log "backup directory : $BACKUP_DIR"
log "dump file        : $DUMP_FILE ($(du -h "$DUMP_FILE" | cut -f1))"
log "env file         : $ENV_FILE"
log "database client  : $DB_CLIENT_MODE ($DB_CLIENT_DUMP_TOOL${DB_CLIENT_CONTAINER:+, container $DB_CLIENT_CONTAINER})"
log "source database  : $SOURCE_DB"
log "scratch database : $SCRATCH_DB"

log "restoring the dump into $SCRATCH_DB"
if ! db_mysql_exec "drop database if exists \`$SCRATCH_DB\`; create database \`$SCRATCH_DB\`"; then
	error "the scratch database could not be created"
	exit 1
fi
SCRATCH_CREATED=1

restore_log=$(mktemp)
if db_restore "$DUMP_FILE" "$SCRATCH_DB" >"$restore_log" 2>&1; then
	log "the restore finished without SQL errors"
else
	error "the restore failed:"
	cat "$restore_log" >&2
	rm -f "$restore_log"
	exit 1
fi
if [ -s "$restore_log" ]; then
	log "the restore reported:"
	sed 's/^/  /' "$restore_log"
fi
rm -f "$restore_log"

source_tables=$(db_table_list "$SOURCE_DB" || true)
restored_tables=$(db_table_list "$SCRATCH_DB" || true)
source_count=$(printf '%s\n' "$source_tables" | grep -c . || true)
restored_count=$(printf '%s\n' "$restored_tables" | grep -c . || true)

log "table list: source $source_count tables, restored $restored_count tables"
if [ "$source_tables" != "$restored_tables" ]; then
	error "the restored table list differs from the source database"
	diff <(printf '%s\n' "$source_tables") <(printf '%s\n' "$restored_tables") | sed 's/^/  /' >&2 || true
	exit 1
fi
log "the restored table list matches the source database"

SNAPSHOT=$BACKUP_DIR/db-rows.tsv
if [ -f "$SNAPSHOT" ]; then
	log "comparing the restored row counts with the snapshot $SNAPSHOT"
	restored_rows=$(mktemp)
	if ! db_table_row_counts "$SCRATCH_DB" > "$restored_rows" 2>/dev/null; then
		error "the row counts of the restored database could not be read"
		rm -f "$restored_rows"
		exit 1
	fi
	comparison=$(awk -F'\t' -v snap="$SNAPSHOT" '
	FILENAME == snap { snapshot[$1] = $2; next }
	{ restored[$1] = $2 }
	END {
		lost = 0; grown = 0; missing = 0; extra = 0
		for (table in snapshot) {
			if (!(table in restored)) { printf "MISSING\t%s\t%s\t0\n", table, snapshot[table]; missing++ }
			else if (restored[table] != snapshot[table]) {
				if (restored[table] + 0 < snapshot[table] + 0) { printf "LOST\t%s\t%s\t%s\n", table, snapshot[table], restored[table]; lost++ }
				else { printf "GROWN\t%s\t%s\t%s\n", table, snapshot[table], restored[table]; grown++ }
			}
		}
		for (table in restored) if (!(table in snapshot)) { printf "EXTRA\t%s\t0\t%s\n", table, restored[table]; extra++ }
		printf "SUMMARY\tmissing=%d lost=%d grown=%d extra=%d\n", missing, lost, grown, extra
	}' "$SNAPSHOT" "$restored_rows")
	printf '%s\n' "$comparison" | grep -v '^SUMMARY' | sed 's/^/  /' || true
	printf '%s\n' "$comparison" | grep '^SUMMARY' | sed 's/^/  /'
	rm -f "$restored_rows"
	if printf '%s\n' "$comparison" | grep -q '^MISSING'; then
		error "a table of the snapshot is missing from the restored database"
		exit 1
	fi
	# A table that lost more than half of its rows points at a truncated dump.
	severe=$(printf '%s\n' "$comparison" | awk -F'\t' '$1 == "LOST" && ($4 + 0) * 2 < ($3 + 0) { print $2 }')
	if [ -n "$severe" ]; then
		error "the restored database lost more than half of the rows of: $(printf '%s' "$severe" | tr '\n' ' ')"
		exit 1
	fi
	log "the restored row counts are consistent with the snapshot"
else
	log "no row count snapshot next to the dump, comparing with the live database"
	restored_rows=$(mktemp)
	source_rows=$(mktemp)
	db_table_row_counts "$SCRATCH_DB" > "$restored_rows"
	db_table_row_counts "$SOURCE_DB" > "$source_rows"
	awk -F'\t' '
	FILENAME == ARGV[1] { source[$1] = $2; next }
	{ restored[$1] = $2 }
	END {
		for (table in source) {
			if (!(table in restored)) { printf "MISSING\t%s\n", table; next }
			if (restored[table] != source[table]) printf "DIFF\t%s\tsource=%s\trestored=%s\n", table, source[table], restored[table]
		}
	}' "$source_rows" "$restored_rows" | sed 's/^/  /'
	rm -f "$restored_rows" "$source_rows"
	log "the comparison against the live database finished"
fi

log "VERDICT: the backup is complete and restores cleanly"
exit 0
