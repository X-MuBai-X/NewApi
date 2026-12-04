package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Severity classifies a preflight finding.
type Severity string

const (
	// SeverityCritical marks a configuration the gateway must not start with.
	SeverityCritical Severity = "critical"
	// SeverityWarning marks a configuration that starts but is likely wrong.
	SeverityWarning Severity = "warning"
	// SeverityInfo reports the resolved configuration for the operator.
	SeverityInfo Severity = "info"
)

// Check is one preflight finding.
type Check struct {
	Severity Severity
	Key      string
	Message  string
	Hint     string
}

// Report collects the findings of one preflight run.
type Report struct {
	Checks []Check
}

// Preflight inspects the deployment configuration and returns every finding.
// A critical finding means the gateway must not start with this configuration.
func Preflight(c *Config) Report {
	checks := make([]Check, 0, 16)
	add := func(severity Severity, key, message, hint string) {
		checks = append(checks, Check{Severity: severity, Key: key, Message: message, Hint: hint})
	}

	production := c.ProductionLike()

	dsn := strings.TrimSpace(c.Get("SQL_DSN"))
	switch {
	case dsn == "":
		if production {
			add(SeverityCritical, "SQL_DSN",
				"SQL_DSN is not set; the gateway would fall back to a local SQLite file",
				"set SQL_DSN=user:password@tcp(127.0.0.1:3306)/new_api?parseTime=true")
		} else {
			add(SeverityWarning, "SQL_DSN",
				"SQL_DSN is not set; the gateway uses a local SQLite database",
				"set SQL_DSN to a MySQL or PostgreSQL DSN before running more than one node")
		}
	case !validDSN(dsn, false):
		add(SeverityCritical, "SQL_DSN",
			fmt.Sprintf("SQL_DSN is malformed: %s", c.Mask("SQL_DSN")),
			"MySQL: user:password@tcp(host:port)/dbname; PostgreSQL: postgres://user:password@host/dbname")
	}

	if logDSN := strings.TrimSpace(c.Get("LOG_SQL_DSN")); logDSN != "" && !validDSN(logDSN, true) {
		add(SeverityCritical, "LOG_SQL_DSN",
			fmt.Sprintf("LOG_SQL_DSN is malformed: %s", c.Mask("LOG_SQL_DSN")),
			"MySQL: user:password@tcp(host:port)/dbname; ClickHouse: clickhouse://user:password@host:9000/dbname")
	}

	switch sessionSecret := strings.TrimSpace(c.Get("SESSION_SECRET")); {
	case sessionSecret == "":
		add(SeverityWarning, "SESSION_SECRET",
			"SESSION_SECRET is not set; the session key is regenerated on every restart and all logged-in sessions are invalidated",
			"set SESSION_SECRET to the output of: openssl rand -hex 32")
	case sessionSecret == "random_string":
		add(SeverityCritical, "SESSION_SECRET",
			"SESSION_SECRET still holds the example value random_string",
			"set SESSION_SECRET to the output of: openssl rand -hex 32")
	case len(sessionSecret) < 16:
		add(SeverityWarning, "SESSION_SECRET",
			"SESSION_SECRET is shorter than 16 characters",
			"use openssl rand -hex 32 to generate a strong secret")
	}

	switch cryptoSecret := strings.TrimSpace(c.Get("CRYPTO_SECRET")); {
	case cryptoSecret == "":
		add(SeverityWarning, "CRYPTO_SECRET",
			"CRYPTO_SECRET is not set; it falls back to SESSION_SECRET, so rotating the session key breaks the stored channel secrets",
			"set CRYPTO_SECRET to a separate long-lived value: openssl rand -hex 32")
	case len(cryptoSecret) < 16:
		add(SeverityWarning, "CRYPTO_SECRET",
			"CRYPTO_SECRET is shorter than 16 characters",
			"use openssl rand -hex 32 to generate a strong secret")
	}

	cookieSecure := c.Bool("SESSION_COOKIE_SECURE")
	trustedURL := strings.TrimSpace(c.Get("SESSION_COOKIE_TRUSTED_URL"))
	switch {
	case cookieSecure && trustedURL == "":
		add(SeverityCritical, "SESSION_COOKIE_TRUSTED_URL",
			"SESSION_COOKIE_SECURE=true requires SESSION_COOKIE_TRUSTED_URL; the strict origin guard would reject every login",
			"set SESSION_COOKIE_TRUSTED_URL=https://your-domain, comma separated for several origins")
	case !cookieSecure && trustedURL != "":
		add(SeverityCritical, "SESSION_COOKIE_TRUSTED_URL",
			"SESSION_COOKIE_TRUSTED_URL is set while SESSION_COOKIE_SECURE is not true; both must be configured together",
			"either add SESSION_COOKIE_SECURE=true or remove SESSION_COOKIE_TRUSTED_URL")
	}
	if production && !cookieSecure {
		add(SeverityWarning, "SESSION_COOKIE_SECURE",
			"the deployment looks like production but the session cookie is not marked secure",
			"set SESSION_COOKIE_SECURE=true together with SESSION_COOKIE_TRUSTED_URL")
	}

	if !c.Has("REDIS_CONN_STRING") {
		add(SeverityWarning, "REDIS_CONN_STRING",
			"REDIS_CONN_STRING is not set; channel, quota and option state cannot be shared between nodes",
			"set REDIS_CONN_STRING=redis://:password@127.0.0.1:6379/0")
	}
	if !c.Has("TZ") {
		add(SeverityWarning, "TZ",
			"TZ is not set; the process runs on the system time zone and scheduled tasks drift away from the business time zone",
			"set TZ=Asia/Shanghai")
	}
	if !c.Has("NODE_NAME") {
		add(SeverityWarning, "NODE_NAME",
			"NODE_NAME is not set; a multi-node deployment cannot tell its nodes apart",
			"set NODE_NAME=new-api-node-1")
	}
	if !c.Has("FRONTEND_BASE_URL") {
		add(SeverityWarning, "FRONTEND_BASE_URL",
			"FRONTEND_BASE_URL is not set; the console redirects and callbacks may point at the wrong origin",
			"set FRONTEND_BASE_URL=https://your-domain")
	}
	if !c.Bool("ERROR_LOG_ENABLED") {
		add(SeverityWarning, "ERROR_LOG_ENABLED",
			"ERROR_LOG_ENABLED is not enabled; failed upstream calls are not recorded",
			"set ERROR_LOG_ENABLED=true")
	}
	if !c.Bool("BATCH_UPDATE_ENABLED") {
		add(SeverityWarning, "BATCH_UPDATE_ENABLED",
			"BATCH_UPDATE_ENABLED is not enabled; quota and usage writes fall back to one statement per request",
			"set BATCH_UPDATE_ENABLED=true")
	}
	if c.Bool("DEBUG") {
		add(SeverityWarning, "DEBUG",
			"DEBUG=true turns on debug logging and may expose sensitive payloads",
			"set DEBUG=false in production")
	}
	if host := strings.TrimSpace(c.Get("HOST")); host == "" || host == "0.0.0.0" || host == "::" {
		add(SeverityWarning, "HOST",
			"the gateway listens on every network interface; it should only be exposed through a reverse proxy",
			"keep HOST=127.0.0.1 when nginx terminates the public traffic")
	}

	add(SeverityInfo, "VERSION", "version "+orUnset(c.Get("VERSION")), "")
	add(SeverityInfo, "LISTEN", "listening on "+listenAddress(c), "")
	add(SeverityInfo, "NODE_TYPE", "node type "+orUnset(c.Get("NODE_TYPE")), "")
	add(SeverityInfo, "SQL_DSN", "database "+orUnset(c.Mask("SQL_DSN")), "")
	add(SeverityInfo, "REDIS_CONN_STRING", "redis "+orUnset(c.Mask("REDIS_CONN_STRING")), "")

	return Report{Checks: checks}
}

// Probe dials the configured database and Redis endpoints. An unreachable
// endpoint is reported as a warning: reachability depends on the network the
// gateway runs in, so it never blocks the check on its own.
func Probe(c *Config, timeout time.Duration) []Check {
	checks := make([]Check, 0, 4)
	if dsn := strings.TrimSpace(c.Get("SQL_DSN")); dsn != "" {
		if host, port, ok := databaseEndpoint(dsn); ok {
			checks = append(checks, probeTarget("SQL_DSN", host, port, timeout))
		}
	}
	if connString := strings.TrimSpace(c.Get("REDIS_CONN_STRING")); connString != "" {
		if host, port, ok := redisEndpoint(connString); ok {
			checks = append(checks, probeTarget("REDIS_CONN_STRING", host, port, timeout))
		}
	}
	return checks
}

// BySeverity returns the findings of one severity in report order.
func (r Report) BySeverity(severity Severity) []Check {
	filtered := make([]Check, 0, len(r.Checks))
	for _, check := range r.Checks {
		if check.Severity == severity {
			filtered = append(filtered, check)
		}
	}
	return filtered
}

// HasCritical reports whether the report contains a critical finding.
func (r Report) HasCritical() bool {
	return len(r.BySeverity(SeverityCritical)) > 0
}

// Summary returns a one-line count of the findings.
func (r Report) Summary() string {
	return fmt.Sprintf("critical=%d warning=%d info=%d",
		len(r.BySeverity(SeverityCritical)),
		len(r.BySeverity(SeverityWarning)),
		len(r.BySeverity(SeverityInfo)))
}

// Render returns the report as operator-readable text.
func (r Report) Render() string {
	var builder strings.Builder
	builder.WriteString("==== configuration preflight report ====\n")
	for _, check := range r.Checks {
		fmt.Fprintf(&builder, "[%s] %s: %s\n", strings.ToUpper(string(check.Severity)), check.Key, check.Message)
		if check.Hint != "" {
			fmt.Fprintf(&builder, "        hint: %s\n", check.Hint)
		}
	}
	fmt.Fprintf(&builder, "---- %s ----\n", r.Summary())
	return builder.String()
}

func probeTarget(key, host string, port int, timeout time.Duration) Check {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", address, timeout)
	if err != nil {
		return Check{
			Severity: SeverityWarning,
			Key:      key,
			Message:  fmt.Sprintf("%s is not reachable: %v", address, err),
			Hint:     "check that the service is running, the address is correct and the firewall allows the connection",
		}
	}
	_ = conn.Close()
	return Check{Severity: SeverityInfo, Key: key, Message: address + " is reachable"}
}

// validDSN reports whether a connection string is usable. The primary
// database rejects ClickHouse, the log database accepts it.
func validDSN(dsn string, allowClickHouse bool) bool {
	if strings.HasPrefix(dsn, "local") {
		return true
	}
	if scheme, _, ok := strings.Cut(dsn, "://"); ok {
		switch scheme {
		case "postgres", "postgresql":
			parsed, err := url.Parse(dsn)
			return err == nil && parsed.Host != ""
		case "clickhouse":
			if !allowClickHouse {
				return false
			}
			parsed, err := url.Parse(dsn)
			return err == nil && parsed.Host != ""
		default:
			return false
		}
	}
	_, ok := mysqlDSNDatabase(dsn)
	return ok
}

// mysqlDSNDatabase returns the database name of a MySQL DSN such as
// user:password@tcp(host:port)/dbname?parseTime=true.
func mysqlDSNDatabase(dsn string) (string, bool) {
	for _, prefix := range []string{"@tcp(", "@unix("} {
		index := strings.Index(dsn, prefix)
		if index < 0 {
			continue
		}
		rest := dsn[index+len(prefix):]
		end := strings.Index(rest, ")")
		if end < 0 {
			continue
		}
		tail := rest[end+1:]
		if !strings.HasPrefix(tail, "/") {
			continue
		}
		database, _, _ := strings.Cut(tail[1:], "?")
		if strings.TrimSpace(database) == "" {
			continue
		}
		return database, true
	}
	return "", false
}

// databaseEndpoint returns the host and port the primary database listens on.
func databaseEndpoint(dsn string) (string, int, bool) {
	if scheme, _, ok := strings.Cut(dsn, "://"); ok {
		switch scheme {
		case "postgres", "postgresql", "clickhouse":
			parsed, err := url.Parse(dsn)
			if err != nil || parsed.Host == "" {
				return "", 0, false
			}
			return splitHostPort(parsed.Host)
		default:
			return "", 0, false
		}
	}
	for _, prefix := range []string{"@tcp(", "@unix("} {
		index := strings.Index(dsn, prefix)
		if index < 0 {
			continue
		}
		rest := dsn[index+len(prefix):]
		end := strings.Index(rest, ")")
		if end < 0 {
			continue
		}
		return splitHostPort(rest[:end])
	}
	return "", 0, false
}

// redisEndpoint returns the host and port of a Redis connection string.
func redisEndpoint(connString string) (string, int, bool) {
	if _, _, ok := strings.Cut(connString, "://"); ok {
		parsed, err := url.Parse(connString)
		if err != nil || parsed.Host == "" {
			return "", 0, false
		}
		return splitHostPort(parsed.Host)
	}
	return splitHostPort(connString)
}

func splitHostPort(hostPort string) (string, int, bool) {
	host, portText, err := net.SplitHostPort(hostPort)
	if err != nil {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return "", 0, false
	}
	return host, port, true
}

func listenAddress(c *Config) string {
	host := strings.TrimSpace(c.Get("HOST"))
	port := strings.TrimSpace(c.Get("PORT"))
	if port == "" {
		port = "3000"
	}
	return net.JoinHostPort(host, port)
}

func orUnset(value string) string {
	if strings.TrimSpace(value) == "" {
		return "unset"
	}
	return value
}
