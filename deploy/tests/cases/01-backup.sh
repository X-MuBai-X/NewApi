#!/usr/bin/env bash
# Backup: the backup point holds the binary, the .env, the database dump, the
# row count snapshot and the verification report.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

setup_sandbox
run_upgrade --backup-only

assert_eq 0 "$RUN_EXIT" "the backup run finishes successfully"

POINT=$(latest_backup_point)
assert_ne "" "$POINT" "a backup point was created"
assert_file "$POINT/new-api.old" "the backup point holds the previous binary"
assert_file "$POINT/.env.old" "the backup point holds the previous .env"
assert_non_empty_file "$POINT/db.sql" "the backup point holds a database dump"
assert_non_empty_file "$POINT/db-rows.tsv" "the backup point holds the row count snapshot"
assert_non_empty_file "$POINT/db-verify.log" "the backup point holds the verification report"

assert_grep "$POINT/db.sql" "selftest_users" "the dump holds the test tables"
assert_grep "$POINT/db.sql" "selftest_tokens" "the dump holds every test table"
assert_grep "$POINT/db-rows.tsv" "selftest_users" "the row count snapshot holds the test tables"
assert_grep "$POINT/db-verify.log" "VERDICT: the backup is complete" "the verification report holds the verdict"

assert_not_grep "$POINT/../db.sql.err" "ERROR" "the dump did not report an error"
assert_not_grep "$SANDBOX/state/systemctl.log" "stop" "the service was not stopped for a backup"
