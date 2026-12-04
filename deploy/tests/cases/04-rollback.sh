#!/usr/bin/env bash
# Rollback: a new binary that does not become healthy is rolled back to the
# previous one and the service is started again.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

setup_sandbox

# The health check never succeeds.
echo 000 > "$SANDBOX/state/health_code"

HEALTH_ATTEMPTS=2 HEALTH_INTERVAL=0 run_upgrade --binary "$SANDBOX/app/new-api.new"

assert_ne 0 "$RUN_EXIT" "the upgrade fails when the service does not become healthy"
assert_contains "$RUN_OUTPUT" "rolling back" "the rollback is reported"
assert_contains "$RUN_OUTPUT" "the previous version was restored" "the restore of the previous version is reported"

assert_grep "$SANDBOX/app/new-api" "MARKER: old-binary" "the previous binary is back in place"
assert_eq "started" "$(cat "$SANDBOX/state/service_state")" "the service runs again"
assert_eq "start new-api-test" "$(service_calls | tail -n 1)" "the last service action is a start"
assert_eq "4" "$(service_calls | wc -l | tr -d ' ')" "the service was stopped and started twice"

POINT=$(latest_backup_point)
assert_file "$POINT/new-api.old" "the backup point holds the binary the rollback restored"
