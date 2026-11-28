package main

import (
	"errors"
	"log/slog"
	"net/http"
	"os"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	echoprometheus "github.com/labstack/echo-prometheus"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
)

func newServer(verify bearerVerifier) *echo.Echo {
	e := echo.New()

	e.Use(middleware.RequestID())
	e.Use(middleware.RequestLogger())
	e.Use(middleware.Recover())
	registry := prometheus.NewRegistry()
	e.Use(echoprometheus.NewMiddlewareWithConfig(echoprometheus.MiddlewareConfig{Subsystem: "noroadleft", Registerer: registry}))
	e.GET("/metrics", echoprometheus.NewHandlerWithConfig(echoprometheus.HandlerConfig{Gatherer: registry}))

	apiMux, _ := newAPI(verify)
	e.Any("/*", echo.WrapHandler(apiMux))

	return e
}

// Mount Huma's net/http adapter behind Echo v5.
func newAPI(verify bearerVerifier) (*http.ServeMux, huma.API) {
	mux := http.NewServeMux()
	api := humago.New(mux, huma.DefaultConfig("NoRoadLeft API", "0.1.0"))
	registerV1(api, verify)
	return mux, api
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	verify, err := configureBearer(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"), os.Getenv("GOOGLE_ALLOWED_SUBJECT"), os.Getenv("API_TOKEN"))
	if err != nil {
		logger.Error("cannot configure authentication", "error", err)
		os.Exit(1)
	}
	server := newServer(verify)
	address := ":8080"
	if configured := os.Getenv("HTTP_ADDR"); configured != "" {
		address = configured
	}
	logger.Info("starting HTTP server", "address", address)
	if err := server.Start(address); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("HTTP server stopped", "error", err)
		os.Exit(1)
	}
}
