// Package httpapi wires the chi router, middleware and JSON handlers that make
// up the cotask REST API. It is the single source of truth for the HTTP
// contract consumed by the web, iOS and CLI clients.
package httpapi

import (
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/githubapp"
	"github.com/gump/cotask/server/internal/lark"
	"github.com/gump/cotask/server/internal/models"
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
	github  *githubapp.Client
	google  *auth.GoogleVerifier // nil when Google sign-in is off

	routerOnce sync.Once
	handler    http.Handler
}

// router returns the router of the API, built once. A proposal of the bot
// runs through it again when a person applies it.
func (a *API) router() http.Handler {
	a.routerOnce.Do(func() { a.handler = a.buildRouter() })
	return a.handler
}

func New(st *store.Store, issuer *auth.Issuer, cfg config.Config) *API {
	a := &API{store: st, issuer: issuer, cfg: cfg, hub: NewHub(), lark: lark.NewClient(), files: newStorage(cfg),
		github: &githubapp.Client{
			ClientID: cfg.GitHubClientID, ClientSecret: cfg.GitHubClientSecret, WebURL: cfg.GitHubURL, APIURL: cfg.GitHubAPIURL,
		}}
	if len(cfg.GoogleClientIDs) > 0 {
		a.google = auth.NewGoogleVerifier(cfg.GoogleClientIDs, cfg.GoogleJWKSURL)
	}
	a.engine = engine.New(st)
	a.engine.OnChange = func(taskID string) {
		a.hub.Publish(roomTopic(taskID), "changed", map[string]string{"taskId": taskID})
	}
	a.engine.OnBotChange = func(projectID string, publishStatus bool) {
		a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
		if publishStatus {
			a.publishBotStatus(projectID)
		}
	}
	if cfg.LarkSecretKey != "" {
		if key, err := secretbox.ParseKey(cfg.LarkSecretKey); err == nil {
			a.larkKey = key
		}
	}
	return a
}

// Router builds the fully wired http.Handler.
// Router returns the HTTP handler of the API.
func (a *API) Router() http.Handler { return a.router() }

func (a *API) buildRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   a.cfg.CORSOrigins(),
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "Last-Event-ID", teamHeader, "X-Cotask-Turn-Token"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	// The roles of a team; see permissions.go.
	admin, owner := a.requireRole(models.RoleAdmin), a.requireRole(models.RoleOwner)

	r.Route("/api", func(r chi.Router) {
		// Long-lived SSE stream: no request timeout; auth via header or ?token=.
		r.With(a.botGuard).Get("/chat/sessions/{id}/stream", a.handleChatStream)
		r.With(a.botGuard).Get("/tasks/{id}/room/stream", a.handleRoomStream)
		r.With(a.botGuard).Get("/projects/{id}/channel/stream", a.handleChannelStream)
		r.With(a.botGuard).Get("/projects/stream", a.handleProjectsStream)
		// Files: an upload can take longer than the request timeout, and a
		// browser reads the content without an Authorization header.
		r.With(a.authAny, a.botGuard, a.requireTeam, a.teamTask).Post("/tasks/{id}/attachments", a.handleUploadAttachment)
		r.With(a.authAny, a.botGuard, a.requireTeam, a.inTeam(store.KindAttachment)).Get("/attachments/{id}/content", a.handleAttachmentContent)
		r.With(a.authAny, a.botGuard, a.requireTeam, a.inTeam(store.KindProject)).Post("/projects/{id}/channel/files", a.handleUploadChannelFile)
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
			r.Post("/auth/google", a.handleGoogleSignIn)
			r.Get("/auth/google/config", a.handleGoogleConfig)
			// Public: the code is the secret of the link.
			r.Get("/join/{code}", a.handleGetJoinLink)

			// A machine exchanges the code of a connect command for its token.
			r.Post("/daemon/connect", a.handleDaemonConnect)

			// Delivery of a turn (the bearer is the turn token, not a JWT).
			r.Post("/deliver", a.handleDeliver)

			// Authenticated routes
			r.Group(func(r chi.Router) {
				r.Use(a.requireAuth)
				// A turn of the bot of a project stays in its project.
				r.Use(a.botGuard)

				r.Get("/auth/me", a.handleMe)
				r.Post("/join/{code}", a.handleJoin)
				// The devices of the user that receive pushes.
				r.Put("/devices", a.handleRegisterDevice)
				r.Delete("/devices/{token}", a.handleRemoveDevice)

				r.Route("/teams", func(r chi.Router) {
					r.Get("/", a.handleListTeams)
					r.Post("/", a.handleCreateTeam)
					r.Route("/{id}", func(r chi.Router) {
						r.Use(a.pathTeam)
						r.Get("/", a.handleGetTeam)
						r.With(admin).Patch("/", a.handleUpdateTeam)
						r.With(owner).Delete("/", a.handleDeleteTeam)
						r.Get("/members", a.handleListMembers)
						r.With(admin).Patch("/members/{userId}", a.handleUpdateMember)
						// A member can remove itself; the handler checks the rest.
						r.Delete("/members/{userId}", a.handleRemoveMember)
						r.Post("/leave", a.handleLeaveTeam)
						r.With(admin).Get("/join-links", a.handleListJoinLinks)
						r.With(admin).Post("/join-links", a.handleCreateJoinLink)
						r.With(admin).Post("/join-links/{linkId}/disable", a.handleDisableJoinLink)
					})
				})

				// Agent-task timeline + control (chat side). The id is the
				// id of a job of the user, not of a task of a team.
				r.Get("/tasks/{id}/messages", a.handleTaskMessages)
				r.Post("/tasks/{id}/cancel", a.handleCancelTask)

				// Team-scoped routes: the request selects a team that the
				// user is a member of, and sees only its data.
				r.Group(func(r chi.Router) {
					r.Use(a.requireTeam)

					r.Get("/users", a.handleListUsers)

					r.Route("/projects", func(r chi.Router) {
						r.Get("/", a.handleListProjects)
						r.Post("/", a.handleCreateProject)
						r.Route("/{id}", func(r chi.Router) {
							r.Use(a.inTeam(store.KindProject))
							r.Get("/", a.handleGetProject)
							r.Patch("/", a.handleUpdateProject)
							r.Delete("/", a.handleDeleteProject)
							r.Get("/states", a.handleListProjectStates)
							r.Get("/workflows", a.handleListProjectWorkflows)
							r.Get("/repos", a.handleListProjectRepos)
							r.Get("/resources", a.handleListProjectResources)
							r.Post("/resources", a.handleCreateProjectResource)
							r.Patch("/resources/{resourceId}", a.handleUpdateProjectResource)
							r.Delete("/resources/{resourceId}", a.handleDeleteProjectResource)
							// The channel of the project and its bot.
							r.Get("/bot", a.handleGetProjectBot)
							r.Get("/bot/output", a.handleGetBotOutput)
							r.Post("/bot/stop", a.handleStopBot)
							r.Get("/bot/charter", a.handleGetBotCharter)
							r.Patch("/bot/charter", a.handleUpdateBotCharter)
							r.Get("/bot/memory", a.handleGetBotMemory)
							r.Post("/bot/memory/facts", a.handleAddBotMemoryFact)
							r.Delete("/bot/memory/facts/{mid}", a.handleForgetBotMemoryFact)
							r.Get("/bot/memory/topics/{slug}", a.handleGetBotMemoryTopic)
							r.Put("/bot/memory/topics/{slug}", a.handleUpsertBotMemoryTopic)
							r.Delete("/bot/memory/topics/{slug}", a.handleDeleteBotMemoryTopic)
							r.Get("/bot/waits", a.handleListProjectWaits)
							r.Post("/bot/waits", a.handleCreateProjectWait)
							r.Delete("/bot/waits/{wid}", a.handleCancelProjectWait)
							r.Get("/bot/settings", a.handleGetBotSettings)
							r.Patch("/bot/settings", a.handleUpdateBotSettings)
							r.Get("/bot/work", a.handleListBotWork)
							r.Post("/bot/work/forget", a.handleForgetBotWork)
							r.Get("/bot/chats", a.handleListBotChats)
							r.Post("/bot/chats", a.handleCreateBotChat)
							r.Post("/bot/chats/{chatId}/close", a.handleCloseBotChat)
							r.Post("/bot/chats/{chatId}/open", a.handleOpenBotChat)
							r.Post("/bot/new-chat", a.handleNewBotChat)
							r.Get("/bot/muted-threads", a.handleListMutedThreads)
							r.Post("/bot/muted-threads", a.handleMuteThread)
							r.Delete("/bot/muted-threads/{mid}", a.handleDeleteMutedThread)
							r.Get("/bot/look-around", a.handleGetLookAround)
							r.Patch("/bot/look-around", a.handleUpdateLookAround)
							r.Post("/bot/look-around/run", a.handleRunLookAround)
							r.Get("/bot/suggestions", a.handleListBotSuggestions)
							r.Post("/bot/suggestions", a.handleAddBotSuggestion)
							r.Post("/bot/suggestions/{sid}/accept", a.handleAcceptBotSuggestion)
							r.Post("/bot/suggestions/{sid}/dismiss", a.handleDismissBotSuggestion)
							r.Post("/bot/suggestions/{sid}/snooze", a.handleSnoozeBotSuggestion)
							r.Get("/channel", a.handleGetChannel)
							r.Post("/channel/routes", a.handleChannelRoute)
							r.Post("/channel/answer", a.handleAnswerBotAsk)
							r.Post("/channel/messages", a.handlePostChannelMessage)
							r.Post("/channel/messages/{clientId}", a.handlePostChannelMessage)
							r.Get("/channel/messages/{clientId}", a.handleChannelReceipt)
							r.With(admin).Post("/channel/proposals/{seq}/apply", a.handleApplyProposal)
							r.With(admin).Post("/channel/proposals/{seq}/dismiss", a.handleDismissProposal)
							// The settings of a project.
							r.Group(func(r chi.Router) {
								r.Use(admin)
								r.Post("/states", a.handleCreateState)
								r.Post("/workflows/install-templates", a.handleInstallTemplates)
								r.Post("/table/install", a.handleInstallTable)
								r.Post("/workflows/{wid}", a.handleSetProjectWorkflow)
								r.Delete("/workflows/{wid}", a.handleRemoveProjectWorkflow)
								r.Post("/repos", a.handleSetProjectRepo)
							})
						})
					})

					r.With(a.inTeam(store.KindAttachment)).Delete("/attachments/{id}", a.handleDeleteAttachment)
					r.With(a.inTeam(store.KindPullRequest)).Delete("/pull-requests/{id}", a.handleDeletePullRequest)
					r.Get("/github", a.handleGitHub)
					r.Get("/skills", a.handleListSkills)
					r.Post("/skills", a.handleCreateSkill)
					r.Get("/skills/{id}", a.handleGetSkill)
					r.Patch("/skills/{id}", a.handleUpdateSkill)
					r.Delete("/skills/{id}", a.handleDeleteSkill)
					r.Get("/states", a.handleListStates)
					r.With(a.inTeam(store.KindState), admin).Patch("/states/{id}", a.handleUpdateState)
					r.With(a.inTeam(store.KindState), admin).Delete("/states/{id}", a.handleDeleteState)

					r.Route("/workflows", func(r chi.Router) {
						r.Get("/", a.handleListWorkflows)
						r.With(admin).Post("/", a.handleSaveWorkflow)
						r.Post("/validate", a.handleValidateWorkflow)
						r.Get("/{id}", a.handleGetWorkflow)
						r.With(admin).Post("/{id}", a.handleSaveWorkflow)
						r.With(admin).Delete("/{id}", a.handleDeleteWorkflow)
					})

					r.Route("/tasks", func(r chi.Router) {
						r.Get("/", a.handleListTasks)
						r.Post("/", a.handleCreateTask)
						r.Group(func(r chi.Router) {
							r.Use(a.teamTask)
							r.Get("/{id}", a.handleGetTask)
							r.Patch("/{id}", a.handleUpdateTask)
							r.Delete("/{id}", a.handleDeleteTask)
							// Room of a task.
							r.Get("/{id}/attachments", a.handleListAttachments)
							r.Get("/{id}/pull-requests", a.handleListPullRequests)
							r.Post("/{id}/pull-requests", a.handleLinkPullRequest)
							r.Get("/{id}/room", a.handleGetRoom)
							r.Get("/{id}/room/events", a.handleListRoomEvents)
							r.Post("/{id}/room/messages", a.handlePostRoomMessage)
							r.Post("/{id}/room/messages/{clientId}", a.handlePostRoomMessage)
							r.Get("/{id}/room/messages/{clientId}", a.handleRoomReceipt)
							r.Post("/{id}/room/answer", a.handleAnswerOwnerAsk)
							r.Post("/{id}/room/resolve", a.handleResolveRoom)
							r.Post("/{id}/room/steer", a.handleSteerRoom)
							r.Post("/{id}/room/reply-worker", a.handleReplyWorker)
							// Wakeups of the owner of the task.
							r.Get("/{id}/wakeups", a.handleListWakeups)
							r.Post("/{id}/wakeups", a.handleCreateWakeup)
							r.Delete("/{id}/wakeups/{wid}", a.handleCancelWakeup)
							// Event waits and watch-pr loops on the task.
							r.Get("/{id}/waits", a.handleListTaskWaits)
							r.Delete("/{id}/waits/{wid}", a.handleCancelTaskWait)
							r.Post("/{id}/watch-pr", a.handleWatchPR)
							// Whether the user follows the task in the inbox.
							r.Get("/{id}/subscription", a.handleGetSubscription)
							r.Put("/{id}/subscription", a.handleSetSubscription)
						})
					})

					// The inbox of the user in the team.
					r.Route("/notifications", func(r chi.Router) {
						r.Get("/", a.handleListNotifications)
						r.Get("/count", a.handleNotificationCount)
						r.Post("/read-all", a.handleReadAllNotifications)
						r.Post("/archive-read", a.handleArchiveReadNotifications)
						r.Post("/{nid}/read", a.handleReadNotification)
						r.Post("/{nid}/unread", a.handleUnreadNotification)
						r.Post("/{nid}/archive", a.handleArchiveNotification)
						r.Post("/{nid}/snooze", a.handleSnoozeNotification)
					})

					// Schedules of the projects of the team.
					r.Get("/bots", a.handleListTeamBots)
					r.Route("/mail", func(r chi.Router) {
						r.Get("/", a.handleListMail)
						r.Post("/", a.handleSendMail)
						r.Post("/{id}/reply", a.handleReplyMail)
					})

					r.Route("/schedules", func(r chi.Router) {
						r.Get("/", a.handleListSchedules)
						r.Post("/", a.handleCreateSchedule)
						r.Get("/preview", a.handlePreviewSchedule)
						r.Route("/{id}", func(r chi.Router) {
							r.Use(a.inTeam(store.KindSchedule))
							r.Get("/", a.handleGetSchedule)
							r.Patch("/", a.handleUpdateSchedule)
							r.Delete("/", a.handleDeleteSchedule)
							r.Post("/run", a.handleRunSchedule)
							r.Get("/runs", a.handleListScheduleRuns)
						})
					})

					r.Route("/labels", func(r chi.Router) {
						r.Get("/", a.handleListLabels)
						r.Post("/", a.handleCreateLabel)
						r.Delete("/{id}", a.handleDeleteLabel)
					})

					// Agents: an agent belongs to a user in one team.
					r.Route("/agents", func(r chi.Router) {
						r.Get("/", a.handleListAgents)
						r.Post("/", a.handleCreateAgent)
						r.Route("/{id}", func(r chi.Router) {
							r.Use(a.teamAgent)
							r.Get("/", a.handleGetAgent)
							r.Patch("/", a.handleUpdateAgent)
							r.Post("/archive", a.handleArchiveAgent)
							r.Post("/restore", a.handleRestoreAgent)
							r.Get("/env", a.handleGetAgentEnv)
							r.Put("/env", a.handleSetAgentEnv)
							r.Get("/jobs", a.handleListAgentJobs)
							r.Post("/cancel-jobs", a.handleCancelAgentJobs)
							r.Get("/usage", a.handleAgentUsage)
						})
					})

					// Lark / Feishu bindings
					r.Get("/integrations/lark/bindings", a.handleListLarkBindings)
					r.With(admin).Post("/integrations/lark/bindings", a.handleCreateLarkBinding)
					r.With(admin).Patch("/integrations/lark/bindings/{id}", a.handleUpdateLarkBinding)
					r.With(admin).Delete("/integrations/lark/bindings/{id}", a.handleDeleteLarkBinding)
				})

				// Settings
				r.Get("/settings", a.handleGetSettings)
				r.Patch("/settings", a.handleUpdateSettings)

				// Runtimes belong to their user, not to a team.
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
					r.Post("/{id}/messages/{clientId}", a.handleSendChatMessage)
					r.Get("/{id}/messages/{clientId}", a.handleChatReceipt)
					r.Get("/{id}/pending-task", a.handlePendingTask)
					r.Post("/{id}/read", a.handleMarkChatRead)
				})

				r.Patch("/machines/{daemonId}", a.handleRenameMachine)
				r.Delete("/machines/{daemonId}", a.handleDisconnectMachine)

				// Daemon protocol. The daemon sends the token of its machine,
				// or the JWT of a login.
				r.Route("/daemon", func(r chi.Router) {
					r.Post("/connect-codes", a.handleCreateConnectCode)
					r.Post("/register", a.handleDaemonRegister)
					r.Post("/runtimes", a.handleDaemonAddRuntimes)
					r.Post("/heartbeat", a.handleDaemonHeartbeat)
					r.Post("/runtimes/{rid}/tasks/claim", a.handleDaemonClaim)
					r.Post("/tasks/{tid}/start", a.handleDaemonStart)
					r.Post("/tasks/{tid}/session", a.handleDaemonSession)
					r.Post("/tasks/{tid}/messages", a.handleDaemonMessages)
					r.Get("/tasks/{tid}/status", a.handleDaemonStatus)
					r.Get("/tasks/{tid}/input", a.handleDaemonInputs)
					r.Post("/tasks/{tid}/input/ack", a.handleDaemonAckInputs)
					r.Post("/tasks/{tid}/usage", a.handleDaemonUsage)
					r.Post("/tasks/{tid}/complete", a.handleDaemonComplete)
					r.Post("/tasks/{tid}/fail", a.handleDaemonFail)
				})
			})
		})
	})

	return r
}
