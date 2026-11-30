// Copyright (c) 2026 lingbyte. All rights reserved.

package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/LingByte/miniseadrama/internal/configs"
	"github.com/LingByte/miniseadrama/internal/constants"
	"github.com/LingByte/miniseadrama/internal/handlers"
	"github.com/LingByte/miniseadrama/internal/listeners"
	localmw "github.com/LingByte/miniseadrama/internal/middlewares"
	"github.com/LingByte/miniseadrama/internal/models"
	"github.com/LingByte/miniseadrama/internal/seed"
	"github.com/LingByte/miniseadrama/pkg/apidocs"
	"github.com/LingByte/miniseadrama/pkg/bootstrap"
	pkgcache "github.com/LingByte/miniseadrama/pkg/cache"
	"github.com/LingByte/miniseadrama/pkg/common/eventbus"
	"github.com/LingByte/miniseadrama/pkg/common/i18n"
	i18ngin "github.com/LingByte/miniseadrama/pkg/common/i18n/gin"
	"github.com/LingByte/miniseadrama/pkg/common/jwtutil"
	jwtingin "github.com/LingByte/miniseadrama/pkg/common/jwtutil/gin"
	"github.com/LingByte/miniseadrama/pkg/common/logger"
	"github.com/LingByte/miniseadrama/pkg/common/middleware"
	"github.com/LingByte/miniseadrama/pkg/common/response"
	respgin "github.com/LingByte/miniseadrama/pkg/common/response/gin"
	pkgfallback "github.com/LingByte/miniseadrama/pkg/fallback"
	pkglock "github.com/LingByte/miniseadrama/pkg/lock"
	pkgretry "github.com/LingByte/miniseadrama/pkg/retry"
	pkgstorage "github.com/LingByte/miniseadrama/pkg/storage"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Build metadata (injected via ldflags).
var (
	Version   = "dev"
	BuildTime = "unknown"
	GitCommit = "none"
)

func main() {
	doInit := flag.Bool("init", false, "run DB AutoMigrate, then start the server")
	doSeed := flag.Bool("seed", false, "upsert ADMIN_* into DB, then start the server (no migrate)")
	flag.Parse()

	info := &handlers.AppInfo{
		Name:      "miniseadrama",
		Version:   Version,
		BuildTime: BuildTime,
		GitCommit: GitCommit,
	}

	// Load configuration: root .env then configs/.env (existing env vars win)
	for _, envPath := range []string{".env", "configs/.env"} {
		if err := configs.LoadEnvFile(envPath); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "failed to load %s: %v\n", envPath, err)
		}
	}
	cfg, err := configs.Load("configs/config.yaml")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		os.Exit(1)
	}

	// Initialize timezone
	logger.InitTimezone(constants.TimezoneShanghai)

	// Initialize logger (zap + lumberjack rotation + sensitive field masking)
	if err := logger.Init(&logger.LogConfig{
		Level:           cfg.Logging.Level,
		Filename:        cfg.Logging.Filename,
		MaxSize:         cfg.Logging.MaxSize,
		MaxAge:          cfg.Logging.MaxAge,
		MaxBackups:      cfg.Logging.MaxBackups,
		Daily:           cfg.Logging.Daily,
		SensitiveFields: cfg.Logging.SensitiveFields,
	}, cfg.App.Environment); err != nil {
		fmt.Fprintf(os.Stderr, "failed to init logger: %v\n", err)
		os.Exit(1)
	}

	// Initialize i18n (multi-language translation)
	supportedLocales := make([]i18n.Locale, len(cfg.I18n.SupportedLocales))
	for i, loc := range cfg.I18n.SupportedLocales {
		supportedLocales[i] = i18n.Locale(loc)
	}
	i18nManager := i18n.NewManager(&i18n.Config{
		DefaultLocale:    i18n.Locale(cfg.I18n.DefaultLocale),
		SupportedLocales: supportedLocales,
		FallbackLocale:   i18n.Locale(cfg.I18n.FallbackLocale),
		TranslationsPath: cfg.I18n.TranslationsPath,
	})
	// Wire i18n resolver into the response package for automatic message translation
	respgin.Resolver = response.ResolverFunc(func(key string, args ...any) string {
		return i18nManager.T(i18nManager.GetDefaultLocale(), key, args...)
	})

	// Create bootstrap application
	appOpts := []bootstrap.Option{
		bootstrap.WithProfile(cfg.App.Environment),
		bootstrap.WithBannerText(info.Name),
		bootstrap.WithShutdownTimeout(15 * time.Second),
	}

	// Database：默认只连接，不自动 migration。
	// -init → AutoMigrate 后继续启动；-seed → 初始化 ADMIN_* 后继续启动。
	var db *gorm.DB
	if cfg.Database.DSN != "" {
		db, err = configs.InitDB(cfg.Database)
		if err != nil {
			logger.Lg.Error("failed to init database", zap.Error(err))
			os.Exit(1)
		}
		if *doInit {
			if err := migrateSchema(db); err != nil {
				logger.Lg.Error("migration failed", zap.Error(err))
				os.Exit(1)
			}
			logger.Lg.Info("database migration completed (-init)")
		} else if err := ensureAdminScriptPayloadLongtext(db); err != nil {
			// 非 -init 启动也把 payload 升到 LONGTEXT，避免 AI 整剧正文触发 TEXT 64KB 写失败
			logger.Lg.Warn("ensure admin_scripts.payload longtext failed", zap.Error(err))
		}
		if *doSeed {
			if err := runSeed(db); err != nil {
				logger.Lg.Error("seed failed", zap.Error(err))
				os.Exit(1)
			}
			logger.Lg.Info("database seed completed (-seed)")
		}
	} else if *doInit || *doSeed {
		logger.Lg.Error("database.dsn is empty; set APP_DATABASE_DSN before -init/-seed")
		os.Exit(1)
	}

	// Initialize object storage (pkg/storage, default local backend + HMAC signed media URLs)
	displayTTL, _ := time.ParseDuration(cfg.Storage.DisplayURLTTL)
	downloadTTL, _ := time.ParseDuration(cfg.Storage.DownloadURLTTL)
	signSecret := []byte(strings.TrimSpace(cfg.Storage.SignSecret))
	if len(signSecret) == 0 {
		signSecret = []byte(cfg.JWT.Secret)
	}
	if err = pkgstorage.Init(
		cfg.Storage.Driver, cfg.Storage.Root, cfg.Storage.Region,
		cfg.Storage.Endpoint, cfg.Storage.AccessKey, cfg.Storage.SecretKey,
		cfg.Storage.PublicURLBase, cfg.Storage.MaxFileSize,
		pkgstorage.InitOptions{
			SignSecret:  signSecret,
			DisplayTTL:  displayTTL,
			DownloadTTL: downloadTTL,
			Private:     cfg.Storage.Private,
		},
	); err != nil {
		logger.Lg.Error("failed to init storage", zap.Error(err))
		os.Exit(1)
	}
	logger.Lg.Info("storage ready", zap.String("driver", pkgstorage.DriverName), zap.String("root", cfg.Storage.Root))

	// Initialize cache (pkg/cache, default memory backend)
	if err = pkgcache.Init(cfg.Cache.Driver, cfg.Cache.DefaultTTL, cfg.Cache.CleanupInterval); err != nil {
		logger.Lg.Error("failed to init cache", zap.Error(err))
		os.Exit(1)
	}

	// Initialize distributed lock (pkg/lock, default memory backend)
	if err = pkglock.Init(cfg.Lock.Driver, cfg.Lock.DefaultTTL, cfg.Lock.RetryDelay); err != nil {
		logger.Lg.Error("failed to init lock manager", zap.Error(err))
		os.Exit(1)
	}

	// Initialize retry strategy (pkg/retry)
	pkgretry.Init(cfg.Retry.MaxAttempts, cfg.Retry.InitialDelay, cfg.Retry.MaxDelay, cfg.Retry.Factor, cfg.Retry.Jitter)

	// Initialize fallback/degradation strategy (pkg/fallback)
	pkgfallback.Init(cfg.Fallback.Enabled, cfg.Fallback.DefaultMessage, cfg.Fallback.StatusCode)

	// Initialize timeout + circuit breaker manager (ling-base/middleware)
	recoveryTimeout, _ := time.ParseDuration(cfg.CircuitBreaker.RecoveryTimeout)
	middleware.InitTimeoutCircuitManager(
		middleware.TimeoutConfig{
			DefaultTimeout: 30 * time.Second,
			// 生成类接口耗时长：透传 Python 任务、Word 下载、生图（约 1 分钟以上）
			EndpointTimeouts: map[string]time.Duration{
				"/api/v1/ai/": 5 * time.Minute,
			},
			FallbackResponse: map[string]interface{}{"error": "service_unavailable", "message": "service temporarily unavailable"},
		},
		middleware.CircuitBreakerConfig{
			FailureThreshold:      cfg.CircuitBreaker.FailureThreshold,
			SuccessThreshold:      3,
			OpenTimeout:           recoveryTimeout,
			MaxConcurrentRequests: cfg.CircuitBreaker.MinRequests,
		},
		true,                       // enableTimeout
		cfg.CircuitBreaker.Enabled, // enableCircuitBreaker
	)

	// Initialize JWT authentication (ling-base/common/jwtutil)
	accessTTL, _ := time.ParseDuration(cfg.JWT.AccessTTL)
	refreshTTL, _ := time.ParseDuration(cfg.JWT.RefreshTTL)
	jwtAuth, err := jwtutil.New(jwtutil.Config{
		Secret:     []byte(cfg.JWT.Secret),
		Issuer:     cfg.JWT.Issuer,
		AccessTTL:  accessTTL,
		RefreshTTL: refreshTTL,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to init JWT: %v\n", err)
		os.Exit(1)
	}
	info.JWTAuth = jwtAuth

	app := bootstrap.New(info.Name, appOpts...)
	events := app.Events()

	// Register event listeners (post-processing for domain events)
	app.AddInitHook(constants.HookRegisterListeners, func(ctx context.Context) error {
		listeners.Register(events, db)
		return nil
	})

	// Register HTTP server as a lifecycle component
	app.Register("http-server", &httpServerComponent{
		info:        info,
		cfg:         cfg,
		db:          db,
		events:      events,
		jwtAuth:     jwtAuth,
		i18nManager: i18nManager,
	})
	// Register cache as a lifecycle component (graceful shutdown)
	app.Register("cache", &cacheComponent{})

	// Start (blocks until a shutdown signal is received)
	if err := app.Run(); err != nil {
		logger.Lg.Error("application failed to start", zap.Error(err))
		os.Exit(1)
	}
}

// HTTP server lifecycle component

type httpServerComponent struct {
	info        *handlers.AppInfo
	cfg         *configs.Config
	db          *gorm.DB
	events      eventbus.Bus
	server      *http.Server
	jwtAuth     *jwtutil.Auth
	i18nManager *i18n.Manager
}

// cacheComponent wraps the cache as a bootstrap lifecycle component.
type cacheComponent struct{}

func (c *cacheComponent) Start(ctx context.Context) error { return nil }
func (c *cacheComponent) Stop(ctx context.Context) error {
	return pkgcache.Close()
}
func (c *cacheComponent) IsRunning() bool { return true }

func (c *httpServerComponent) Start(ctx context.Context) error {
	// Use Release mode in production
	if c.cfg.App.Environment == "prod" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()

	// Global middleware (ling-base/middleware)
	// Order matters: RequestID → Logger → PanicRecovery → CORS
	r.Use(middleware.RequestIDMiddleware())
	r.Use(middleware.LoggerMiddleware(logger.Lg))
	r.Use(middleware.PanicRecovery())
	r.Use(middleware.CORS())
	// i18n middleware (detects language from Accept-Language / query param / cookie)
	r.Use(i18ngin.Middleware(c.i18nManager))
	r.Use(localmw.RateLimit(c.cfg.RateLimit))
	r.Use(middleware.CircuitBreakerMiddleware())
	// JWT auth middleware (public paths are automatically skipped)
	if c.jwtAuth != nil {
		r.Use(jwtingin.Middleware(c.jwtAuth, jwtingin.WithPublicPaths(
			"/health", "/live", "/ready", "/api/v1/version",
			"/api/v1/auth/login", "/api/v1/auth/refresh",
			"/api/v1/register",
			"/api/v1/bootstrap",
			"/api/v1/scripts", // 书架分页 + 试读详情（游客可访问）
			"/api/v1/ai/domestic-catalog", // 国内漫剧字幕目录列表（读本地文件，无需鉴权）
			"/api/v1/media", // 封面等签名 URL，img 标签无法带 JWT
			"/api/v1/pay/notify",
			"/pay/return",
			"/docs", "/openapi",
		)))
	}
	// Mount apidocs first to get huma.API (for registering routes with OpenAPI docs)
	docsEnabled := c.cfg.Docs.Enabled
	api := apidocs.Mount(r, apidocs.Options{
		Title:       c.info.Name + " API",
		Version:     c.info.Version,
		Description: "miniseadrama RESTful API documentation",
		DocsPath:    c.cfg.Docs.Path,
		DarkMode:    c.cfg.Docs.DarkMode,
		EnabledFunc: func() bool { return docsEnabled },
	})

	// Create handlers and register routes (humax.Group: Gin + OpenAPI docs)
	h := handlers.New(c.cfg, *c.info, c.db, c.events)
	h.Register(r, api)
	h.StartPayReconciler()

	c.server = &http.Server{
		Addr:         fmt.Sprintf(":%d", c.cfg.Server.Port),
		Handler:      r,
		ReadTimeout:  c.cfg.Server.ReadTimeout,
		WriteTimeout: c.cfg.Server.WriteTimeout,
		IdleTimeout:  c.cfg.Server.IdleTimeout,
	}

	go func() {
		logger.Lg.Info("HTTP server started",
			zap.String("addr", c.server.Addr),
			zap.String("version", c.info.Version))
		if err := c.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Lg.Error("HTTP server error", zap.Error(err))
		}
	}()

	return nil
}

func (c *httpServerComponent) Stop(ctx context.Context) error {
	logger.Lg.Info("shutting down HTTP server...")
	return c.server.Shutdown(ctx)
}

func (c *httpServerComponent) IsRunning() bool {
	return c.server != nil
}

func migrateSchema(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("database is nil")
	}
	return db.AutoMigrate(&models.User{}, &models.AdminScript{}, &models.Order{})
}

// ensureAdminScriptPayloadLongtext 把既有 TEXT 列升级为 LONGTEXT（幂等，仅 MySQL）。
func ensureAdminScriptPayloadLongtext(db *gorm.DB) error {
	if db == nil || db.Dialector.Name() != "mysql" {
		return nil
	}
	return db.Exec("ALTER TABLE admin_scripts MODIFY COLUMN payload LONGTEXT").Error
}

// runSeed upserts the ADMIN_* account（不做 migration；需表已存在或同时加 -init）。
func runSeed(db *gorm.DB) error {
	admin, err := seed.LoadAdminEnv()
	if err != nil {
		return err
	}
	if db == nil {
		return fmt.Errorf("database is nil")
	}
	if err := seed.UpsertAdmin(db, admin); err != nil {
		return err
	}
	fmt.Printf("seed ok: admin %s (%s)\n", admin.Email, admin.Username)
	return nil
}
