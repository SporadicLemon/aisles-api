package config

import (
	"log/slog"
	"strings"
	"testing"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestLoadDefaultsAndValidation(t *testing.T) {
	t.Parallel()

	cfg, err := Load(env(map[string]string{"DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		Port:             "8080",
		DatabaseURL:      "postgres://x",
		TrustedProxyHops: 1,
		RateLimitRPS:     10,
		RateLimitBurst:   30,
		PostcodesBaseURL: "https://api.postcodes.io",
		OverpassURL:      "https://overpass-api.de/api/interpreter",
		LogLevel:         slog.LevelInfo,

		SentryEnvironment:      "development",
		SentryTracesSampleRate: 1.0,
	}
	if cfg != want {
		t.Fatalf("cfg = %+v, want %+v", cfg, want)
	}

	bad := []struct {
		vars    map[string]string
		mention string
	}{
		{map[string]string{}, "DATABASE_URL"},
		{map[string]string{"DATABASE_URL": "x", "TRUSTED_PROXY_HOPS": "9"}, "TRUSTED_PROXY_HOPS"},
		{map[string]string{"DATABASE_URL": "x", "TRUSTED_PROXY_HOPS": "-1"}, "TRUSTED_PROXY_HOPS"},
		{map[string]string{"DATABASE_URL": "x", "RATE_LIMIT_RPS": "abc"}, "RATE_LIMIT_RPS"},
		{map[string]string{"DATABASE_URL": "x", "RATE_LIMIT_RPS": "0"}, "RATE_LIMIT_RPS"},
		{map[string]string{"DATABASE_URL": "x", "RATE_LIMIT_BURST": "0"}, "RATE_LIMIT_BURST"},
		{map[string]string{"DATABASE_URL": "x", "LOG_LEVEL": "loud"}, "LOG_LEVEL"},
	}
	for _, b := range bad {
		if _, err := Load(env(b.vars)); err == nil || !strings.Contains(err.Error(), b.mention) {
			t.Errorf("Load(%v) error = %v, want one mentioning %s", b.vars, err, b.mention)
		}
	}

	cfg, err = Load(env(map[string]string{"DATABASE_URL": "x", "PORT": "9000", "LOG_LEVEL": "debug", "TRUSTED_PROXY_HOPS": "0"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != "9000" || cfg.LogLevel != slog.LevelDebug || cfg.TrustedProxyHops != 0 {
		t.Fatalf("overrides not applied: %+v", cfg)
	}
}

func TestLoadCORSAllowOrigin(t *testing.T) {
	t.Parallel()
	cfg, err := Load(env(map[string]string{"DATABASE_URL": "x", "CORS_ALLOW_ORIGIN": "http://localhost:8081"}))
	if err != nil || cfg.CORSAllowOrigin != "http://localhost:8081" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	for _, bad := range []string{"*", "localhost:8081", "http://localhost:8081/", "http://a.example, http://b.example"} {
		_, err := Load(env(map[string]string{"DATABASE_URL": "x", "CORS_ALLOW_ORIGIN": bad}))
		if err == nil || !strings.Contains(err.Error(), "CORS_ALLOW_ORIGIN") {
			t.Errorf("CORS_ALLOW_ORIGIN=%q: err = %v", bad, err)
		}
	}
}

func TestLoadSentry(t *testing.T) {
	t.Parallel()

	cfg, err := Load(env(map[string]string{
		"DATABASE_URL":       "x",
		"SENTRY_DSN":         " https://k@o1.ingest.sentry.io/2 ",
		"SENTRY_ENVIRONMENT": "production",
		"IMPORT_SCHEDULE":    "0 4 * * 0",
		"LEARN_SCHEDULE":     " 30 3 * * * ",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SentryDSN != "https://k@o1.ingest.sentry.io/2" || cfg.SentryEnvironment != "production" ||
		cfg.SentryTracesSampleRate != 0.1 || cfg.ImportSchedule != "0 4 * * 0" || cfg.LearnSchedule != "30 3 * * *" {
		t.Fatalf("cfg = %+v", cfg)
	}

	cfg, err = Load(env(map[string]string{"DATABASE_URL": "x", "SENTRY_TRACES_SAMPLE_RATE": "0.25"}))
	if err != nil || cfg.SentryTracesSampleRate != 0.25 {
		t.Fatalf("rate = %v, err = %v", cfg.SentryTracesSampleRate, err)
	}

	for _, vars := range []map[string]string{
		{"DATABASE_URL": "x", "SENTRY_TRACES_SAMPLE_RATE": "1.5"},
		{"DATABASE_URL": "x", "SENTRY_TRACES_SAMPLE_RATE": "lots"},
		{"DATABASE_URL": "x", "IMPORT_SCHEDULE": "weekly"},
		{"DATABASE_URL": "x", "LEARN_SCHEDULE": "nightly"},
	} {
		if _, err := Load(env(vars)); err == nil {
			t.Errorf("Load(%v): want an error", vars)
		} else if name := firstKeyExcept(vars, "DATABASE_URL"); !strings.Contains(err.Error(), name) {
			t.Errorf("Load(%v) = %v, want it to name %s", vars, err, name)
		}
	}
}

func firstKeyExcept(vars map[string]string, skip string) string {
	for k := range vars {
		if k != skip {
			return k
		}
	}
	return ""
}
