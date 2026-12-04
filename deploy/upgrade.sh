#!/usr/bin/env bash
#
# upgrade.sh - private deployment upgrade script for the New API gateway.
#
# The script never touches the running service before the new binary has
# passed the configuration preflight check against the target .env file.
# A failed health check restores the previous binary, .env and service state.
#
# Usage:
#   ./upgrade.sh --binary /opt/new-api/new-api.new [--env-file /opt/new-api/.env]
#                [--keep 5] [--service new-api] [--health-url http://127.0.0.1:3000/api/status]
#                [--min-free-mb 2048] [--dry-run]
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

STAGE_DIR=""
BACKUP_DIR=""
UPGRADE_IN_PROGRESS=0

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
	sed -n '3,14p' "$0"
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
[ -n "$NEW_BINARY" ] || fail "--binary is required"
[ -f "$NEW_BINARY" ] || fail "binary not found: $NEW_BINARY"
[ -f "$ENV_FILE" ] || ENV_FILE=$APP_DIR/.env
[ -f "$ENV_FILE" ] || fail "env file not found: $ENV_FILE"
[ -x "$NEW_BINARY" ] || fail "binary is not executable: $NEW_BINARY"

free_mb=$(df -Pm "$APP_DIR" | awk 'NR == 2 { print $4 }')
if [ -z "$free_mb" ] || [ "$free_mb" -lt "$MIN_FREE_MB" ]; then
	fail "less than ${MIN_FREE_MB}MB free on $APP_DIR (${free_mb:-unknown}MB); free disk space before upgrading"
fi

# ---------------------------------------------------------------------------
# Step 1: configuration preflight against the target .env file.
# The staged copy runs in its own directory so that it loads exactly the .env
# that will be used in production and never touches the running instance.
# ---------------------------------------------------------------------------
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

# ---------------------------------------------------------------------------
# Step 2: backup the current binary, .env and (best effort) the database.
# ---------------------------------------------------------------------------
timestamp=$(date +%Y%m%d-%H%M%S)
BACKUP_DIR=$APP_DIR/rollback/$timestamp
mkdir -p "$BACKUP_DIR"
cp -a "$APP_DIR/new-api" "$BACKUP_DIR/new-api.old"
cp -a "$ENV_FILE" "$BACKUP_DIR/.env.old"
log "backup written to $BACKUP_DIR"

dump_database() {
	local dsn credentials address host port database user password
	if ! command -v mysqldump >/dev/null 2>&1; then
		log "mysqldump is not installed, skipping the database dump"
		return 0
	fi
	dsn=$(grep -E '^[[:space:]]*SQL_DSN=' "$ENV_FILE" 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d "\"'" || true)
	case "$dsn" in
	*@tcp\(*)
		;;
	*)
		log "SQL_DSN is not a MySQL DSN, skipping the database dump"
		return 0
		;;
	esac
	credentials=${dsn%%@tcp(*}
	address=${dsn#*@tcp(}
	address=${address%%)*}
	database=${dsn#*)/}
	database=${database%%\?*}
	user=${credentials%%:*}
	if [ "$credentials" = "$user" ]; then
		password=""
	else
		password=${credentials#*:}
	fi
	host=${address%%:*}
	port=${address##*:}
	if [ "$host" = "$address" ]; then
		port=3306
	fi
	log "dumping database $database from $host:$port"
	if MYSQL_PWD="$password" mysqldump --single-transaction --quick --skip-lock-tables \
		-h "$host" -P "$port" -u "$user" "$database" >"$BACKUP_DIR/db.sql" 2>"$BACKUP_DIR/db-dump.err"; then
		log "database dump written to $BACKUP_DIR/db.sql"
	else
		log "WARNING: the database dump failed, see $BACKUP_DIR/db-dump.err"
		rm -f "$BACKUP_DIR/db.sql"
	fi
}
dump_database

# ---------------------------------------------------------------------------
# Step 3: stop, replace atomically and start the new binary.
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

# Replace the running binary and start the service again. Every step reports
# its own failure, because a failure between the stop and the start would
# otherwise leave the service down.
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
if [ "$KEEP" -gt 0 ]; then
	mapfile -t rollback_dirs < <(find "$APP_DIR/rollback" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | sort)
	if [ "${#rollback_dirs[@]}" -gt "$KEEP" ]; then
		remove_count=$(( ${#rollback_dirs[@]} - KEEP ))
		for ((i = 0; i < remove_count; i++)); do
			log "removing the old rollback point ${rollback_dirs[$i]}"
			rm -rf "${rollback_dirs[$i]}"
		done
	fi
fi

log "current rollback point: $BACKUP_DIR"
exit 0
