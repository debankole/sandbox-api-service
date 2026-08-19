// Package config loads and validates service configuration from the environment.
package config

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port int

	DatabaseURL string
	RedisURL    string

	DBMaxConns int
	DBMinConns int

	HydraPublicURL string
	HydraIssuer    string
	HydraJWKSURL   string
	HydraTokenURL  string

	OAuthClientID     string
	OAuthClientSecret string
	OAuthRedirectURL  string

	LogLevel string

	RateLimitUserRPM   int
	RateLimitUserBurst int
	RateLimitIPRPM     int
	RateLimitIPBurst   int

	TrustedProxyHops int
}

// Load reads configuration from the environment, applies defaults, and
// validates the result.
func Load() (Config, error) {
	var errs []string

	req := func(key string) string {
		v := os.Getenv(key)
		if strings.TrimSpace(v) == "" {
			errs = append(errs, key+" is required")
		}
		return v
	}
	intWithDefault := func(key string, def int) int {
		raw := os.Getenv(key)
		if strings.TrimSpace(raw) == "" {
			return def
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s must be an integer, got %q", key, raw))
			return def
		}
		return n
	}
	strWithDefault := func(key, def string) string {
		if v := os.Getenv(key); strings.TrimSpace(v) != "" {
			return v
		}
		return def
	}

	cfg := Config{
		Port:               intWithDefault("PORT", 8080),
		DatabaseURL:        req("DATABASE_URL"),
		RedisURL:           req("REDIS_URL"),
		DBMaxConns:         intWithDefault("DB_MAX_CONNS", 20),
		DBMinConns:         intWithDefault("DB_MIN_CONNS", 2),
		HydraPublicURL:     req("HYDRA_PUBLIC_URL"),
		HydraIssuer:        req("HYDRA_ISSUER"),
		HydraJWKSURL:       req("HYDRA_JWKS_URL"),
		HydraTokenURL:      req("HYDRA_TOKEN_URL"),
		OAuthClientID:      req("OAUTH_CLIENT_ID"),
		OAuthClientSecret:  req("OAUTH_CLIENT_SECRET"),
		OAuthRedirectURL:   req("OAUTH_REDIRECT_URL"),
		LogLevel:           strWithDefault("LOG_LEVEL", "info"),
		RateLimitUserRPM:   intWithDefault("RATE_LIMIT_USER_RPM", 300),
		RateLimitUserBurst: intWithDefault("RATE_LIMIT_USER_BURST", 150),
		RateLimitIPRPM:     intWithDefault("RATE_LIMIT_IP_RPM", 20),
		RateLimitIPBurst:   intWithDefault("RATE_LIMIT_IP_BURST", 10),
		TrustedProxyHops:   intWithDefault("TRUSTED_PROXY_HOPS", 0),
	}

	for _, c := range []struct {
		key string
		val int
	}{
		{"PORT", cfg.Port},
		{"DB_MAX_CONNS", cfg.DBMaxConns},
		{"RATE_LIMIT_USER_RPM", cfg.RateLimitUserRPM},
		{"RATE_LIMIT_USER_BURST", cfg.RateLimitUserBurst},
		{"RATE_LIMIT_IP_RPM", cfg.RateLimitIPRPM},
		{"RATE_LIMIT_IP_BURST", cfg.RateLimitIPBurst},
	} {
		if c.val <= 0 {
			errs = append(errs, fmt.Sprintf("%s must be positive, got %d", c.key, c.val))
		}
	}

	if cfg.DBMaxConns > math.MaxInt32 {
		errs = append(errs, fmt.Sprintf("DB_MAX_CONNS must be at most %d, got %d", math.MaxInt32, cfg.DBMaxConns))
	}
	if cfg.DBMinConns < 0 {
		errs = append(errs, fmt.Sprintf("DB_MIN_CONNS must not be negative, got %d", cfg.DBMinConns))
	}
	if cfg.DBMinConns > cfg.DBMaxConns {
		errs = append(errs, fmt.Sprintf("DB_MIN_CONNS (%d) must not exceed DB_MAX_CONNS (%d)",
			cfg.DBMinConns, cfg.DBMaxConns))
	}

	if cfg.TrustedProxyHops < 0 {
		errs = append(errs, fmt.Sprintf("TRUSTED_PROXY_HOPS must not be negative, got %d", cfg.TrustedProxyHops))
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %s", strings.Join(errs, "; "))
	}
	return cfg, nil
}
