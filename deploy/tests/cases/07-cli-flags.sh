#!/usr/bin/env bash
# The command line interface of the upgrade script: every documented flag is
# accepted, an unknown flag is refused, and the dry run changes nothing.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

setup_sandbox

run_upgrade --help
assert_eq 0 "$RUN_EXIT" "--help exits successfully"
assert_contains "$RUN_OUTPUT" "--dry-run" "--help documents the dry run flag"

run_upgrade --not-a-flag
assert_ne 0 "$RUN_EXIT" "an unknown flag is refused"
assert_contains "$RUN_OUTPUT" "unknown argument" "the unknown flag is reported"

run_upgrade --binary "$SANDBOX/app/new-api.new" --dry-run
assert_eq 0 "$RUN_EXIT" "the dry run finishes successfully"
assert_contains "$RUN_OUTPUT" "running configuration preflight" "the dry run runs the configuration preflight"
assert_contains "$RUN_OUTPUT" "dry run finished" "the dry run reports that nothing was changed"
assert_grep "$SANDBOX/app/new-api" "MARKER: old-binary" "the dry run keeps the running binary"
assert_file "$SANDBOX/app/new-api.new" "the dry run keeps the staged binary"
assert_eq "" "$(service_calls)" "the dry run does not touch the service"
assert_eq 0 "$(backup_point_count)" "the dry run writes no backup point"
