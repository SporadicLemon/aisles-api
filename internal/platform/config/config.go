// Package config reads the service's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
)

// Config holds every setting the API and the admin command read at start-up.
type Config struct {
	Port             string
	DatabaseURL      string
	TrustedProxyHops int
	RateLimitRPS     float64
	RateLimitBurst   int
	PostcodesBaseURL string
	OverpassURL      string
	LogLevel         slog.Level
	// CORSAllowOrigin is one exact origin allowed to read responses in a browser (local
	// Swagger UI). Empty, the default, sends no CORS headers.
	CORSAllowOrigin string
}

// Load builds a Config from getenv (usually os.Getenv), applying defaults and checking
// values. Errors name the variable that is wrong.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Port:             orDefault(getenv("PORT"), "8080"),
		DatabaseURL:      strings.TrimSpace(getenv("DATABASE_URL")),
		PostcodesBaseURL: orDefault(getenv("POSTCODES_BASE_URL"), "https://api.postcodes.io"),
		OverpassURL:      orDefault(getenv("OVERPASS_URL"), "https://overpass-api.de/api/interpreter"),
	}
	var errs []error
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}

	hops, err := intVar(getenv, "TRUSTED_PROXY_HOPS", 1)
	if err == nil && (hops < 0 || hops > 5) {
		err = fmt.Errorf("TRUSTED_PROXY_HOPS must be between 0 and 5, got %d", hops)
	}
	errs = append(errs, err)
	cfg.TrustedProxyHops = hops

	rps := 10.0
	if v := getenv("RATE_LIMIT_RPS"); v != "" {
		parsed, perr := strconv.ParseFloat(v, 64)
		switch {
		case perr != nil:
			errs = append(errs, fmt.Errorf("RATE_LIMIT_RPS must be a number, got %q", v))
		case parsed <= 0:
			errs = append(errs, fmt.Errorf("RATE_LIMIT_RPS must be above 0, got %v", parsed))
		default:
			rps = parsed
		}
	}
	cfg.RateLimitRPS = rps

	burst, err := intVar(getenv, "RATE_LIMIT_BURST", 30)
	if err == nil && burst < 1 {
		err = fmt.Errorf("RATE_LIMIT_BURST must be at least 1, got %d", burst)
	}
	errs = append(errs, err)
	cfg.RateLimitBurst = burst

	if v := getenv("LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", v))
		}
	}

	if v := strings.TrimSpace(getenv("CORS_ALLOW_ORIGIN")); v != "" {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
			u.Host == "" || u.Path != "" || u.RawQuery != "" || strings.ContainsAny(v, ", ") {
			errs = append(errs, fmt.Errorf("CORS_ALLOW_ORIGIN must be one origin such as http://localhost:8081, got %q", v))
		} else {
			cfg.CORSAllowOrigin = v
		}
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func orDefault(v, fallback string) string {
	if v = strings.TrimSpace(v); v != "" {
		return v
	}
	return fallback
}

func intVar(getenv func(string) string, name string, fallback int) (int, error) {
	v := getenv(name)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a whole number, got %q", name, v)
	}
	return n, nil
}
