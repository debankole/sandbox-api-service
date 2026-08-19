package config_test

import (
	"strings"
	"testing"

	"github.com/debankole/sbx/internal/config"
)

func setEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":        "postgres://e2b:e2b@localhost:5432/e2b",
		"REDIS_URL":           "redis://localhost:6379",
		"HYDRA_PUBLIC_URL":    "http://localhost:4444",
		"HYDRA_ISSUER":        "http://localhost:4444/",
		"HYDRA_JWKS_URL":      "http://localhost:4444/.well-known/jwks.json",
		"HYDRA_TOKEN_URL":     "http://localhost:4444/oauth2/token",
		"OAUTH_CLIENT_ID":     "e2b-assignment",
		"OAUTH_CLIENT_SECRET": "e2b-assignment-secret",
		"OAUTH_REDIRECT_URL":  "http://localhost:8080/auth/callback",
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	setEnv(t, validEnv())

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Port != 8080 {
		t.Errorf("Port = %d, want 8080", cfg.Port)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "info")
	}
	if cfg.RateLimitUserRPM != 300 || cfg.RateLimitUserBurst != 150 {
		t.Errorf("user rate defaults = %d/%d, want 300/150", cfg.RateLimitUserRPM, cfg.RateLimitUserBurst)
	}
	if cfg.RateLimitIPRPM != 20 || cfg.RateLimitIPBurst != 10 {
		t.Errorf("ip rate defaults = %d/%d, want 20/10", cfg.RateLimitIPRPM, cfg.RateLimitIPBurst)
	}
	if cfg.DBMaxConns != 20 || cfg.DBMinConns != 2 {
		t.Errorf("pool defaults = %d/%d, want 20/2", cfg.DBMaxConns, cfg.DBMinConns)
	}
}

func TestLoadRejectsPoolSizes(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"zero max":      {"DB_MAX_CONNS": "0"},
		"negative min":  {"DB_MIN_CONNS": "-1"},
		"min above max": {"DB_MAX_CONNS": "4", "DB_MIN_CONNS": "5"},
	} {
		t.Run(name, func(t *testing.T) {
			setEnv(t, validEnv())
			setEnv(t, env)

			if _, err := config.Load(); err == nil {
				t.Fatalf("Load() error = nil, want error for %s", name)
			}
		})
	}
}

func TestLoadAcceptsMinEqualToMaxConns(t *testing.T) {
	setEnv(t, validEnv())
	setEnv(t, map[string]string{"DB_MAX_CONNS": "5", "DB_MIN_CONNS": "5"})

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v: a fully pre-warmed pool is valid", err)
	}
	if cfg.DBMaxConns != 5 || cfg.DBMinConns != 5 {
		t.Errorf("pool = %d/%d, want 5/5", cfg.DBMaxConns, cfg.DBMinConns)
	}
}

func TestLoadReportsEveryMissingRequiredVar(t *testing.T) {
	for k := range validEnv() {
		t.Setenv(k, "")
	}

	_, err := config.Load()
	if err == nil {
		t.Fatal("Load() error = nil, want error listing missing vars")
	}
	for _, want := range []string{"DATABASE_URL", "REDIS_URL", "HYDRA_ISSUER", "OAUTH_CLIENT_SECRET"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err.Error(), want)
		}
	}
}

func TestLoadRejectsNonPositiveRateLimits(t *testing.T) {
	setEnv(t, validEnv())
	t.Setenv("RATE_LIMIT_USER_RPM", "0")

	_, err := config.Load()
	if err == nil {
		t.Fatal("Load() error = nil, want error: a zero refill rate makes the limiter divide by zero")
	}
}

func TestLoadDefaultsTrustedProxyHopsToZero(t *testing.T) {
	setEnv(t, validEnv())

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.TrustedProxyHops != 0 {
		t.Errorf("TrustedProxyHops = %d, want 0 (no proxy in front by default)", cfg.TrustedProxyHops)
	}
}

func TestLoadAcceptsZeroTrustedProxyHops(t *testing.T) {
	setEnv(t, validEnv())
	t.Setenv("TRUSTED_PROXY_HOPS", "0")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil: 0 is a valid, meaningful value", err)
	}
	if cfg.TrustedProxyHops != 0 {
		t.Errorf("TrustedProxyHops = %d, want 0", cfg.TrustedProxyHops)
	}
}

func TestLoadAcceptsPositiveTrustedProxyHops(t *testing.T) {
	setEnv(t, validEnv())
	t.Setenv("TRUSTED_PROXY_HOPS", "2")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.TrustedProxyHops != 2 {
		t.Errorf("TrustedProxyHops = %d, want 2", cfg.TrustedProxyHops)
	}
}

func TestLoadRejectsNegativeTrustedProxyHops(t *testing.T) {
	setEnv(t, validEnv())
	t.Setenv("TRUSTED_PROXY_HOPS", "-1")

	_, err := config.Load()
	if err == nil {
		t.Fatal("Load() error = nil, want error: a negative hop count is nonsensical")
	}
	if !strings.Contains(err.Error(), "TRUSTED_PROXY_HOPS") {
		t.Errorf("error %q does not mention TRUSTED_PROXY_HOPS", err.Error())
	}
}
