package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func healthyProductionEnv() map[string]string {
	return map[string]string{
		"SQL_DSN":                    "root:pass@tcp(127.0.0.1:3306)/new_api?parseTime=true",
		"SESSION_SECRET":             "0123456789abcdef0123456789abcdef",
		"CRYPTO_SECRET":              "abcdef0123456789abcdef0123456789",
		"SESSION_COOKIE_SECURE":      "true",
		"SESSION_COOKIE_TRUSTED_URL": "https://118.145.242.79",
		"REDIS_CONN_STRING":          "redis://:pass@127.0.0.1:6379/0",
		"TZ":                         "Asia/Shanghai",
		"NODE_NAME":                  "new-api-node-1",
		"FRONTEND_BASE_URL":          "https://118.145.242.79",
		"ERROR_LOG_ENABLED":          "true",
		"BATCH_UPDATE_ENABLED":       "true",
		"HOST":                       "127.0.0.1",
		"PORT":                       "3000",
		"VERSION":                    "v1",
	}
}

func findCheck(report Report, severity Severity, key string) (Check, bool) {
	for _, check := range report.Checks {
		if check.Severity == severity && check.Key == key {
			return check, true
		}
	}
	return Check{}, false
}

func TestPreflightAcceptsCompleteProductionConfig(t *testing.T) {
	report := Preflight(New(healthyProductionEnv()))

	assert.False(t, report.HasCritical(), report.Render())
	assert.Empty(t, report.BySeverity(SeverityWarning), report.Render())
	assert.Equal(t, "critical=0 warning=0 info=5", report.Summary())
}

func TestPreflightCriticalFindings(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(env map[string]string)
		key    string
	}{
		{
			name:   "production without SQL_DSN",
			mutate: func(env map[string]string) { delete(env, "SQL_DSN") },
			key:    "SQL_DSN",
		},
		{
			name:   "malformed SQL_DSN",
			mutate: func(env map[string]string) { env["SQL_DSN"] = "root:pass@127.0.0.1:3306/new_api" },
			key:    "SQL_DSN",
		},
		{
			name:   "malformed LOG_SQL_DSN",
			mutate: func(env map[string]string) { env["LOG_SQL_DSN"] = "not-a-dsn" },
			key:    "LOG_SQL_DSN",
		},
		{
			name:   "placeholder session secret",
			mutate: func(env map[string]string) { env["SESSION_SECRET"] = "random_string" },
			key:    "SESSION_SECRET",
		},
		{
			name:   "secure cookie without trusted url",
			mutate: func(env map[string]string) { delete(env, "SESSION_COOKIE_TRUSTED_URL") },
			key:    "SESSION_COOKIE_TRUSTED_URL",
		},
		{
			name:   "trusted url without secure cookie",
			mutate: func(env map[string]string) { env["SESSION_COOKIE_SECURE"] = "false" },
			key:    "SESSION_COOKIE_TRUSTED_URL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := healthyProductionEnv()
			tt.mutate(env)

			report := Preflight(New(env))

			require.True(t, report.HasCritical(), report.Render())
			_, found := findCheck(report, SeverityCritical, tt.key)
			assert.True(t, found, report.Render())
		})
	}
}

func TestPreflightWarningFindings(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(env map[string]string)
		key    string
	}{
		{
			name:   "missing session secret",
			mutate: func(env map[string]string) { delete(env, "SESSION_SECRET") },
			key:    "SESSION_SECRET",
		},
		{
			name:   "short session secret",
			mutate: func(env map[string]string) { env["SESSION_SECRET"] = "short" },
			key:    "SESSION_SECRET",
		},
		{
			name:   "missing crypto secret",
			mutate: func(env map[string]string) { delete(env, "CRYPTO_SECRET") },
			key:    "CRYPTO_SECRET",
		},
		{
			name:   "missing redis",
			mutate: func(env map[string]string) { delete(env, "REDIS_CONN_STRING") },
			key:    "REDIS_CONN_STRING",
		},
		{
			name:   "missing time zone",
			mutate: func(env map[string]string) { delete(env, "TZ") },
			key:    "TZ",
		},
		{
			name:   "missing node name",
			mutate: func(env map[string]string) { delete(env, "NODE_NAME") },
			key:    "NODE_NAME",
		},
		{
			name:   "missing frontend base url",
			mutate: func(env map[string]string) { delete(env, "FRONTEND_BASE_URL") },
			key:    "FRONTEND_BASE_URL",
		},
		{
			name:   "error log disabled",
			mutate: func(env map[string]string) { env["ERROR_LOG_ENABLED"] = "false" },
			key:    "ERROR_LOG_ENABLED",
		},
		{
			name:   "batch update disabled",
			mutate: func(env map[string]string) { env["BATCH_UPDATE_ENABLED"] = "false" },
			key:    "BATCH_UPDATE_ENABLED",
		},
		{
			name:   "debug enabled",
			mutate: func(env map[string]string) { env["DEBUG"] = "true" },
			key:    "DEBUG",
		},
		{
			name:   "listens on every interface",
			mutate: func(env map[string]string) { env["HOST"] = "0.0.0.0" },
			key:    "HOST",
		},
		{
			name: "production without secure cookie",
			mutate: func(env map[string]string) {
				env["SESSION_COOKIE_SECURE"] = "false"
				delete(env, "SESSION_COOKIE_TRUSTED_URL")
			},
			key: "SESSION_COOKIE_SECURE",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := healthyProductionEnv()
			tt.mutate(env)

			report := Preflight(New(env))

			_, found := findCheck(report, SeverityWarning, tt.key)
			assert.True(t, found, report.Render())
		})
	}
}

func TestPreflightWithoutDatabaseOnLocalHostIsNotCritical(t *testing.T) {
	env := healthyProductionEnv()
	delete(env, "SQL_DSN")
	env["SESSION_COOKIE_SECURE"] = "false"
	delete(env, "SESSION_COOKIE_TRUSTED_URL")
	env["FRONTEND_BASE_URL"] = "http://localhost:3000"

	report := Preflight(New(env))

	assert.False(t, report.HasCritical(), report.Render())
	_, found := findCheck(report, SeverityWarning, "SQL_DSN")
	assert.True(t, found, report.Render())
}

func TestProbeReportsUnreachableEndpoint(t *testing.T) {
	env := healthyProductionEnv()
	env["SQL_DSN"] = "root:pass@tcp(127.0.0.1:1)/new_api"
	delete(env, "REDIS_CONN_STRING")

	checks := Probe(New(env), 2*time.Second)

	require.Len(t, checks, 1)
	assert.Equal(t, SeverityWarning, checks[0].Severity)
	assert.Equal(t, "SQL_DSN", checks[0].Key)
}

func TestMaskHidesCredentials(t *testing.T) {
	c := New(healthyProductionEnv())

	assert.Equal(t, "root:***@tcp(127.0.0.1:3306)/new_api?parseTime=true", c.Mask("SQL_DSN"))
	assert.Equal(t, "redis://:***@127.0.0.1:6379/0", c.Mask("REDIS_CONN_STRING"))
	assert.Equal(t, "***", c.Mask("SESSION_SECRET"))
	assert.Equal(t, "https://118.145.242.79", c.Mask("FRONTEND_BASE_URL"))
}

func TestValidDSN(t *testing.T) {
	assert.True(t, validDSN("root:pass@tcp(127.0.0.1:3306)/new_api?parseTime=true", false))
	assert.True(t, validDSN("postgres://user:pass@127.0.0.1:5432/new_api", false))
	assert.True(t, validDSN("local", false))
	assert.True(t, validDSN("clickhouse://user:pass@127.0.0.1:9000/logs", true))
	assert.False(t, validDSN("clickhouse://user:pass@127.0.0.1:9000/logs", false))
	assert.False(t, validDSN("root:pass@tcp(127.0.0.1:3306)/", false))
	assert.False(t, validDSN("root:pass@tcp(127.0.0.1:3306)", false))
	assert.False(t, validDSN("not-a-dsn", false))
}
