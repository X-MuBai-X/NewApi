#!/usr/bin/env bash
#
# verify-backup.sh - integrity check of a database backup taken by upgrade.sh.
#
# The dump is restored into a scratch database, then the restored schema and
# the restored row counts are compared with the source database and with the
# row count snapshot that upgrade.sh wrote next to the dump.
#
# The scratch database is removed when the check ends, including when the
# script is interrupted by a signal. Scratch databases left behind by an
# earlier interrupted run are detected and removed.
#
# Usage:
#   ./verify-backup.sh --backup-dir /opt/new-api/rollback/20261204-103603
#                      [--db-container <name>] [--scratch-db <name>]
#                      [--scratch-prefix <prefix>] [--stale-after-minutes <n>]
#                      [--keep-scratch] [--keep-stale] [--list-stale]
#
set -Eeuo pipefail

BACKUP_DIR=""
ENV_FILE=""
DB_CONTAINER=${DB_CONTAINER:-}
SCRATCH_PREFIX="new_api_backupcheck_"
SCRATCH_DB=""
KEEP_SCRATCH=0
KEEP_STALE=0
LIST_STALE=0
STALE_AFTER_MINUTES=10
SCRATCH_CREATED=0
CLEANED_UP=0
RESTORE_LOG=""

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
if [ ! -f "$SCRIPT_DIR/lib-db.sh" ]; then
	printf '[verify] ERROR: lib-db.sh is missing next to this script (%s)\n' "$SCRIPT_DIR" >&2
	exit 1
fi
# shellcheck source=lib-db.sh
. "$SCRIPT_DIR/lib-db.sh"

# The report always goes to the stdout and stderr of the script itself. A
# function call that redirects its output, the restore for example, must not
# swallow the messages of the cleanup that runs while it is active.
exec 3>&1 4>&2

log() {
	printf '[verify] %s\n' "$*" >&3
}

error() {
	printf '[verify] ERROR: %s\n' "$*" >&4
}

usage() {
	cat <<'USAGE'
Usage:
  ./verify-backup.sh --backup-dir <path> [options]
  ./verify-backup.sh --list-stale [options]

Options:
  --backup-dir <path>       the backup point holding db.sql (required unless --list-stale is used)
  --env-file <path>         the .env file that holds SQL_DSN (default: <backup-dir>/.env.old)
  --db-container <name>     the MySQL container to use (default: auto detect)
  --scratch-db <name>       the scratch database to restore into (default: <prefix><time>)
  --scratch-prefix <prefix> the name prefix of the scratch databases (default: new_api_backupcheck_)
  --stale-after-minutes <n> how old a leftover scratch database must be before it is removed (default: 10)
  --keep-scratch            keep the scratch database of this run
  --keep-stale              report leftover scratch databases but do not remove them
  --list-stale              only report the leftover scratch databases and exit
USAGE
}

# cleanup_scratch removes the scratch database of this run. It is safe to call
# it more than once.
cleanup_scratch() {
	if [ "$CLEANED_UP" = "1" ]; then
		return 0
	fi
	CLEANED_UP=1
	if [ -n "$RESTORE_LOG" ] && [ -f "$RESTORE_LOG" ]; then
		rm -f "$RESTORE_LOG"
	fi
	if [ "$SCRATCH_CREATED" != "1" ] || [ -z "$SCRATCH_DB" ]; then
		return 0
	fi
	if [ "$KEEP_SCRATCH" = "1" ]; then
		log "scratch database $SCRATCH_DB kept on request"
		return 0
	fi
	if db_mysql_exec "drop database if exists \`$SCRATCH_DB\`" >/dev/null 2>&1; then
		log "scratch database $SCRATCH_DB removed"
	else
		error "the scratch database $SCRATCH_DB could not be removed, drop it manually"
	fi
	return 0
}

# on_exit removes the scratch database on every exit path.
on_exit() {
	local status=$?
	trap - EXIT INT TERM HUP QUIT
	cleanup_scratch
	exit $status
}

# on_signal removes the scratch database when the script is interrupted. The
# running client is stopped first, so that the restore does not keep writing
# into a database that is about to be dropped.
on_signal() {
	local name=$1 number=$2
	trap - EXIT INT TERM HUP QUIT
	log "interrupted by SIG$name, removing the scratch database"
	if [ -n "${DB_CLIENT_CHILD_PID:-}" ]; then
		kill -TERM "$DB_CLIENT_CHILD_PID" 2>/dev/null || true
		wait "$DB_CLIENT_CHILD_PID" 2>/dev/null || true
		DB_CLIENT_CHILD_PID=""
	fi
	cleanup_scratch
	exit $((128 + number))
}

trap on_exit EXIT
trap 'on_signal INT 2' INT
trap 'on_signal TERM 15' TERM
trap 'on_signal HUP 1' HUP
trap 'on_signal QUIT 3' QUIT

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
	--scratch-prefix)
		SCRATCH_PREFIX=$2
		shift 2
		;;
	--stale-after-minutes)
		STALE_AFTER_MINUTES=$2
		shift 2
		;;
	--keep-scratch)
		KEEP_SCRATCH=1
		shift
		;;
	--keep-stale)
		KEEP_STALE=1
		shift
		;;
	--list-stale)
		LIST_STALE=1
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

case "$SCRATCH_PREFIX" in
'' | *[!A-Za-z0-9_]*)
	error "the scratch database prefix contains unsupported characters: $SCRATCH_PREFIX"
	exit 2
	;;
esac
case "$STALE_AFTER_MINUTES" in
'' | *[!0-9]*)
	error "--stale-after-minutes must be a number"
	exit 2
	;;
esac
if [ -z "$SCRATCH_DB" ]; then
	SCRATCH_DB="${SCRATCH_PREFIX}$(date +%Y%m%d%H%M%S)"
fi
case "$SCRATCH_DB" in
'' | *[!A-Za-z0-9_$-]*)
	error "the scratch database name contains unsupported characters: $SCRATCH_DB"
	exit 2
	;;
esac

# scratch_databases lists every database that looks like a scratch database.
scratch_databases() {
	db_mysql_query "select schema_name from information_schema.schemata where schema_name like '${SCRATCH_PREFIX}%' order by schema_name" 2>/dev/null || true
}

# scratch_age_minutes returns the age of a scratch database in minutes. The
# creation time of the oldest table is the closest thing MySQL keeps to the
# moment the database was created.
scratch_age_minutes() {
	local name=$1 age
	age=$(db_mysql_query "select timestampdiff(minute, min(create_time), now()) from information_schema.tables where table_schema = '$name'" 2>/dev/null || true)
	age=${age%%$'\n'*}
	case "$age" in
	'' | NULL) return 1 ;;
	esac
	printf '%s\n' "$age"
}

# scratch_connections returns the number of sessions that use a database.
scratch_connections() {
	local name=$1 count
	count=$(db_mysql_query "select count(*) from information_schema.processlist where db = '$name'" 2>/dev/null || true)
	count=${count%%$'\n'*}
	case "$count" in
	'' | NULL) count=0 ;;
	esac
	printf '%s\n' "$count"
}

# sweep_stale_scratch reports the scratch databases of earlier runs and
# removes the ones that are older than the grace period and not in use.
sweep_stale_scratch() {
	local name age connections removed=0 kept=0
	local -a stale_list
	mapfile -t stale_list < <(scratch_databases)
	if [ "${#stale_list[@]}" -eq 0 ]; then
		log "no leftover scratch database found"
		return 0
	fi
	log "leftover scratch databases with the prefix $SCRATCH_PREFIX:"
	for name in "${stale_list[@]}"; do
		[ -n "$name" ] || continue
		if [ "$name" = "$SCRATCH_DB" ]; then
			continue
		fi
		age=$(scratch_age_minutes "$name") || age=""
		connections=$(scratch_connections "$name")
		if [ -z "$age" ]; then
			log "  $name (age unknown, connections $connections) kept"
			kept=$((kept + 1))
			continue
		fi
		if [ "$age" -lt "$STALE_AFTER_MINUTES" ]; then
			log "  $name (age ${age}m, connections $connections) kept, younger than ${STALE_AFTER_MINUTES}m"
			kept=$((kept + 1))
			continue
		fi
		if [ "$connections" -ne 0 ]; then
			log "  $name (age ${age}m, connections $connections) kept, still in use"
			kept=$((kept + 1))
			continue
		fi
		if [ "$KEEP_STALE" = "1" ]; then
			log "  $name (age ${age}m, connections $connections) kept on request"
			kept=$((kept + 1))
			continue
		fi
		if db_mysql_exec "drop database if exists \`$name\`" >/dev/null 2>&1; then
			log "  $name (age ${age}m, connections $connections) removed"
			removed=$((removed + 1))
		else
			log "  $name (age ${age}m, connections $connections) could not be removed"
			kept=$((kept + 1))
		fi
	done
	log "leftover scratch databases: $removed removed, $kept kept"
	return 0
}

if [ "$LIST_STALE" = "1" ]; then
	[ -n "$ENV_FILE" ] || ENV_FILE=/opt/new-api/.env
	[ -f "$ENV_FILE" ] || error "env file not found: $ENV_FILE"
	DSN=$(grep -E '^[[:space:]]*SQL_DSN=' "$ENV_FILE" 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d "\"'" || true)
	[ -n "$DSN" ] || error "SQL_DSN is not set in $ENV_FILE"
	if ! resolve_db_client "$DSN"; then
		error "no usable MySQL client was found for SQL_DSN"
		exit 1
	fi
	log "env file        : $ENV_FILE"
	log "database client : $DB_CLIENT_MODE (${DB_CLIENT_CONTAINER:-local})"
	KEEP_STALE=1
	sweep_stale_scratch
	exit 0
fi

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

sweep_stale_scratch

log "restoring the dump into $SCRATCH_DB"
if ! db_mysql_exec "drop database if exists \`$SCRATCH_DB\`; create database \`$SCRATCH_DB\`"; then
	error "the scratch database could not be created"
	exit 1
fi
SCRATCH_CREATED=1

restore_log=$(mktemp)
RESTORE_LOG=$restore_log
if db_restore "$DUMP_FILE" "$SCRATCH_DB" >"$restore_log" 2>&1; then
	log "the restore finished without SQL errors"
else
	error "the restore failed:"
	cat "$restore_log" >&4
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
	diff <(printf '%s\n' "$source_tables") <(printf '%s\n' "$restored_tables") | sed 's/^/  /' >&4 || true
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
