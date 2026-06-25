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
	"github.com/gump/cotask/server/internal/lark"
	"github.com/gump/cotask/server/internal/secretbox"
	"github.com/gump/cotask/server/internal/store"
)

// API holds the dependencies shared by all handlers.
type API struct {
	store   *store.Store
	issuer  *auth.Issuer
	cfg     config.Config
	hub     *Hub
	lark    *lark.Client
	larkKey *[32]byte // nil when COTASK_LARK_SECRET_KEY is unset/invalid
}

func New(st *store.Store, issuer *auth.Issuer, cfg config.Config) *API {
	a := &API{store: st, issuer: issuer, cfg: cfg, hub: NewHub(), lark: lark.NewClient()}
	if cfg.LarkSecretKey != "" {
		if key, err := secretbox.ParseKey(cfg.LarkSecretKey); err == nil {
			a.larkKey = key
		}
	}
	return a
}

// Router builds the fully wired http.Handler.
func (a *API) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   a.cfg.CORSOrigins(),
		AllowedMethods:   []string{"GET", "POST", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "Last-Event-ID"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	r.Route("/api", func(r chi.Router) {
		// Long-lived SSE stream: no request timeout; auth via header or ?token=.
		r.Get("/chat/sessions/{id}/stream", a.handleChatStream)
		// Public Lark/Feishu inbound webhook (no JWT).
		r.Post("/lark/events", a.handleLarkEvents)

		// Everything else gets a bounded request timeout.
		r.Group(func(r chi.Router) {
			r.Use(middleware.Timeout(30 * time.Second))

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
					// Agent-task timeline + control (chat side).
					r.Get("/{id}/messages", a.handleTaskMessages)
					r.Post("/{id}/cancel", a.handleCancelTask)
				})

				r.Route("/labels", func(r chi.Router) {
					r.Get("/", a.handleListLabels)
					r.Post("/", a.handleCreateLabel)
					r.Delete("/{id}", a.handleDeleteLabel)
				})

				// Settings
				r.Get("/settings", a.handleGetSettings)
				r.Patch("/settings", a.handleUpdateSettings)

				// Agents / runtimes
				r.Get("/agents", a.handleListAgents)
				r.Get("/agents/{id}", a.handleGetAgent)
				r.Get("/runtimes", a.handleListRuntimes)

				// Chat
				r.Route("/chat/sessions", func(r chi.Router) {
					r.Get("/", a.handleListChatSessions)
					r.Post("/", a.handleCreateChatSession)
					r.Get("/{id}", a.handleGetChatSession)
					r.Patch("/{id}", a.handleUpdateChatSession)
					r.Delete("/{id}", a.handleDeleteChatSession)
					r.Get("/{id}/messages", a.handleListChatMessages)
					r.Post("/{id}/messages", a.handleSendChatMessage)
					r.Get("/{id}/pending-task", a.handlePendingTask)
					r.Post("/{id}/read", a.handleMarkChatRead)
				})

				// Daemon protocol (daemon sends the user's JWT).
				r.Route("/daemon", func(r chi.Router) {
					r.Post("/register", a.handleDaemonRegister)
					r.Post("/heartbeat", a.handleDaemonHeartbeat)
					r.Post("/runtimes/{rid}/tasks/claim", a.handleDaemonClaim)
					r.Post("/tasks/{tid}/start", a.handleDaemonStart)
					r.Post("/tasks/{tid}/session", a.handleDaemonSession)
					r.Post("/tasks/{tid}/messages", a.handleDaemonMessages)
					r.Get("/tasks/{tid}/status", a.handleDaemonStatus)
					r.Post("/tasks/{tid}/usage", a.handleDaemonUsage)
					r.Post("/tasks/{tid}/complete", a.handleDaemonComplete)
					r.Post("/tasks/{tid}/fail", a.handleDaemonFail)
				})

				// Lark / Feishu bindings
				r.Get("/integrations/lark/bindings", a.handleListLarkBindings)
				r.Post("/integrations/lark/bindings", a.handleCreateLarkBinding)
				r.Delete("/integrations/lark/bindings/{id}", a.handleDeleteLarkBinding)
			})
		})
	})

	return r
}
