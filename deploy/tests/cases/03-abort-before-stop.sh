#!/usr/bin/env bash
# Failures before the service is stopped: a failing configuration preflight and
# a failing database dump both abort the upgrade while the service keeps
# running.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

echo "  -- the configuration preflight fails --"
setup_sandbox
export FAKE_CHECK_CONFIG_EXIT=1
run_upgrade --binary "$SANDBOX/app/new-api.new"
unset FAKE_CHECK_CONFIG_EXIT

assert_ne 0 "$RUN_EXIT" "the upgrade is aborted when the preflight fails"
assert_contains "$RUN_OUTPUT" "configuration preflight failed" "the failure names the preflight"
assert_not_grep "$SANDBOX/state/systemctl.log" "stop" "the service was not stopped"
assert_grep "$SANDBOX/app/new-api" "MARKER: old-binary" "the binary was not replaced"

echo "  -- the database dump fails --"
setup_sandbox
sed -i "s#/${TEST_DB}#/${TEST_DB}_absent#" "$SANDBOX/app/.env"
run_upgrade --binary "$SANDBOX/app/new-api.new"

assert_ne 0 "$RUN_EXIT" "the upgrade is aborted when the dump fails"
assert_contains "$RUN_OUTPUT" "the database backup failed" "the failure names the database backup"
assert_not_grep "$SANDBOX/state/systemctl.log" "stop" "the service was not stopped"
assert_grep "$SANDBOX/app/new-api" "MARKER: old-binary" "the binary was not replaced"
