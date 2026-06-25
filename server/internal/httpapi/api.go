// Package httpapi wires the chi router, middleware and JSON handlers that make
// up the cotask REST API. It is the single source of truth for the HTTP
// contract consumed by the web, iOS and CLI clients.
package httpapi

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/store"
)

// API holds the dependencies shared by all handlers.
type API struct {
	store  *store.Store
	issuer *auth.Issuer
	cfg    config.Config
}

func New(st *store.Store, issuer *auth.Issuer, cfg config.Config) *API {
	return &API{store: st, issuer: issuer, cfg: cfg}
}

// Router builds the fully wired http.Handler.
func (a *API) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   a.cfg.CORSOrigins(),
		AllowedMethods:   []string{"GET", "POST", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	r.Route("/api", func(r chi.Router) {
		r.Get("/health", a.handleHealth)

		// Auth (public)
		r.Post("/auth/register", a.handleRegister)
		r.Post("/auth/login", a.handleLogin)
		r.Get("/auth/status", a.handleAuthStatus)

		// Authenticated routes
		r.Group(func(r chi.Router) {
			r.Use(a.requireAuth)

			r.Get("/auth/me", a.handleMe)
			r.Get("/users", a.handleListUsers)

			r.Route("/projects", func(r chi.Router) {
				r.Get("/", a.handleListProjects)
				r.Post("/", a.handleCreateProject)
				r.Get("/{id}", a.handleGetProject)
				r.Patch("/{id}", a.handleUpdateProject)
				r.Delete("/{id}", a.handleDeleteProject)
			})

			r.Route("/tasks", func(r chi.Router) {
				r.Get("/", a.handleListTasks)
				r.Post("/", a.handleCreateTask)
				r.Get("/{id}", a.handleGetTask)
				r.Patch("/{id}", a.handleUpdateTask)
				r.Delete("/{id}", a.handleDeleteTask)
			})

			r.Route("/labels", func(r chi.Router) {
				r.Get("/", a.handleListLabels)
				r.Post("/", a.handleCreateLabel)
				r.Delete("/{id}", a.handleDeleteLabel)
			})
		})
	})

	return r
}
