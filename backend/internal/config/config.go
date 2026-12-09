package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	defaultEnv      = "development"
	defaultHost     = "127.0.0.1"
	defaultPort     = 8080
	defaultLogLevel = "info"
)

// Config holds validated runtime configuration for the PayGuard backend.
type Config struct {
	Env         string
	Host        string
	Port        int
	DatabaseURL string
	LogLevel    slog.Level
}

// Addr returns the TCP listen address in "<host>:<port>" format.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// LogValue redacts sensitive credentials if Config is passed to slog.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("env", c.Env),
		slog.String("host", c.Host),
		slog.Int("port", c.Port),
		slog.String("log_level", c.LogLevel.String()),
		slog.String("database_url", "[REDACTED]"),
	)
}

// Load reads and validates configuration from process environment variables.
func Load() (Config, error) {
	return LoadFromLookup(os.Getenv)
}

// LoadFromLookup reads and validates configuration using the provided lookup function.
func LoadFromLookup(lookup func(string) string) (Config, error) {
	var errs []error

	env := strings.ToLower(strings.TrimSpace(lookup("APP_ENV")))
	if env == "" {
		env = defaultEnv
	}
	if !isValidEnv(env) {
		errs = append(errs, fmt.Errorf("APP_ENV must be one of development, test, staging, production (got %q)", env))
	}

	host := strings.TrimSpace(lookup("APP_HOST"))
	if host == "" {
		host = defaultHost
	} else if err := validateHost(host); err != nil {
		errs = append(errs, err)
	}

	port := defaultPort
	if rawPort := strings.TrimSpace(lookup("APP_PORT")); rawPort != "" {
		parsedPort, err := strconv.Atoi(rawPort)
		if err != nil || parsedPort < 1 || parsedPort > 65535 {
			errs = append(errs, fmt.Errorf("APP_PORT must be an integer between 1 and 65535 (got %q)", rawPort))
		} else {
			port = parsedPort
		}
	}

	rawLevel := strings.TrimSpace(lookup("LOG_LEVEL"))
	if rawLevel == "" {
		rawLevel = defaultLogLevel
	}
	logLevel, err := parseLogLevel(rawLevel)
	if err != nil {
		errs = append(errs, err)
	}

	dbURL := strings.TrimSpace(lookup("DATABASE_URL"))
	if dbURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	} else if err := validateDatabaseURL(dbURL); err != nil {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}

	return Config{
		Env:         env,
		Host:        host,
		Port:        port,
		DatabaseURL: dbURL,
		LogLevel:    logLevel,
	}, nil
}

func validateHost(host string) error {
	if net.ParseIP(host) != nil {
		return nil
	}
	if strings.ContainsAny(host, " \t\r\n/:") {
		return fmt.Errorf("APP_HOST must be a valid hostname or IP address without scheme or port (got %q)", host)
	}
	return nil
}

func isValidEnv(env string) bool {
	switch env {
	case "development", "test", "staging", "production":
		return true
	default:
		return false
	}
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(raw) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL must be one of debug, info, warn, error (got %q)", raw)
	}
}

func validateDatabaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("DATABASE_URL is not a valid URL")
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return fmt.Errorf("DATABASE_URL scheme must be postgres or postgresql (got %q)", parsed.Scheme)
	}
	if parsed.Host == "" {
		return errors.New("DATABASE_URL must include a host")
	}
	if strings.TrimPrefix(parsed.Path, "/") == "" {
		return errors.New("DATABASE_URL must include a database name")
	}
	return nil
}
