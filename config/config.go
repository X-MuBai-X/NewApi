// Package config reads the deployment configuration from the process
// environment and validates it before the gateway starts serving traffic.
//
// The package depends on the standard library only. It is loaded by the
// common package during startup, so importing any project package here would
// create an import cycle.
package config

import (
	"maps"
	"os"
	"strconv"
	"strings"
)

// Config is an immutable snapshot of the deployment environment.
type Config struct {
	values map[string]string
}

// Load snapshots the current process environment.
func Load() *Config {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		values[key] = value
	}
	return &Config{values: values}
}

// New builds a Config from an explicit environment map.
func New(env map[string]string) *Config {
	values := make(map[string]string, len(env))
	maps.Copy(values, env)
	return &Config{values: values}
}

// Get returns the raw value of key, or an empty string when it is unset.
func (c *Config) Get(key string) string {
	return c.values[key]
}

// Has reports whether key is set to a non-blank value.
func (c *Config) Has(key string) bool {
	return strings.TrimSpace(c.values[key]) != ""
}

// Bool reports whether key holds a truthy value.
func (c *Config) Bool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(c.values[key])) {
	case "1", "t", "true", "y", "yes", "on":
		return true
	}
	return false
}

// Int returns the integer value of key, or 0 when it is unset or malformed.
func (c *Config) Int(key string) int {
	value, err := strconv.Atoi(strings.TrimSpace(c.values[key]))
	if err != nil {
		return 0
	}
	return value
}

// Mask renders a configuration value with its secret part hidden, so a report
// can be pasted into a ticket without leaking credentials.
func (c *Config) Mask(key string) string {
	value := c.Get(key)
	if value == "" {
		return ""
	}
	if masked, ok := maskDSN(value); ok {
		return masked
	}
	if isSecretKey(key) {
		return "***"
	}
	return value
}

// ProductionLike reports whether the deployment looks like a public-facing
// production node rather than a local development box.
func (c *Config) ProductionLike() bool {
	if c.Bool("DEBUG") {
		return false
	}
	if c.Bool("SESSION_COOKIE_SECURE") {
		return true
	}
	switch strings.TrimSpace(c.Get("HOST")) {
	case "", "127.0.0.1", "localhost", "::1":
	default:
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Get("FRONTEND_BASE_URL"))), "https://")
}

// maskDSN hides the password of a connection string. It handles the MySQL
// DSN form (user:password@tcp(host:port)/db) as well as the URL form
// (scheme://user:password@host/db).
func maskDSN(value string) (string, bool) {
	prefix := ""
	body := value
	if scheme, rest, ok := strings.Cut(value, "://"); ok {
		prefix = scheme + "://"
		body = rest
	}
	at := strings.Index(body, "@")
	if at < 0 {
		return value, false
	}
	userinfo := body[:at]
	if !strings.Contains(userinfo, ":") {
		return value, false
	}
	user, _, _ := strings.Cut(userinfo, ":")
	return prefix + user + ":***@" + body[at+1:], true
}

func isSecretKey(key string) bool {
	upper := strings.ToUpper(key)
	for _, suffix := range []string{"_SECRET", "_TOKEN", "_PASSWORD", "_PASSWD", "_KEY", "_CREDENTIAL"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	return false
}
