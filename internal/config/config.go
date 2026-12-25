package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds the runtime configuration of the API.
type Config struct {
	DBDSN     string
	HTTPPort  string
	JWTSecret string
}

// Load reads the configuration from the environment, falling back to
// development defaults that match docker-compose.yml.
func Load() (Config, error) {
	cfg := Config{
		DBDSN:     envOr("DB_DSN", "postgres://postgres:postgres@localhost:5432/job_tracker?sslmode=disable"),
		HTTPPort:  envOr("HTTP_PORT", "8080"),
		JWTSecret: os.Getenv("JWT_SECRET"),
	}

	if cfg.DBDSN == "" {
		return Config{}, errors.New("DB_DSN must not be empty")
	}

	if strings.TrimSpace(cfg.JWTSecret) == "" {
		return Config{}, errors.New("JWT_SECRET must not be empty")
	}

	port, err := strconv.Atoi(cfg.HTTPPort)
	if err != nil || port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("HTTP_PORT must be a valid port number, got %q", cfg.HTTPPort)
	}

	return cfg, nil
}

// Addr returns the address the HTTP server listens on.
func (c Config) Addr() string {
	return ":" + c.HTTPPort
}

func envOr(key, fallback string) string {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	return value
}
