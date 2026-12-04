#!/usr/bin/env bash
# The systemd unit of the gateway: the service must run as its own account,
# load the configuration from the .env file and keep the sandboxing directives
# that limit what a compromised process can reach.

set -Eeuo pipefail

CASE_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../lib.sh
. "$CASE_DIR/../lib.sh"

UNIT="$DEPLOY_DIR/new-api.service"

assert_file "$UNIT" "the deployment ships a systemd unit"
assert_grep "$UNIT" "^User=newapi$" "the service runs as its own account"
assert_grep "$UNIT" "^Group=newapi$" "the service group matches the account"
assert_grep "$UNIT" "^EnvironmentFile=/opt/new-api/.env$" "the configuration comes from the .env file"
assert_grep "$UNIT" "^ExecStart=/opt/new-api/new-api --port 3000 --log-dir /opt/new-api/logs$" "the service starts the gateway with its port and log directory"
assert_grep "$UNIT" "^Restart=always$" "the service restarts after a failure"
assert_grep "$UNIT" "^NoNewPrivileges=true$" "the service cannot gain privileges"
assert_grep "$UNIT" "^PrivateTmp=true$" "the service gets a private temporary directory"
assert_grep "$UNIT" "^ProtectSystem=full$" "the system directories stay read only"
assert_grep "$UNIT" "^ProtectHome=true$" "the home directories stay unreachable"
assert_grep "$UNIT" "^ReadWritePaths=/opt/new-api$" "only the deployment directory stays writable"
assert_not_grep "$UNIT" "^User=root$" "the service never runs as root"
