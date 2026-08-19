package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/config"
	"github.com/debankole/sbx/internal/project"
	"github.com/debankole/sbx/internal/sandbox"
	"github.com/debankole/sbx/internal/store/postgres"
	redisstore "github.com/debankole/sbx/internal/store/redis"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

type app struct {
	handler http.Handler

	close func()
}

func newApp(bootCtx context.Context, cfg config.Config, logger *slog.Logger) (*app, error) {
	var closers []func()
	closeAll := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}

	pool, err := postgres.NewPool(bootCtx, cfg.DatabaseURL, int32(cfg.DBMaxConns), int32(cfg.DBMinConns))
	if err != nil {
		return nil, err
	}
	closers = append(closers, pool.Close)

	redisOpts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("parse redis url: %w", err)
	}

	redisOpts.DialTimeout = 3 * time.Second
	redisOpts.ReadTimeout = 2 * time.Second
	redisOpts.WriteTimeout = 2 * time.Second
	redisClient := redis.NewClient(redisOpts)
	closers = append(closers, func() { _ = redisClient.Close() })

	verifierCtx, stopVerifier := context.WithCancel(context.Background())
	closers = append(closers, stopVerifier)
	verifier, err := auth.NewVerifier(verifierCtx, cfg.HydraJWKSURL, cfg.HydraIssuer)
	if err != nil {
		closeAll()
		return nil, err
	}

	store := postgres.NewStore(pool)
	resolver := auth.NewResolver(store, 30*time.Second, time.Now)

	states := redisstore.NewStateStore(redisClient)
	flow := auth.NewFlow(auth.FlowConfig{
		AuthorizeURL: cfg.HydraPublicURL + "/oauth2/auth",
		TokenURL:     cfg.HydraTokenURL,
		ClientID:     cfg.OAuthClientID,
		ClientSecret: cfg.OAuthClientSecret,
		RedirectURL:  cfg.OAuthRedirectURL,
	}, states, nil)
	provisioner := auth.NewProvisioningService(verifier, store)
	projectSvc := project.NewService(store)
	sandboxSvc := sandbox.NewService(store)

	handler := httpapi.NewRouter(httpapi.Deps{
		Logger:      logger,
		Pinger:      pingers{pool: pool, redis: redisClient},
		Verifier:    verifier,
		Resolver:    resolver,
		Users:       store,
		Flow:        flow,
		Provisioner: provisioner,
		Projects:    projectSvc,
		Members:     projectSvc,
		Membership:  projectSvc,
		Sandboxes:   sandboxSvc,
		Limiter:     redisstore.NewLimiter(redisClient, time.Now),
		Plans:       store,
		RateLimits: httpapi.RateLimitConfig{
			UserRPM:          cfg.RateLimitUserRPM,
			UserBurst:        cfg.RateLimitUserBurst,
			IPRPM:            cfg.RateLimitIPRPM,
			IPBurst:          cfg.RateLimitIPBurst,
			TrustedProxyHops: cfg.TrustedProxyHops,
		},
	})

	return &app{handler: handler, close: closeAll}, nil
}

type pingers struct {
	pool  *pgxpool.Pool
	redis *redis.Client
}

func (p pingers) PingPostgres(ctx context.Context) error { return p.pool.Ping(ctx) }
func (p pingers) PingRedis(ctx context.Context) error    { return p.redis.Ping(ctx).Err() }
