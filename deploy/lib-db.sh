#!/usr/bin/env bash
#
# lib-db.sh - shared database helpers for the New API deployment scripts.
#
# The file is sourced by upgrade.sh and verify-backup.sh. It never runs
# anything by itself.
#
# The dump client is resolved in this order:
#   1. mysqldump on the host
#   2. the mysqldump of the MySQL container that publishes the database port,
#      which always matches the server version
#
# The password never reaches the process list: it is written into a client
# defaults file with mode 600 that is removed right after the call.

DB_CLIENT_MODE="" # local | docker
DB_CLIENT_CONTAINER=""
DB_CLIENT_HOST=""
DB_CLIENT_PORT=""
DB_CLIENT_USER=""
DB_CLIENT_PASSWORD=""
DB_CLIENT_DATABASE=""
DB_CLIENT_DUMP_TOOL=""
DB_CLIENT_QUERY_TOOL=""
# DB_CLIENT_INTERNAL_PORT holds the port the database listens on inside the
# container. It differs from the published port when the container maps a
# different port on the host.
DB_CLIENT_INTERNAL_PORT=""
# DB_CLIENT_CHILD_PID holds the process id of the running client, so that a
# signal handler can stop it before the scratch database is removed.
DB_CLIENT_CHILD_PID=""

MYSQLDUMP_FLAGS="--single-transaction --quick --skip-lock-tables --no-tablespaces --set-gtid-purged=OFF --default-character-set=utf8mb4 --routines --triggers --events --hex-blob"

db_log() {
	printf '[db] %s\n' "$*"
}

db_error() {
	printf '[db] ERROR: %s\n' "$*" >&2
}

# find_db_container returns the container that publishes the given port.
find_db_container() {
	local port=$1 name
	command -v docker >/dev/null 2>&1 || return 1
	name=$(docker ps --format '{{.Names}} {{.Ports}}' 2>/dev/null | awk -v needle=":$port->" 'index($0, needle) > 0 { print $1; exit }')
	[ -n "$name" ] || return 1
	printf '%s\n' "$name"
}

# db_container_port returns the port the database listens on inside the
# container that publishes the given host port. A container that maps 3307 on
# the host to 3306 inside answers 3306 here.
#
# The lookup is the reverse of "docker port <container> <port>", because that
# option takes the port inside the container and not the published one.
db_container_port() {
	local container=$1 host_port=$2 line cport hport
	# docker port lists "<container port>/<proto> -> <ip>:<host port>"
	while read -r line; do
		case "$line" in
		*'->'*) ;;
		*) continue ;;
		esac
		cport=${line%%/*}
		hport=${line##*:}
		case "$cport" in
		'' | *[!0-9]*) continue ;;
		esac
		case "$hport" in
		'' | *[!0-9]*) continue ;;
		esac
		if [ "$hport" = "$host_port" ]; then
			printf '%s\n' "$cport"
			return 0
		fi
	done <<EOF
$(docker port "$container" 2>/dev/null)
EOF
	# Fall back to the port table of the container itself.
	while read -r cport hport; do
		cport=${cport%%/*}
		case "$cport" in
		'' | *[!0-9]*) continue ;;
		esac
		case "$hport" in
		'' | *[!0-9]*) continue ;;
		esac
		if [ "$hport" = "$host_port" ]; then
			printf '%s\n' "$cport"
			return 0
		fi
	done <<EOF
$(docker inspect --format '{{range $p, $conf := .NetworkSettings.Ports}}{{$p}} {{range $conf}}{{.HostPort}} {{end}}{{end}}' "$container" 2>/dev/null)
EOF
	return 1
}

# resolve_db_client parses a MySQL DSN and decides which client takes the dump.
# The container given in $DB_CONTAINER always wins. $DB_CLIENT_FORCE pins the
# choice to "local" or "docker", which keeps a client on the host from
# talking to a newer server that it does not understand.
resolve_db_client() {
	local dsn=$1 credentials address host port user password database container
	local forced=${DB_CLIENT_FORCE:-auto}

	case "$dsn" in
	*@tcp\(*)
		;;
	*)
		return 1
		;;
	esac

	credentials=${dsn%%@tcp(*}
	address=${dsn#*@tcp(}
	address=${address%%)*}
	database=${dsn#*)/}
	database=${database%%\?*}
	user=${credentials%%:*}
	if [ "$credentials" = "$user" ]; then
		password=""
	else
		password=${credentials#*:}
	fi
	host=${address%%:*}
	port=${address##*:}
	if [ "$host" = "$address" ]; then
		port=3306
	fi
	case "$database" in
	'' | *[!A-Za-z0-9_$-]*)
		return 1
		;;
	esac

	DB_CLIENT_HOST=$host
	DB_CLIENT_PORT=$port
	DB_CLIENT_USER=$user
	DB_CLIENT_PASSWORD=$password
	DB_CLIENT_DATABASE=$database
	DB_CLIENT_INTERNAL_PORT=""

	if [ -n "${DB_CONTAINER:-}" ]; then
		DB_CLIENT_MODE=docker
		DB_CLIENT_CONTAINER=$DB_CONTAINER
		DB_CLIENT_DUMP_TOOL=mysqldump
		DB_CLIENT_QUERY_TOOL=mysql
		DB_CLIENT_INTERNAL_PORT=$(db_container_port "$DB_CONTAINER" "$port") || DB_CLIENT_INTERNAL_PORT=""
		return 0
	fi
	if [ "$forced" != "docker" ]; then
		if command -v mysqldump >/dev/null 2>&1; then
			DB_CLIENT_MODE=local
			DB_CLIENT_DUMP_TOOL=mysqldump
			if command -v mysql >/dev/null 2>&1; then
				DB_CLIENT_QUERY_TOOL=mysql
			fi
			return 0
		fi
		if command -v mariadb-dump >/dev/null 2>&1; then
			DB_CLIENT_MODE=local
			DB_CLIENT_DUMP_TOOL=mariadb-dump
			if command -v mariadb >/dev/null 2>&1; then
				DB_CLIENT_QUERY_TOOL=mariadb
			fi
			return 0
		fi
	fi
	if [ "$forced" = "local" ]; then
		return 1
	fi
	case "$host" in
	127.0.0.1 | localhost | ::1)
		if container=$(find_db_container "$port"); then
			DB_CLIENT_MODE=docker
			DB_CLIENT_CONTAINER=$container
			DB_CLIENT_DUMP_TOOL=mysqldump
			DB_CLIENT_QUERY_TOOL=mysql
			DB_CLIENT_INTERNAL_PORT=$(db_container_port "$container" "$port") || DB_CLIENT_INTERNAL_PORT=""
			return 0
		fi
		;;
	esac
	return 1
}

# write_client_defaults_file writes the client defaults file of the resolved
# database client. The connect timeout is only written for the mysql client:
# mysqldump does not know the option and refuses to start with it.
write_client_defaults_file() {
	local path=$1 with_timeout=${2:-no}
	local port=${DB_CLIENT_INTERNAL_PORT:-$DB_CLIENT_PORT}
	{
		printf '[client]\n'
		printf 'host=%s\n' "$DB_CLIENT_HOST"
		printf 'port=%s\n' "$port"
		printf 'user=%s\n' "$DB_CLIENT_USER"
		printf 'password=%s\n' "$DB_CLIENT_PASSWORD"
		if [ "$with_timeout" = "yes" ]; then
			printf 'connect-timeout=%s\n' "${DB_CLIENT_CONNECT_TIMEOUT:-10}"
		fi
	} > "$path"
	chmod 600 "$path"
}

# db_client_prepare copies the client defaults file into the database container.
db_client_prepare() {
	local cnf=$1
	if [ "$DB_CLIENT_MODE" != "docker" ]; then
		return 0
	fi
	if ! cat "$cnf" | docker exec -i "$DB_CLIENT_CONTAINER" sh -c 'cat > /tmp/upgrade-client.cnf && chmod 600 /tmp/upgrade-client.cnf'; then
		return 1
	fi
	return 0
}

# db_client_release removes the client defaults file from the container.
db_client_release() {
	if [ "$DB_CLIENT_MODE" != "docker" ]; then
		return 0
	fi
	docker exec "$DB_CLIENT_CONTAINER" sh -c 'rm -f /tmp/upgrade-client.cnf' >/dev/null 2>&1 || true
	return 0
}

# db_wait_client waits for a client process that was started in the
# background. Running the client in the background lets a signal interrupt the
# wait right away instead of after the client finished on its own.
db_wait_client() {
	local status=0
	wait "$DB_CLIENT_CHILD_PID" || status=$?
	DB_CLIENT_CHILD_PID=""
	return $status
}

# db_mysqldump writes a consistent dump of the database to the given file.
db_mysqldump() {
	local out=$1 err="$1.err" cnf status=0
	cnf=$(mktemp /tmp/upgrade-dump.XXXXXX.cnf)
	write_client_defaults_file "$cnf"
	if ! db_client_prepare "$cnf"; then
		rm -f "$cnf"
		return 1
	fi
	if [ "$DB_CLIENT_MODE" = "local" ]; then
		"$DB_CLIENT_DUMP_TOOL" --defaults-extra-file="$cnf" $MYSQLDUMP_FLAGS "$DB_CLIENT_DATABASE" > "$out" 2>"$err" &
	else
		docker exec "$DB_CLIENT_CONTAINER" sh -c \
			"$DB_CLIENT_DUMP_TOOL --defaults-extra-file=/tmp/upgrade-client.cnf $MYSQLDUMP_FLAGS '$DB_CLIENT_DATABASE'" > "$out" 2>"$err" &
	fi
	DB_CLIENT_CHILD_PID=$!
	db_wait_client || status=$?
	db_client_release
	rm -f "$cnf"
	if [ $status -ne 0 ]; then
		return 1
	fi
	rm -f "$err"
	return 0
}

# db_mysql_query runs a query and writes the result to stdout. The database
# defaults to the one of the resolved client.
db_mysql_query() {
	local query=$1 database=${2:-$DB_CLIENT_DATABASE} cnf status=0
	[ -n "$DB_CLIENT_QUERY_TOOL" ] || return 1
	cnf=$(mktemp /tmp/upgrade-query.XXXXXX.cnf)
	write_client_defaults_file "$cnf" yes
	if ! db_client_prepare "$cnf"; then
		rm -f "$cnf"
		return 1
	fi
	if [ "$DB_CLIENT_MODE" = "local" ]; then
		"$DB_CLIENT_QUERY_TOOL" --defaults-extra-file="$cnf" --batch --skip-column-names -e "$query" "$database" &
	else
		printf '%s;\n' "$query" | docker exec -i "$DB_CLIENT_CONTAINER" sh -c \
			"$DB_CLIENT_QUERY_TOOL --defaults-extra-file=/tmp/upgrade-client.cnf --batch --skip-column-names '$database'" &
	fi
	DB_CLIENT_CHILD_PID=$!
	db_wait_client || status=$?
	db_client_release
	rm -f "$cnf"
	return $status
}

# db_mysql_exec runs statements against the given database without a result set.
db_mysql_exec() {
	local statements=$1 database=${2:-$DB_CLIENT_DATABASE} cnf status=0
	[ -n "$DB_CLIENT_QUERY_TOOL" ] || return 1
	cnf=$(mktemp /tmp/upgrade-exec.XXXXXX.cnf)
	write_client_defaults_file "$cnf" yes
	if ! db_client_prepare "$cnf"; then
		rm -f "$cnf"
		return 1
	fi
	if [ "$DB_CLIENT_MODE" = "local" ]; then
		"$DB_CLIENT_QUERY_TOOL" --defaults-extra-file="$cnf" --batch --skip-column-names -e "$statements" "$database" &
	else
		printf '%s;\n' "$statements" | docker exec -i "$DB_CLIENT_CONTAINER" sh -c \
			"$DB_CLIENT_QUERY_TOOL --defaults-extra-file=/tmp/upgrade-client.cnf --batch --skip-column-names '$database'" &
	fi
	DB_CLIENT_CHILD_PID=$!
	db_wait_client || status=$?
	db_client_release
	rm -f "$cnf"
	return $status
}

# db_restore restores a dump file into the given database.
db_restore() {
	local dump=$1 database=$2 cnf status=0
	[ -n "$DB_CLIENT_QUERY_TOOL" ] || return 1
	cnf=$(mktemp /tmp/upgrade-restore.XXXXXX.cnf)
	write_client_defaults_file "$cnf" yes
	if ! db_client_prepare "$cnf"; then
		rm -f "$cnf"
		return 1
	fi
	if [ "$DB_CLIENT_MODE" = "local" ]; then
		"$DB_CLIENT_QUERY_TOOL" --defaults-extra-file="$cnf" --batch --skip-column-names "$database" < "$dump" &
	else
		docker exec -i "$DB_CLIENT_CONTAINER" sh -c \
			"$DB_CLIENT_QUERY_TOOL --defaults-extra-file=/tmp/upgrade-client.cnf --batch --skip-column-names '$database'" < "$dump" &
	fi
	DB_CLIENT_CHILD_PID=$!
	db_wait_client || status=$?
	db_client_release
	rm -f "$cnf"
	return $status
}

# db_table_row_counts writes the exact row count of every base table.
db_table_row_counts() {
	local database=${1:-$DB_CLIENT_DATABASE} tables table query="" first=1
	tables=$(db_mysql_query "select table_name from information_schema.tables where table_schema = '$database' and table_type = 'BASE TABLE' order by table_name" || true)
	for table in $tables; do
		if [ $first -eq 1 ]; then
			query="select '$table', count(*) from \`$table\`"
			first=0
		else
			query="$query union all select '$table', count(*) from \`$table\`"
		fi
	done
	[ -n "$query" ] || return 1
	db_mysql_query "$query" "$database"
}

# db_table_list writes the sorted list of the base tables of a database.
db_table_list() {
	local database=${1:-$DB_CLIENT_DATABASE}
	db_mysql_query "select table_name from information_schema.tables where table_schema = '$database' and table_type = 'BASE TABLE' order by table_name" "$database"
}
