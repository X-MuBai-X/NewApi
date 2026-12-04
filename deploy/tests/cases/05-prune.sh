#!/usr/bin/env bash
# Cleanup: only the newest backup points are kept.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

setup_sandbox

# Five old backup points.
for day in 1 2 3 4 5; do
	mkdir -p "$SANDBOX/app/rollback/2020010$day-000000"
	cp "$SANDBOX/app/new-api" "$SANDBOX/app/rollback/2020010$day-000000/new-api.old"
done

assert_eq "5" "$(backup_point_count)" "the sandbox holds five old backup points"

run_upgrade --backup-only --keep 2

assert_eq 0 "$RUN_EXIT" "the backup run finishes successfully"
assert_eq "2" "$(backup_point_count)" "only the newest backup points are kept"

POINT=$(latest_backup_point)
assert_ne "" "$POINT" "the newest backup point survived"
assert_no_file "$SANDBOX/app/rollback/20200101-000000" "the oldest backup point was removed"
assert_no_file "$SANDBOX/app/rollback/20200103-000000" "an old backup point in the middle was removed"
