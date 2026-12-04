#!/usr/bin/env bash
# Shared helpers of the upgrade script regression tests.
#
# The tests exercise the real deployment scripts against a sandbox: a
# temporary deployment directory, a stubbed systemctl, a stubbed curl and a
# dedicated test database on the MySQL server. The running service and the
# production database are never touched.
#
# The counters live in files because every case runs in its own subshell.

LIB_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
TESTS_ROOT=$LIB_DIR
DEPLOY_DIR=$(cd -- "$LIB_DIR/.." && pwd)

TEST_BASE=${TEST_BASE:-/tmp/newapi-upgrade-tests}
SANDBOX=$TEST_BASE/sandbox
COUNTERS=$TEST_BASE/counters
TEST_DB=${TEST_DB:-new_api_upgrade_selftest}
TEST_ENV_FILE=${TEST_ENV_FILE:-/opt/new-api/.env}
TEST_SQL_DSN=${TEST_SQL_DSN:-}

RUN_EXIT=0
RUN_OUTPUT=""

# --------------------------------------------------------------------------
# Counters and reporting
# --------------------------------------------------------------------------
count_assertion() {
	local n
	mkdir -p "$COUNTERS"
	n=$(cat "$COUNTERS/assertions" 2>/dev/null || echo 0)
	echo $((n + 1)) > "$COUNTERS/assertions"
}

count_failure() {
	local n
	mkdir -p "$COUNTERS"
	n=$(cat "$COUNTERS/failures" 2>/dev/null || echo 0)
	echo $((n + 1)) > "$COUNTERS/failures"
}

pass_case() {
	count_assertion
	printf '  PASS  %s\n' "$1"
}

fail_case() {
	count_assertion
	count_failure
	printf '  FAIL  %s\n' "$1"
}

die() {
	printf '  ERROR %s\n' "$*" >&2
	exit 1
}

# --------------------------------------------------------------------------
# Assertions
# --------------------------------------------------------------------------
assert_eq() {
	if [ "$1" = "$2" ]; then
		pass_case "$3"
	else
		fail_case "$3 (expected '$1', got '$2')"
	fi
}

assert_ne() {
	if [ "$1" != "$2" ]; then
		pass_case "$3"
	else
		fail_case "$3 (both values are '$1')"
	fi
}

assert_file() {
	if [ -f "$1" ]; then
		pass_case "$2"
	else
		fail_case "$2 (file $1 is missing)"
	fi
}

assert_no_file() {
	if [ ! -e "$1" ]; then
		pass_case "$2"
	else
		fail_case "$2 (file $1 exists)"
	fi
}

assert_non_empty_file() {
	if [ -s "$1" ]; then
		pass_case "$2"
	else
		fail_case "$2 (file $1 is empty or missing)"
	fi
}

assert_grep() {
	if grep -q -- "$2" "$1" 2>/dev/null; then
		pass_case "$3"
	else
		fail_case "$3 (pattern '$2' not found in $1)"
	fi
}

assert_not_grep() {
	if grep -q -- "$2" "$1" 2>/dev/null; then
		fail_case "$3 (pattern '$2' found in $1)"
	else
		pass_case "$3"
	fi
}

assert_contains() {
	if printf '%s' "$1" | grep -q -- "$2"; then
		pass_case "$3"
	else
		fail_case "$3 (pattern '$2' not in the output)"
	fi
}

# --------------------------------------------------------------------------
# Test database
# --------------------------------------------------------------------------
read_source_dsn() {
	if [ -n "$TEST_SQL_DSN" ]; then
		printf '%s\n' "$TEST_SQL_DSN"
		return 0
	fi
	if [ ! -f "$TEST_ENV_FILE" ]; then
		return 1
	fi
	grep -E '^[[:space:]]*SQL_DSN=' "$TEST_ENV_FILE" 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d "\"'"
}

# derive_test_dsn rewrites the database name of a DSN.
derive_test_dsn() {
	local dsn=$1 prefix suffix params=""
	case "$dsn" in
	*/*) ;;
	*) return 1 ;;
	esac
	prefix=${dsn%%/*}
	suffix=${dsn#*/}
	case "$suffix" in
	*\?*) params="?${suffix#*\?}" ;;
	esac
	printf '%s/%s%s\n' "$prefix" "$TEST_DB" "$params"
}

setup_test_database() {
	local source dsn
	source=$(read_source_dsn) || die "no SQL_DSN found, set TEST_SQL_DSN or TEST_ENV_FILE"
	# The client is resolved from the derived DSN, so that it always names a
	# database. A source DSN without one, which is what the CI uses, is
	# accepted as well.
	dsn=$(derive_test_dsn "$source") || die "the test DSN could not be derived from $source"
	# shellcheck source=../../lib-db.sh
	. "$DEPLOY_DIR/lib-db.sh"
	resolve_db_client "$dsn" || die "no usable MySQL client for $dsn"
	db_mysql_exec "drop database if exists \`$TEST_DB\`; create database \`$TEST_DB\` character set utf8mb4" "mysql" ||
		die "the test database $TEST_DB could not be created"
	db_mysql_exec "create table selftest_users (id int primary key, name varchar(32)); insert into selftest_users values (1,'alice'),(2,'bob'); create table selftest_tokens (id int primary key, token varchar(32)); insert into selftest_tokens values (1,'token-a');" "$TEST_DB" ||
		die "the test database $TEST_DB could not be seeded"
}

drop_test_database() {
	db_mysql_exec "drop database if exists \`$TEST_DB\`" "mysql" >/dev/null 2>&1 || true
}

# --------------------------------------------------------------------------
# Sandbox
# --------------------------------------------------------------------------
write_fake_binary() {
	local path=$1 marker=$2
	cat > "$path" <<EOF
#!/bin/sh
# Fake new-api binary used by the upgrade script regression tests.
# MARKER: $marker
case "\$1" in
--check-config)
	echo "==== configuration preflight report ===="
	echo "---- critical=0 warning=0 info=0 ----"
	exit \${FAKE_CHECK_CONFIG_EXIT:-0}
	;;
--version)
	echo "fake $marker"
	exit 0
	;;
esac
exit 0
EOF
	chmod 0755 "$path"
}

write_stubs() {
	cat > "$SANDBOX/bin/systemctl" <<'EOF'
#!/bin/sh
# Test stub for systemctl: it records every call and keeps the service state.
printf '%s\n' "$*" >> "$TEST_STATE/systemctl.log"
case "${1:-}" in
stop)
	echo stopped > "$TEST_STATE/service_state"
	exit 0
	;;
start)
	echo started > "$TEST_STATE/service_state"
	exit 0
	;;
is-active)
	cat "$TEST_STATE/service_state" 2>/dev/null || echo inactive
	exit 0
	;;
*)
	exit 0
	;;
esac
EOF
	cat > "$SANDBOX/bin/curl" <<'EOF'
#!/bin/sh
# Test stub for curl: the status code comes from a file, so a case can make
# the health check fail.
printf '%s' "$(cat "$TEST_STATE/health_code" 2>/dev/null || echo 200)"
exit 0
EOF
	chmod 0755 "$SANDBOX/bin/systemctl" "$SANDBOX/bin/curl"
}

setup_sandbox() {
	local dsn
	case "$TEST_BASE" in
	"" | "/" | "/tmp") die "TEST_BASE must point at a dedicated temporary directory" ;;
	esac
	if [ -d "$SANDBOX" ]; then
		rm -rf "$SANDBOX"
	fi
	mkdir -p "$SANDBOX/app" "$SANDBOX/app/logs" "$SANDBOX/bin" "$SANDBOX/deploy" "$SANDBOX/state"
	cp "$DEPLOY_DIR/upgrade.sh" "$DEPLOY_DIR/lib-db.sh" "$DEPLOY_DIR/verify-backup.sh" "$SANDBOX/deploy/"
	chmod 0755 "$SANDBOX/deploy/"*.sh
	write_fake_binary "$SANDBOX/app/new-api" "old-binary"
	write_fake_binary "$SANDBOX/app/new-api.new" "new-binary"
	write_stubs
	echo 200 > "$SANDBOX/state/health_code"
	echo started > "$SANDBOX/state/service_state"

	dsn=$(derive_test_dsn "$(read_source_dsn)") || die "the test DSN could not be derived"
	cat > "$SANDBOX/app/.env" <<EOF
HOST=127.0.0.1
PORT=3000
SQL_DSN=$dsn
SESSION_SECRET=0123456789abcdef0123456789abcdef
CRYPTO_SECRET=abcdef0123456789abcdef0123456789
REDIS_CONN_STRING=redis://:test@127.0.0.1:6379/0
TZ=Asia/Shanghai
NODE_NAME=new-api-test-node
FRONTEND_BASE_URL=https://127.0.0.1
ERROR_LOG_ENABLED=true
BATCH_UPDATE_ENABLED=true
EOF
	chmod 0600 "$SANDBOX/app/.env"
}

# run_upgrade runs the sandbox copy of the upgrade script and keeps its exit
# code in RUN_EXIT and its output in RUN_OUTPUT.
#
# The stubs must be in front of the PATH: without them the script would stop
# the running service. The service name is a name that no unit uses.
run_upgrade() {
	local output resolved
	if [ ! -x "$SANDBOX/bin/systemctl" ]; then
		die "the systemctl stub is missing in $SANDBOX/bin"
	fi
	resolved=$(PATH="$SANDBOX/bin:$PATH" bash -c 'command -v systemctl' 2>/dev/null || true)
	case "$resolved" in
	"$SANDBOX/bin/"*) ;;
	*) die "the systemctl stub is not in front of the PATH (resolved to '$resolved')" ;;
	esac
	# The upgrade is expected to fail in several cases, so its exit code is
	# captured instead of letting errexit abort the case.
	output=$(PATH="$SANDBOX/bin:$PATH" TEST_STATE="$SANDBOX/state" \
		"$SANDBOX/deploy/upgrade.sh" --app-dir "$SANDBOX/app" --service new-api-test "$@" 2>&1) && RUN_EXIT=0 || RUN_EXIT=$?
	RUN_OUTPUT=$output
	printf '%s\n' "$output" | sed 's/^/    | /'
	return 0
}

# latest_backup_point prints the newest backup point of the sandbox.
latest_backup_point() {
	local dirs
	dirs=$(find "$SANDBOX/app/rollback" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | sort)
	printf '%s\n' "$dirs" | tail -n 1
}

backup_point_count() {
	find "$SANDBOX/app/rollback" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | wc -l | tr -d ' '
}

# service_calls prints the recorded systemctl calls.
service_calls() {
	cat "$SANDBOX/state/systemctl.log" 2>/dev/null
}
