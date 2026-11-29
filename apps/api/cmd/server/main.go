package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	echoprometheus "github.com/labstack/echo-prometheus"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
)

func newServer(store *userExploration, verify bearerVerifier) *echo.Echo {
	e := echo.New()

	e.Use(middleware.RequestID())
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		logRequest := middleware.RequestLogger()(next)
		return func(c *echo.Context) error {
			if c.Request().URL.Path == garminCallbackPath || c.Request().URL.Path == garminActivityPath {
				return next(c)
			}
			return logRequest(c)
		}
	})
	e.Use(middleware.Recover())
	e.Use(middleware.GzipWithConfig(middleware.GzipConfig{MinLength: 1024}))
	registry := prometheus.NewRegistry()
	e.Use(echoprometheus.NewMiddlewareWithConfig(echoprometheus.MiddlewareConfig{Subsystem: "noroadleft", Registerer: registry}))
	e.GET("/metrics", echoprometheus.NewHandlerWithConfig(echoprometheus.HandlerConfig{Gatherer: registry}))

	apiMux, _ := newAPI(store, verify)
	e.Any("/*", echo.WrapHandler(apiMux))

	return e
}

// Mount Huma's net/http adapter behind Echo v5.
func newAPI(store *userExploration, verify bearerVerifier) (*http.ServeMux, huma.API) {
	mux := http.NewServeMux()
	api := humago.New(mux, huma.DefaultConfig("NoRoadLeft API", "0.1.0"))
	registerV1(api, store, verify)
	return mux, api
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if len(os.Args) == 2 && os.Args[1] == "--export-openapi" {
		_, api := newAPI(nil, nil)
		spec, err := api.OpenAPI().YAML()
		if err == nil {
			_, err = os.Stdout.Write(spec)
		}
		if err != nil {
			logger.Error("cannot export OpenAPI", "error", err)
			os.Exit(1)
		}
		return
	}
	googleClientID := strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
	verify, err := configureBearer(googleClientID)
	if err != nil {
		logger.Error("cannot configure authentication", "error", err)
		os.Exit(1)
	}
	startup, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	deletions, err := openUserDeletions(startup, deletionDatabaseURL())
	cancelStartup()
	if err != nil {
		logger.Error("cannot initialize PostgreSQL account deletion storage")
		os.Exit(1)
	}
	defer deletions.db.Close()
	startup, cancelStartup = context.WithTimeout(context.Background(), 10*time.Second)
	storage, err := openPostgresExploration(startup, deletions.db)
	cancelStartup()
	if err != nil {
		logger.Error("cannot initialize PostgreSQL exploration storage")
		os.Exit(1)
	}
	store := newUserExploration(storage)
	startup, cancelStartup = context.WithTimeout(context.Background(), 10*time.Second)
	err = store.sharing.open(startup, deletions.db)
	cancelStartup()
	if err != nil {
		logger.Error("cannot initialize walk sharing", "error", err)
		os.Exit(1)
	}
	store.deletions = deletions
	store.sessions = postgresBrowserSessions{db: deletions.db}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startup, cancelStartup = context.WithTimeout(ctx, 10*time.Second)
	store.garmin, err = openGarmin(startup, deletions.db)
	cancelStartup()
	if err != nil {
		logger.Error("cannot initialize Garmin account linking", "error", err)
		os.Exit(1)
	}
	go store.runUserDeletions(ctx, logger)
	go store.runGarminSync(ctx, logger)
	server := newServer(store, verify)
	address := "127.0.0.1:8080"
	if configured := os.Getenv("HTTP_ADDR"); configured != "" {
		address = configured
	}
	logger.Info("starting HTTP server", "address", address)
	if err := server.Start(address); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("HTTP server stopped", "error", err)
		os.Exit(1)
	}
}
