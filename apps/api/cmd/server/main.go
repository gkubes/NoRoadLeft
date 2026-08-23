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

func newServer() *echo.Echo {
	e := echo.New()

	e.Use(middleware.RequestID())
	e.Use(middleware.RequestLogger())
	e.Use(middleware.Recover())
	registry := prometheus.NewRegistry()
	e.Use(echoprometheus.NewMiddlewareWithConfig(echoprometheus.MiddlewareConfig{Subsystem: "noroadleft", Registerer: registry}))
	e.GET("/metrics", echoprometheus.NewHandlerWithConfig(echoprometheus.HandlerConfig{Gatherer: registry}))

	// Huma's Echo adapter currently targets Echo v4. Use its router-neutral
	// net/http adapter and mount the mux behind Echo v5 so the service can
	// follow the application's Echo v5 stack choice.
	apiMux := http.NewServeMux()
	api := humago.New(apiMux, huma.DefaultConfig("NoRoadLeft API", "0.1.0"))
	registerV1(api)
	e.Any("/*", echo.WrapHandler(apiMux))

	return e
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	server := newServer()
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
