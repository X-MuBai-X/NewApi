#!/usr/bin/env bash
#
# upgrade.sh - private deployment upgrade script for the New API gateway.
#
# The script never touches the running service before the new binary has
# passed the configuration preflight check against the target .env file.
# A failed health check restores the previous binary, .env and service state.
#
# The database backup is taken before the service is stopped. The dump client
# is resolved in this order:
#   1. mysqldump on the host
#   2. the mysqldump of the MySQL container that publishes the database port,
#      which always matches the server version
# The dump is verified against the live database before the upgrade proceeds.
# It is then restored into a scratch database by verify-backup.sh, so that the
# upgrade only runs with a backup that is known to restore.
#
# Usage:
#   ./upgrade.sh --binary /opt/new-api/new-api.new [--env-file /opt/new-api/.env]
#                [--keep 5] [--service new-api] [--health-url http://127.0.0.1:3000/api/status]
#                [--min-free-mb 2048] [--db-container <name>] [--skip-db-dump]
#                [--skip-db-verify] [--db-verify-timeout <seconds>]
#                [--backup-only] [--dry-run]
#
set -Eeuo pipefail

APP_DIR=${APP_DIR:-/opt/new-api}
SERVICE=${SERVICE:-new-api}
ENV_FILE=${ENV_FILE:-}
NEW_BINARY=${NEW_BINARY:-}
KEEP=${KEEP:-5}
MIN_FREE_MB=${MIN_FREE_MB:-2048}
HEALTH_URL=${HEALTH_URL:-}
HEALTH_ATTEMPTS=${HEALTH_ATTEMPTS:-30}
HEALTH_INTERVAL=${HEALTH_INTERVAL:-2}
HEALTH_STREAK=${HEALTH_STREAK:-3}
DRY_RUN=${DRY_RUN:-0}
BACKUP_ONLY=${BACKUP_ONLY:-0}
SKIP_DB_DUMP=${SKIP_DB_DUMP:-0}
SKIP_DB_VERIFY=${SKIP_DB_VERIFY:-0}
DB_VERIFY_TIMEOUT=${DB_VERIFY_TIMEOUT:-1800}
DB_CONTAINER=${DB_CONTAINER:-}

STAGE_DIR=""
BACKUP_DIR=""
UPGRADE_IN_PROGRESS=0

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
if [ ! -f "$SCRIPT_DIR/lib-db.sh" ]; then
	printf '[upgrade] ERROR: lib-db.sh is missing next to this script (%s)\n' "$SCRIPT_DIR" >&2
	exit 1
fi
# shellcheck source=lib-db.sh
. "$SCRIPT_DIR/lib-db.sh"

log() {
	printf '[upgrade] %s\n' "$*"
}

fail() {
	printf '[upgrade] ERROR: %s\n' "$*" >&2
	exit 1
}

cleanup() {
	if [ -n "$STAGE_DIR" ] && [ -d "$STAGE_DIR" ]; then
		rm -rf "$STAGE_DIR"
	fi
}
trap cleanup EXIT

# Roll back when an unexpected error interrupts the upgrade.
on_error() {
	local exit_code=$?
	trap - ERR
	if [ "$UPGRADE_IN_PROGRESS" = "1" ]; then
		printf '[upgrade] ERROR: unexpected failure (exit %s), rolling back\n' "$exit_code" >&2
		rollback
	fi
	exit "$exit_code"
}
trap on_error ERR

usage() {
	cat <<'USAGE'
Usage:
  ./upgrade.sh --binary <path> [options]

Options:
  --binary <path>        the new binary to deploy (required unless --dry-run is not used)
  --env-file <path>      the .env file to validate and back up (default: $APP_DIR/.env)
  --service <name>       the systemd service to restart (default: new-api)
  --app-dir <path>       the deployment directory (default: /opt/new-api)
  --keep <n>             how many rollback points to keep (default: 5)
  --health-url <url>     the health endpoint (default: http://127.0.0.1:<PORT>/api/status)
  --min-free-mb <n>      the free disk space required on the deployment volume (default: 2048)
  --db-container <name>  the MySQL container to take the dump from (default: auto detect)
  --skip-db-dump         do not back up the database
  --skip-db-verify       do not restore the database backup to verify it
  --db-verify-timeout <n>  how long the restore verification may take, 0 disables the limit (default: 1800)
  --backup-only          write a backup point and verify it, without replacing the binary
  --dry-run              run the configuration preflight only, change nothing
USAGE
}

while [ $# -gt 0 ]; do
	case "$1" in
	--binary)
		NEW_BINARY=$2
		shift 2
		;;
	--env-file)
		ENV_FILE=$2
		shift 2
		;;
	--keep)
		KEEP=$2
		shift 2
		;;
	--service)
		SERVICE=$2
		shift 2
		;;
	--app-dir)
		APP_DIR=$2
		shift 2
		;;
	--health-url)
		HEALTH_URL=$2
		shift 2
		;;
	--min-free-mb)
		MIN_FREE_MB=$2
		shift 2
		;;
	--db-container)
		DB_CONTAINER=$2
		shift 2
		;;
	--skip-db-dump)
		SKIP_DB_DUMP=1
		shift
		;;
	--skip-db-verify)
		SKIP_DB_VERIFY=1
		shift
		;;
	--db-verify-timeout)
		DB_VERIFY_TIMEOUT=$2
		shift 2
		;;
	--backup-only)
		BACKUP_ONLY=1
		shift
		;;
	--dry-run)
		DRY_RUN=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		fail "unknown argument: $1"
		;;
	esac
done

[ "$(id -u)" -eq 0 ] || fail "this script must run as root"
case "$DB_VERIFY_TIMEOUT" in
'' | *[!0-9]*)
	fail "--db-verify-timeout must be a number of seconds"
	;;
esac
[ -n "$ENV_FILE" ] || ENV_FILE=$APP_DIR/.env
[ -f "$ENV_FILE" ] || fail "env file not found: $ENV_FILE"
if [ "$BACKUP_ONLY" != "1" ] && [ "$DRY_RUN" != "1" ]; then
	[ -n "$NEW_BINARY" ] || fail "--binary is required"
	[ -f "$NEW_BINARY" ] || fail "binary not found: $NEW_BINARY"
	[ -x "$NEW_BINARY" ] || fail "binary is not executable: $NEW_BINARY"
fi

free_mb=$(df -Pm "$APP_DIR" | awk 'NR == 2 { print $4 }')
if [ -z "$free_mb" ] || [ "$free_mb" -lt "$MIN_FREE_MB" ]; then
	fail "less than ${MIN_FREE_MB}MB free on $APP_DIR (${free_mb:-unknown}MB); free disk space before upgrading"
fi

# The database helpers live in lib-db.sh, which this script sources above.
# verify_db_dump checks that the dump is a usable MySQL dump of the database.
verify_db_dump() {
	local dump=$1 size dumped_tables source_tables
	[ -s "$dump" ] || {
		log "ERROR: the database dump is empty"
		return 1
	}
	size=$(du -h "$dump" | cut -f1)
	if ! head -c 8192 "$dump" | grep -qiE 'mysql dump|CREATE TABLE|^SET '; then
		log "ERROR: the database dump does not look like a MySQL dump"
		return 1
	fi
	dumped_tables=$(grep -c '^CREATE TABLE' "$dump" || true)
	if [ -z "$DB_CLIENT_QUERY_TOOL" ]; then
		log "database dump written ($size, $dumped_tables tables)"
		return 0
	fi
	source_tables=$(db_mysql_query "select count(*) from information_schema.tables where table_schema = '$DB_CLIENT_DATABASE' and table_type = 'BASE TABLE'" 2>/dev/null || true)
	source_tables=${source_tables%%$'\n'*}
	if [ -z "$source_tables" ]; then
		log "database dump written ($size, $dumped_tables tables)"
		return 0
	fi
	if [ "$source_tables" != "$dumped_tables" ]; then
		log "ERROR: the dump holds $dumped_tables tables but the database holds $source_tables"
		return 1
	fi
	log "database dump verified ($size, $dumped_tables tables)"
	return 0
}

# dump_database writes the database backup into the backup point and verifies it.
dump_database() {
	local dsn out
	if [ "$SKIP_DB_DUMP" = "1" ]; then
		log "the database backup was skipped on request"
		return 0
	fi
	dsn=$(grep -E '^[[:space:]]*SQL_DSN=' "$ENV_FILE" 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d "\"'" || true)
	if [ -z "$dsn" ]; then
		log "SQL_DSN is not set, skipping the database backup"
		return 0
	fi
	if ! resolve_db_client "$dsn"; then
		log "WARNING: no usable mysqldump was found for SQL_DSN, skipping the database backup"
		return 0
	fi
	out="$BACKUP_DIR/db.sql"
	if [ -n "$DB_CLIENT_QUERY_TOOL" ]; then
		if db_table_row_counts > "$BACKUP_DIR/db-rows.tsv" 2>/dev/null; then
			log "row count snapshot written to $BACKUP_DIR/db-rows.tsv"
		fi
	fi
	log "dumping the database $DB_CLIENT_DATABASE with the $DB_CLIENT_MODE client ($DB_CLIENT_DUMP_TOOL)"
	if ! db_mysqldump "$out"; then
		log "ERROR: the database dump failed"
		if [ -f "$out.err" ]; then
			cat "$out.err" >&2
		fi
		return 1
	fi
	if ! verify_db_dump "$out"; then
		return 1
	fi
	return 0
}

# verify_database_backup restores the database backup into a scratch database
# and compares it with the live database. The upgrade only continues when the
# backup is known to restore, so that a broken backup can never reach the
# rollback point of a running system.
verify_database_backup() {
	local dump="$BACKUP_DIR/db.sql" dump_kb free_kb need_kb status=0
	local -a runner

	if [ "$SKIP_DB_VERIFY" = "1" ]; then
		log "the database restore verification was skipped on request"
		return 0
	fi
	if [ "$SKIP_DB_DUMP" = "1" ]; then
		log "no database backup was taken, the restore verification is skipped"
		return 0
	fi
	if [ ! -f "$SCRIPT_DIR/verify-backup.sh" ]; then
		fail "verify-backup.sh is missing next to this script ($SCRIPT_DIR); copy the whole deploy directory"
	fi
	if [ ! -s "$dump" ]; then
		fail "the database backup $dump is missing or empty"
	fi

	# The restore writes a copy of the database next to the original one.
	dump_kb=$(du -k "$dump" | cut -f1)
	free_kb=$(df -Pk "$APP_DIR" | awk 'NR == 2 { print $4 }')
	need_kb=$((dump_kb * 3 + 262144))
	if [ "${free_kb:-0}" -lt "$need_kb" ]; then
		fail "the database restore needs about ${need_kb}KB of free disk, ${free_kb:-0}KB are available on $APP_DIR"
	fi

	runner=(bash "$SCRIPT_DIR/verify-backup.sh" --backup-dir "$BACKUP_DIR" --env-file "$ENV_FILE")
	if [ -n "$DB_CONTAINER" ]; then
		runner+=(--db-container "$DB_CONTAINER")
	fi
	if [ "$DB_VERIFY_TIMEOUT" -gt 0 ] && command -v timeout >/dev/null 2>&1; then
		runner=(timeout --signal TERM --kill-after 60 "$DB_VERIFY_TIMEOUT" "${runner[@]}")
	fi

	log "restoring the database backup to verify that it is complete"
	if "${runner[@]}" 2>&1 | tee "$BACKUP_DIR/db-verify.log"; then
		status=0
	else
		status=${PIPESTATUS[0]}
	fi
	if [ "$status" -ne 0 ]; then
		fail "the database backup did not restore cleanly (exit $status); the running service was not touched"
	fi
	log "the database backup restores cleanly, the report is in $BACKUP_DIR/db-verify.log"
	return 0
}

# prune_rollback_points keeps the newest KEEP backup points and drops the rest.
prune_rollback_points() {
	if [ "$KEEP" -le 0 ]; then
		return 0
	fi
	local rollback_dirs remove_count i
	mapfile -t rollback_dirs < <(find "$APP_DIR/rollback" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | sort)
	if [ "${#rollback_dirs[@]}" -le "$KEEP" ]; then
		return 0
	fi
	remove_count=$(( ${#rollback_dirs[@]} - KEEP ))
	for ((i = 0; i < remove_count; i++)); do
		log "removing the old rollback point ${rollback_dirs[$i]}"
		rm -rf "${rollback_dirs[$i]}"
	done
	return 0
}

# ---------------------------------------------------------------------------
# Step 1: configuration preflight against the target .env file.
# The staged copy runs in its own directory so that it loads exactly the .env
# that will be used in production and never touches the running instance.
# ---------------------------------------------------------------------------
if [ "$BACKUP_ONLY" = "1" ]; then
	# There is no new binary to validate, so the configuration of the running
	# one is reported instead. A failure is reported but does not stop the
	# backup: the operator asked for a backup, not for a configuration fix.
	STAGE_DIR=$(mktemp -d "$APP_DIR/.preflight.XXXXXX")
	if [ -f "$APP_DIR/new-api" ]; then
		install -m 0755 "$APP_DIR/new-api" "$STAGE_DIR/new-api"
		cp -p "$ENV_FILE" "$STAGE_DIR/.env"
		chmod 0600 "$STAGE_DIR/.env"
		log "checking the configuration of the running binary with $ENV_FILE"
		if ! (cd "$STAGE_DIR" && ./new-api --check-config --check-config-probe); then
			log "WARNING: the running configuration did not pass the preflight check"
		fi
	fi
	cleanup
	STAGE_DIR=""
else
	STAGE_DIR=$(mktemp -d "$APP_DIR/.preflight.XXXXXX")
	install -m 0755 "$NEW_BINARY" "$STAGE_DIR/new-api"
	cp -p "$ENV_FILE" "$STAGE_DIR/.env"
	chmod 0600 "$STAGE_DIR/.env"

	log "running configuration preflight with $ENV_FILE"
	if ! (cd "$STAGE_DIR" && ./new-api --check-config --check-config-probe); then
		fail "configuration preflight failed; the running service was not touched"
	fi
	log "configuration preflight passed"
	cleanup
	STAGE_DIR=""

	if [ "$DRY_RUN" = "1" ]; then
		log "dry run finished, nothing was changed"
		exit 0
	fi
fi

# ---------------------------------------------------------------------------
# Step 2: back up the current binary, the .env and the database.
# ---------------------------------------------------------------------------
timestamp=$(date +%Y%m%d-%H%M%S)
BACKUP_DIR=$APP_DIR/rollback/$timestamp
mkdir -p "$BACKUP_DIR"
if [ -f "$APP_DIR/new-api" ]; then
	cp -a "$APP_DIR/new-api" "$BACKUP_DIR/new-api.old"
fi
cp -a "$ENV_FILE" "$BACKUP_DIR/.env.old"
log "backup written to $BACKUP_DIR"

dump_database || fail "the database backup failed; the running service was not touched"
verify_database_backup

if [ "$BACKUP_ONLY" = "1" ]; then
	log "backup finished, the running service was not touched"
	log "current backup point: $BACKUP_DIR"
	prune_rollback_points
	exit 0
fi

# ---------------------------------------------------------------------------
# Step 3: stop, replace atomically and start the new binary.
# Every step reports its own failure, because a failure between the stop and
# the start would otherwise leave the service down.
# ---------------------------------------------------------------------------
health_url() {
	if [ -n "$HEALTH_URL" ]; then
		printf '%s' "$HEALTH_URL"
		return
	fi
	local port
	port=$(grep -E '^[[:space:]]*PORT=' "$ENV_FILE" 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d " '" || true)
	port=${port:-3000}
	printf 'http://127.0.0.1:%s/api/status' "$port"
}

http_code() {
	local url=$1 code
	if command -v curl >/dev/null 2>&1; then
		code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "$url" 2>/dev/null) || true
		printf '%s' "${code:-000}"
	elif command -v wget >/dev/null 2>&1; then
		if wget -q -T 5 -O /dev/null "$url" >/dev/null 2>&1; then
			printf '200'
		else
			printf '000'
		fi
	else
		printf '000'
	fi
}

wait_healthy() {
	local url streak attempt code
	url=$(health_url)
	streak=0
	for attempt in $(seq 1 "$HEALTH_ATTEMPTS"); do
		code=$(http_code "$url")
		if [ "$code" = "200" ]; then
			streak=$((streak + 1))
			log "health check $url -> 200 ($streak/$HEALTH_STREAK)"
			if [ "$streak" -ge "$HEALTH_STREAK" ]; then
				return 0
			fi
		else
			streak=0
			log "health check $url -> $code (attempt $attempt/$HEALTH_ATTEMPTS)"
		fi
		sleep "$HEALTH_INTERVAL"
	done
	return 1
}

rollback() {
	log "rolling back to the backup in $BACKUP_DIR"
	UPGRADE_IN_PROGRESS=0
	systemctl stop "$SERVICE" || true
	install -m 0755 "$BACKUP_DIR/new-api.old" "$APP_DIR/new-api"
	cp -p "$BACKUP_DIR/.env.old" "$ENV_FILE"
	systemctl start "$SERVICE" || true
	if wait_healthy; then
		log "rollback finished, the previous version is serving again"
	else
		log "WARNING: the rolled back service did not become healthy, inspect: journalctl -u $SERVICE -n 100"
	fi
}

apply_new_binary() {
	local staged
	systemctl stop "$SERVICE" || return 1
	staged="$APP_DIR/.new-api.upgrade.$$"
	install -m 0755 "$NEW_BINARY" "$staged" || {
		rm -f "$staged"
		return 1
	}
	mv -f "$staged" "$APP_DIR/new-api" || {
		rm -f "$staged"
		return 1
	}
	log "new binary installed"
	systemctl start "$SERVICE" || return 1
	log "service started"
}

UPGRADE_IN_PROGRESS=1
if ! apply_new_binary; then
	log "the upgrade step failed, rolling back"
	rollback
	fail "upgrade failed, the previous version was restored"
fi

if ! wait_healthy; then
	log "the new version did not become healthy, rolling back"
	rollback
	fail "upgrade failed, the previous version was restored"
fi
UPGRADE_IN_PROGRESS=0

log "upgrade finished, $SERVICE is serving traffic"

if [ "$NEW_BINARY" = "$APP_DIR/new-api.new" ]; then
	rm -f "$NEW_BINARY"
	log "removed the staged binary $NEW_BINARY"
fi

# ---------------------------------------------------------------------------
# Step 4: keep the newest KEEP rollback points and drop the older ones.
# ---------------------------------------------------------------------------
log "current rollback point: $BACKUP_DIR"
prune_rollback_points
exit 0
