#!/usr/bin/env bash
# Regression tests of the deployment scripts.
#
# The tests run the real scripts against a sandbox: a temporary deployment
# directory, a stubbed systemctl, a stubbed curl and a dedicated test
# database on the MySQL server. The running service and the production
# database are never touched.
#
# Usage:
#   ./run-tests.sh [case-name-substring]
#
# Requirements:
#   - root
#   - a MySQL server reachable with the DSN of TEST_ENV_FILE
#
# Environment:
#   TEST_BASE       the temporary directory of the sandbox (default /tmp/newapi-upgrade-tests)
#   TEST_ENV_FILE   the .env file that holds SQL_DSN (default /opt/new-api/.env)
#   TEST_SQL_DSN    the DSN of the MySQL server, overrides TEST_ENV_FILE
#   TEST_DB         the name of the test database (default new_api_upgrade_selftest)

set -Eeuo pipefail

RUNNER_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
. "$RUNNER_DIR/lib.sh"

FILTER="${1:-}"

if [ "$(id -u)" -ne 0 ]; then
	printf 'these tests must run as root\n' >&2
	exit 1
fi

mkdir -p "$TEST_BASE" "$COUNTERS"
echo 0 > "$COUNTERS/assertions"
echo 0 > "$COUNTERS/failures"

printf '=== deployment script regression tests ===\n'
printf '  deployment scripts : %s\n' "$DEPLOY_DIR"
printf '  sandbox            : %s\n' "$SANDBOX"
printf '  test database      : %s\n' "$TEST_DB"
printf '  filter             : %s\n' "${FILTER:-none}"
printf '\n'

setup_test_database
trap 'drop_test_database' EXIT

total=0
failed=0
for case_file in "$RUNNER_DIR"/cases/*.sh; do
	name=$(basename "$case_file" .sh)
	if [ -n "$FILTER" ] && ! printf '%s' "$name" | grep -q -- "$FILTER"; then
		continue
	fi
	total=$((total + 1))
	before=$(cat "$COUNTERS/failures")
	printf '[case] %s\n' "$name"
	if ! bash "$case_file"; then
		printf '  ERROR the case script itself failed\n' >&2
		count_failure
	fi
	after=$(cat "$COUNTERS/failures")
	if [ "$after" -gt "$before" ]; then
		failed=$((failed + 1))
		printf '[case] %s FAILED\n' "$name"
	else
		printf '[case] %s passed\n' "$name"
	fi
	printf '\n'
done

drop_test_database
trap - EXIT

assertions=$(cat "$COUNTERS/assertions")
failures=$(cat "$COUNTERS/failures")
printf '=== %s cases, %s assertions, %s failures ===\n' "$total" "$assertions" "$failures"
if [ "$failures" -gt 0 ]; then
	printf 'the sandbox is kept for inspection: %s\n' "$SANDBOX"
	exit 1
fi
case "$SANDBOX" in
*/sandbox) rm -rf "$SANDBOX" ;;
esac
exit 0
