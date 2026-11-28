package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"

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
	e.Use(middleware.RequestLogger())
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
	allowedSubject := strings.TrimSpace(os.Getenv("GOOGLE_ALLOWED_SUBJECT"))
	verify, err := configureBearer(googleClientID, allowedSubject, os.Getenv("API_TOKEN"))
	if err != nil {
		logger.Error("cannot configure authentication", "error", err)
		os.Exit(1)
	}
	ownerSubject := strings.TrimSpace(os.Getenv("EXPLORATION_OWNER_SUBJECT"))
	if ownerSubject == "" {
		ownerSubject = allowedSubject
	}
	var owner userID
	switch {
	case googleClientID == "" && ownerSubject != "":
		logger.Error("EXPLORATION_OWNER_SUBJECT requires GOOGLE_OAUTH_CLIENT_ID")
		os.Exit(1)
	case googleClientID == "":
		owner = localUser
	case ownerSubject != "":
		owner = identityUser(googleIssuer, ownerSubject)
	}
	path := os.Getenv("EXPLORATION_FILE")
	garminKey := strings.TrimSpace(os.Getenv("GARMIN_PERSONAL_API_KEY"))
	if garminKey != "" && (path == "" || owner == "" || (allowedSubject != "" && ownerSubject != allowedSubject)) {
		logger.Error("Garmin sync requires EXPLORATION_FILE and an explicit, permitted owner in Google mode")
		os.Exit(1)
	}
	store, err := openUserExploration(path, owner)
	if err != nil {
		logger.Error("cannot load exploration state", "error", err)
		os.Exit(1)
	}
	if garminKey != "" {
		state, err := store.forUser(owner)
		if err != nil {
			logger.Error("cannot load Garmin owner's exploration state", "error", err)
			os.Exit(1)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go newGarminSync(garminKey).run(ctx, state, logger)
	}
	server := newServer(store, verify)
	registerBrowser(server, googleClientID)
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
