package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	disbursement "github.com/veryharfan/disbursement"
	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/config"
	"github.com/veryharfan/disbursement/internal/handler"
	"github.com/veryharfan/disbursement/internal/logger"
	"github.com/veryharfan/disbursement/internal/middleware"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/repository"
	"github.com/veryharfan/disbursement/internal/response"
	"github.com/veryharfan/disbursement/internal/service"
)

func main() {
	if err := run(); err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logger.New(cfg.App.LogLevel)
	slog.SetDefault(log)

	ctx, stopListeningForSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopListeningForSignals()

	db, err := repository.Connect(ctx, cfg.Database)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := repository.Migrate(db, disbursement.Migrations); err != nil {
		return err
	}
	log.Info("migrations applied")

	auditor := service.NewAuditor(repository.NewAuditRepository(db), cfg.Audit)
	auditor.Start()

	janitor := service.NewJanitor(
		repository.NewIdempotencyRepository(db),
		repository.NewRefreshTokenRepository(db),
		cfg.Cleanup,
	)
	janitor.Start()

	server := &http.Server{
		Addr:              ":" + cfg.App.Port,
		Handler:           newRouter(cfg, db, auditor),
		ReadHeaderTimeout: 10 * time.Second,
	}

	serverFailed := make(chan error, 1)
	go func() {
		log.Info("server listening", "port", cfg.App.Port, "environment", cfg.App.Environment)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverFailed <- err
		}
	}()

	select {
	case err := <-serverFailed:
		return err
	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.App.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "error", err)
	}

	drainCtx, cancelDrain := context.WithTimeout(context.Background(), cfg.Audit.DrainTimeout)
	defer cancelDrain()
	if err := auditor.Shutdown(drainCtx); err != nil {
		log.Error("audit queue drain timed out, entries lost", "error", err)
	}

	janitorCtx, cancelJanitor := context.WithTimeout(context.Background(), cfg.Cleanup.Timeout)
	defer cancelJanitor()
	if err := janitor.Shutdown(janitorCtx); err != nil {
		log.Error("cleanup worker did not stop in time", "error", err)
	}

	log.Info("server stopped")
	return nil
}

func newRouter(cfg *config.Config, db *sql.DB, auditor *service.Auditor) *gin.Engine {
	if cfg.App.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()
	router.HandleMethodNotAllowed = true
	router.Use(middleware.RequestID(), middleware.AccessLog(), middleware.Recovery())

	router.NoRoute(func(c *gin.Context) {
		response.Fail(c, apperr.NotFound("Endpoint"))
	})
	router.NoMethod(func(c *gin.Context) {
		response.Fail(c, apperr.MethodNotAllowed(c.Request.Method))
	})

	handler.UseJSONFieldNames()

	health := handler.NewHealth(db)
	router.GET("/health", health.Check)

	users := repository.NewUserRepository(db)
	refreshTokens := repository.NewRefreshTokenRepository(db)
	tokenIssuer := service.NewTokenIssuer(cfg.JWT.Secret, cfg.JWT.AccessTokenTTL, cfg.JWT.RefreshTokenTTL)
	transactions := repository.NewTxManager(db)
	authHandler := handler.NewAuth(service.NewAuthService(transactions, users, refreshTokens, tokenIssuer))

	auth := router.Group("/auth")
	auth.POST("/login", authHandler.Login)
	auth.POST("/refresh", authHandler.Refresh)
	auth.POST("/logout", authHandler.Logout)

	protected := router.Group("/")
	protected.Use(middleware.Authenticate(tokenIssuer))
	if cfg.RateLimit.Enabled {
		createLimiter := middleware.NewUserRateLimiter(cfg.RateLimit.CreatePerMinute, cfg.RateLimit.IdleTTL)
		protected.Use(middleware.RateLimit(middleware.RateLimitRules{
			Standard: middleware.NewUserRateLimiter(cfg.RateLimit.StandardPerMinute, cfg.RateLimit.IdleTTL),
			Overrides: map[string]*middleware.UserRateLimiter{
				"POST /disbursements":       createLimiter,
				"POST /disbursements/batch": createLimiter,
			},
		}))
	}

	disbursementHandler := handler.NewDisbursement(service.NewDisbursementService(
		transactions,
		repository.NewDisbursementRepository(db),
		repository.NewIdempotencyRepository(db),
		auditor,
		cfg.Idempotency.TTL,
	))

	auditHandler := handler.NewAudit(service.NewAuditService(repository.NewAuditRepository(db)))

	disbursements := protected.Group("/disbursements")
	disbursements.GET("", disbursementHandler.List)
	disbursements.GET("/:id", disbursementHandler.Get)
	disbursements.POST("", disbursementHandler.Create)
	disbursements.POST("/batch", disbursementHandler.CreateBatch)
	disbursements.PATCH("/:id/status",
		middleware.RequireRole(model.RoleAdmin, model.RoleSuperadmin), disbursementHandler.UpdateStatus)
	disbursements.DELETE("/:id",
		middleware.RequireRole(model.RoleSuperadmin), disbursementHandler.Delete)

	protected.GET("/audit-logs", middleware.RequireRole(model.RoleSuperadmin), auditHandler.List)

	return router
}
