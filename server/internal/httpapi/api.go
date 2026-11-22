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
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/lark"
	"github.com/gump/cotask/server/internal/secretbox"
	"github.com/gump/cotask/server/internal/storage"
	"github.com/gump/cotask/server/internal/store"
)

// API holds the dependencies shared by all handlers.
type API struct {
	store   *store.Store
	issuer  *auth.Issuer
	cfg     config.Config
	hub     *Hub
	engine  *engine.Engine
	lark    *lark.Client
	larkKey *[32]byte // nil when COTASK_LARK_SECRET_KEY is unset/invalid
	files   storage.Storage
}

func New(st *store.Store, issuer *auth.Issuer, cfg config.Config) *API {
	a := &API{store: st, issuer: issuer, cfg: cfg, hub: NewHub(), lark: lark.NewClient(), files: newStorage(cfg)}
	a.engine = engine.New(st)
	a.engine.OnChange = func(taskID string) {
		a.hub.Publish(roomTopic(taskID), "changed", map[string]string{"taskId": taskID})
	}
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
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "Last-Event-ID"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	r.Route("/api", func(r chi.Router) {
		// Long-lived SSE stream: no request timeout; auth via header or ?token=.
		r.Get("/chat/sessions/{id}/stream", a.handleChatStream)
		r.Get("/tasks/{id}/room/stream", a.handleRoomStream)
		// Files: an upload can take longer than the request timeout, and a
		// browser reads the content without an Authorization header.
		r.Post("/tasks/{id}/attachments", a.authAny(a.handleUploadAttachment))
		r.Get("/attachments/{id}/content", a.authAny(a.handleAttachmentContent))
		// Public Lark/Feishu inbound webhook (no JWT).
		r.Post("/lark/events", a.handleLarkEvents)
		// Public GitHub webhook; the signature of the shared secret authorizes it.
		r.Post("/github/webhook", a.handleGitHubWebhook)
		// GitHub sends the browser here after an installation of the App.
		r.Get("/github/setup", a.handleGitHubSetup)

		// Everything else gets a bounded request timeout.
		r.Group(func(r chi.Router) {
			r.Use(middleware.Timeout(30 * time.Second))

			r.Get("/health", a.handleHealth)

			// Auth (public)
			r.Post("/auth/register", a.handleRegister)
			r.Post("/auth/login", a.handleLogin)
			r.Get("/auth/status", a.handleAuthStatus)

			// A machine exchanges the code of a connect command for its token.
			r.Post("/daemon/connect", a.handleDaemonConnect)

			// Delivery of a turn (the bearer is the turn token, not a JWT).
			r.Post("/deliver", a.handleDeliver)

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
					r.Get("/{id}/states", a.handleListProjectStates)
					r.Post("/{id}/states", a.handleCreateState)
					r.Get("/{id}/workflows", a.handleListProjectWorkflows)
					r.Post("/{id}/workflows/install-templates", a.handleInstallTemplates)
					r.Post("/{id}/table/install", a.handleInstallTable)
					r.Post("/{id}/workflows/{wid}", a.handleSetProjectWorkflow)
					r.Delete("/{id}/workflows/{wid}", a.handleRemoveProjectWorkflow)
					r.Get("/{id}/repos", a.handleListProjectRepos)
					r.Post("/{id}/repos", a.handleSetProjectRepo)
				})

				r.Delete("/attachments/{id}", a.handleDeleteAttachment)
				r.Delete("/pull-requests/{id}", a.handleDeletePullRequest)
				r.Get("/github", a.handleGitHub)
				r.Get("/skills", a.handleListSkills)
				r.Post("/skills", a.handleCreateSkill)
				r.Get("/skills/{id}", a.handleGetSkill)
				r.Patch("/skills/{id}", a.handleUpdateSkill)
				r.Delete("/skills/{id}", a.handleDeleteSkill)
				r.Get("/states", a.handleListStates)
				r.Patch("/states/{id}", a.handleUpdateState)
				r.Delete("/states/{id}", a.handleDeleteState)

				r.Route("/workflows", func(r chi.Router) {
					r.Get("/", a.handleListWorkflows)
					r.Post("/", a.handleSaveWorkflow)
					r.Post("/validate", a.handleValidateWorkflow)
					r.Get("/{id}", a.handleGetWorkflow)
					r.Post("/{id}", a.handleSaveWorkflow)
					r.Delete("/{id}", a.handleDeleteWorkflow)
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
					// Room of a task.
					r.Get("/{id}/attachments", a.handleListAttachments)
					r.Get("/{id}/pull-requests", a.handleListPullRequests)
					r.Post("/{id}/pull-requests", a.handleLinkPullRequest)
					r.Get("/{id}/room", a.handleGetRoom)
					r.Get("/{id}/room/events", a.handleListRoomEvents)
					r.Post("/{id}/room/messages", a.handlePostRoomMessage)
					r.Post("/{id}/room/resolve", a.handleResolveRoom)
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
				r.Route("/agents", func(r chi.Router) {
					r.Get("/", a.handleListAgents)
					r.Post("/", a.handleCreateAgent)
					r.Get("/{id}", a.handleGetAgent)
					r.Patch("/{id}", a.handleUpdateAgent)
					r.Post("/{id}/archive", a.handleArchiveAgent)
					r.Post("/{id}/restore", a.handleRestoreAgent)
					r.Get("/{id}/env", a.handleGetAgentEnv)
					r.Put("/{id}/env", a.handleSetAgentEnv)
					r.Get("/{id}/jobs", a.handleListAgentJobs)
					r.Post("/{id}/cancel-jobs", a.handleCancelAgentJobs)
					r.Get("/{id}/usage", a.handleAgentUsage)
				})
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

				r.Delete("/machines/{daemonId}", a.handleDisconnectMachine)

				// Daemon protocol. The daemon sends the token of its machine,
				// or the JWT of a login.
				r.Route("/daemon", func(r chi.Router) {
					r.Post("/connect-codes", a.handleCreateConnectCode)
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
