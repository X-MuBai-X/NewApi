#!/usr/bin/env bash
# The successful upgrade: the new binary is installed, the service is started
# and the staged binary is removed.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

setup_sandbox

run_upgrade --binary "$SANDBOX/app/new-api.new"

assert_eq 0 "$RUN_EXIT" "the upgrade finishes successfully"
assert_contains "$RUN_OUTPUT" "the database backup restores cleanly" "the restore verification ran before the upgrade"
assert_contains "$RUN_OUTPUT" "upgrade finished" "the upgrade is reported as finished"

assert_grep "$SANDBOX/app/new-api" "MARKER: new-binary" "the new binary is installed"
assert_eq "started" "$(cat "$SANDBOX/state/service_state")" "the service is running"
assert_eq "start new-api-test" "$(service_calls | tail -n 1)" "the last service action is a start"
assert_no_file "$SANDBOX/app/new-api.new" "the staged binary is removed"

POINT=$(latest_backup_point)
assert_file "$POINT/new-api.old" "the backup point holds the previous binary"
assert_non_empty_file "$POINT/db.sql" "the backup point holds the database dump"
assert_non_empty_file "$POINT/db-verify.log" "the backup point holds the verification report"
