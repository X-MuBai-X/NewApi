#!/usr/bin/env bash
# Verification gate: a database backup that does not restore stops the
# upgrade before the service is touched.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

setup_sandbox

# The verification of the sandbox copy fails on purpose.
cat > "$SANDBOX/deploy/verify-backup.sh" <<'STUB'
#!/bin/bash
echo "[stub] the restore verification fails on purpose"
exit 1
STUB
chmod 0755 "$SANDBOX/deploy/verify-backup.sh"

run_upgrade --binary "$SANDBOX/app/new-api.new"

assert_ne 0 "$RUN_EXIT" "the upgrade is aborted when the verification fails"
assert_contains "$RUN_OUTPUT" "did not restore cleanly" "the failure names the restore verification"
assert_contains "$RUN_OUTPUT" "the running service was not touched" "the failure states that the service is untouched"

assert_not_grep "$SANDBOX/state/systemctl.log" "stop" "the service was not stopped"
assert_not_grep "$SANDBOX/state/systemctl.log" "start" "the service was not started"
assert_grep "$SANDBOX/app/new-api" "MARKER: old-binary" "the binary was not replaced"

POINT=$(latest_backup_point)
assert_ne "" "$POINT" "the backup point is kept for inspection"
assert_non_empty_file "$POINT/db.sql" "the backup point still holds the database dump"
