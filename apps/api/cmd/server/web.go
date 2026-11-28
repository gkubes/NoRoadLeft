package main

import (
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
)

//go:embed web
var browserFiles embed.FS

func registerBrowser(e *echo.Echo, googleClientID string) {
	files, err := fs.Sub(browserFiles, "web")
	if err != nil {
		panic(err)
	}
	page := template.Must(template.ParseFS(files, "index.html"))
	assets := http.FileServer(http.FS(files))
	e.GET("/", func(c *echo.Context) error {
		h := c.Response().Header()
		csp := "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
		style := "; style-src 'self' 'unsafe-inline'"
		referrer := "no-referrer"
		if googleClientID != "" {
			style += " https://accounts.google.com/gsi/style"
			csp += "; script-src 'self' https://accounts.google.com/gsi/client; frame-src https://accounts.google.com/gsi/; connect-src 'self' https://accounts.google.com/gsi/"
			referrer = "no-referrer-when-downgrade"
			h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		}
		h.Set("Content-Security-Policy", csp+style)
		h.Set("Referrer-Policy", referrer)
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Type", "text/html; charset=utf-8")
		return page.Execute(c.Response(), googleClientID)
	})
	e.GET("/web/*", echo.WrapHandler(http.StripPrefix("/web", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, ".js") && !strings.HasSuffix(r.URL.Path, ".css") &&
			r.URL.Path != "/brand-mark.svg" && !strings.HasPrefix(r.URL.Path, "/vendor/images/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		assets.ServeHTTP(w, r)
	}))))
}
