package ui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/sinxy-sai/Vistrel/internal/index"
)

//go:embed static/*
var assets embed.FS

func integer(r *http.Request, name string, def int) int {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	n, _ := strconv.Atoi(v)
	return n
}

func Handler(s *index.Store) http.Handler {
	mux := http.NewServeMux()
	for path, file := range map[string]string{
		"/{$}":                       "index.html",
		"/search":                    "index.html",
		"/app.js":                    "app.js",
		"/landscape.js":              "landscape.js",
		"/style.css":                 "style.css",
		"/icon.svg":                  "favicon.svg", // Keep the original icon URL for bookmarks.
		"/favicon.svg":               "favicon.svg",
		"/favicon.ico":               "favicon.ico",
		"/Vistrel-Wordmark.svg":      "Vistrel-Wordmark.svg",
		"/Vistrel-Wordmark-dark.svg": "Vistrel-Wordmark-dark.svg",
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, assets, "static/"+file) })
	}
	api := func(path string, fn func(context.Context, *http.Request) (any, error)) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			value, err := fn(ctx, r)
			if err != nil {
				status, msg := http.StatusInternalServerError, "索引暂时不可用"
				if errors.Is(err, index.ErrQuery) {
					status, msg = 400, err.Error()
				}
				w.WriteHeader(status)
				value = map[string]string{"error": msg}
			}
			json.NewEncoder(w).Encode(value)
		})
	}
	api("/api/search", func(ctx context.Context, r *http.Request) (any, error) {
		return s.Search(ctx, index.Query{Text: r.URL.Query().Get("q"), Kind: r.URL.Query().Get("kind"), Page: integer(r, "page", 1), Size: integer(r, "size", 10)})
	})
	api("/api/suggest", func(ctx context.Context, r *http.Request) (any, error) { return s.Suggest(ctx, r.URL.Query().Get("q")) })
	api("/api/stats", func(ctx context.Context, r *http.Request) (any, error) { return s.Stats(ctx) })
	api("/healthz", func(ctx context.Context, r *http.Request) (any, error) {
		return map[string]string{"status": "ok"}, s.DB.PingContext(ctx)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, r)
	})
}
