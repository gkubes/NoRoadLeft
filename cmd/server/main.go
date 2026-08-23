package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	echoprometheus "github.com/labstack/echo-prometheus"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
)

type helloResponse struct {
	Body struct {
		Message string `json:"message" example:"NoRoadLeft is running"`
	} `json:"body"`
}

func newServer() *echo.Echo {
	e := echo.New()

	e.Use(middleware.RequestID())
	e.Use(middleware.RequestLogger())
	e.Use(middleware.Recover())
	e.Use(echoprometheus.NewMiddleware("noroadleft"))
	e.GET("/metrics", echoprometheus.NewHandler())

	// Huma's Echo adapter currently targets Echo v4. Use its router-neutral
	// net/http adapter and mount the mux behind Echo v5 so the service can
	// follow the application's Echo v5 stack choice.
	apiMux := http.NewServeMux()
	api := humago.New(apiMux, huma.DefaultConfig("NoRoadLeft API", "0.1.0"))
	huma.Register(api, huma.Operation{
		OperationID: "get-hello",
		Method:      http.MethodGet,
		Path:        "/api/v1/hello",
		Summary:     "Check that the API is running",
		Tags:        []string{"system"},
	}, func(ctx context.Context, input *struct{}) (*helloResponse, error) {
		var response helloResponse
		response.Body.Message = "NoRoadLeft is running"
		return &response, nil
	})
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
