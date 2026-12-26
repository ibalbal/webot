package api

import (
	"net/http"
	"sync"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/gorilla/websocket"
	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/push"
	"github.com/openilink/openilink-hub/internal/skill"
	"github.com/openilink/openilink-hub/internal/storage"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/web"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type Server struct {
	bindMu              sync.Mutex
	aiControlOnce       sync.Once
	aiControlService    *aicontrol.Service
	aiControlError      error
	aiRateMu            sync.Mutex
	aiRates             map[string]aiRate
	Store               store.Store
	WebAuthn            *webauthn.WebAuthn
	SessionStore        *auth.SessionStore
	BotManager          *bot.Manager
	Config              *config.Config
	ObjectStore         storage.Store // optional
	PushHub             *push.Hub
	Version             string
	AIHTTPClient        *http.Client // Optional trusted AI test transport; not user-configurable.
	AIArtifactDir       string       // Optional isolated artifact directory for tests/embedding.
	aiArtifactMu        sync.Mutex
	aiAttachmentOnce    sync.Once
	aiAttachmentSlots   chan struct{}
	sendLimitsOnce      sync.Once
	sendLimits          *botSendLimiter
	skillEngineOnce     sync.Once
	skillEngineInstance *skill.Engine
	// ExtraProtectedRoutes allows additional authenticated endpoints under /api/.
	ExtraProtectedRoutes func(protected *http.ServeMux)
}

func cors(next http.Handler, allowedOrigins ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Add("Vary", "Origin")
			allowed := false
			for _, configured := range allowedOrigins {
				if origin == configured && configured != "" && configured != "null" {
					allowed = true
					break
				}
			}
			if !allowed {
				jsonError(w, "origin is not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Trace-Id, Idempotency-Key")
			w.Header().Set("Access-Control-Expose-Headers", "Location, Retry-After, Idempotency-Replayed")
		}
		if r.Method == "OPTIONS" {
			w.WriteHeader(204)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// --- Public auth ---
	mux.HandleFunc("POST /api/auth/register", s.handlePasswordRegister)
	mux.HandleFunc("POST /api/auth/login", s.handlePasswordLogin)
	mux.HandleFunc("POST /api/auth/passkey/register/begin", s.handleRegisterBegin)
	mux.HandleFunc("POST /api/auth/passkey/register/finish", s.handleRegisterFinish)
	mux.HandleFunc("POST /api/auth/passkey/login/begin", s.handleLoginBegin)
	mux.HandleFunc("POST /api/auth/passkey/login/finish", s.handleLoginFinish)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)

	// --- iLink scan login: scan QR to register + login + bind bot ---
	mux.HandleFunc("POST /api/auth/scan/start", s.handleScanLoginStart)
	mux.HandleFunc("GET /api/auth/scan/status/{sessionID}", s.handleScanLoginStatus)

	// --- Public info ---
	mux.HandleFunc("GET /api/info", s.handleInfo)

	// --- Media proxy (serves storage / CDN files through server, session cookie auth) ---
	mux.Handle("GET /api/v1/media/", auth.Middleware(s.Store)(http.HandlerFunc(s.handleMediaProxy)))
	mux.Handle("GET /api/v1/channels/media", auth.Middleware(s.Store)(http.HandlerFunc(s.handleChannelMedia)))

	// --- Protected routes ---
	protected := http.NewServeMux()
	s.registerAIControlRoutes(mux, protected)
	s.registerHTTPSendRoutes(mux, protected)
	s.registerSkillRoutes(protected)
	s.registerWebhookRoutes(protected)
	s.registerScheduleRoutes(protected)
	s.registerRuleRoutes(protected)
	s.registerWorkflowRoutes(mux, protected)
	s.registerRouterRoutes(protected)

	// Push WebSocket (browser real-time events)
	protected.HandleFunc("GET /api/ws", s.handlePushWebSocket)

	// Profile
	protected.HandleFunc("GET /api/me", s.handleMe)
	protected.HandleFunc("PUT /api/me/profile", s.handleUpdateProfile)
	protected.HandleFunc("PUT /api/me/username", s.handleUpdateUsername)
	protected.HandleFunc("PUT /api/me/password", s.handleChangePassword)

	// Passkey binding (authenticated)
	protected.HandleFunc("GET /api/me/passkeys", s.handleListPasskeys)
	protected.HandleFunc("POST /api/me/passkeys/register/begin", s.handlePasskeyBindBegin)
	protected.HandleFunc("POST /api/me/passkeys/register/finish", s.handlePasskeyBindFinish)
	protected.HandleFunc("DELETE /api/me/passkeys/{id}", s.handleDeletePasskey)
	protected.HandleFunc("PATCH /api/me/passkeys/{id}", s.handleRenamePasskey)

	// Bots
	protected.HandleFunc("GET /api/bots", s.handleListBots)
	protected.HandleFunc("POST /api/bots/bind/start", s.handleBindStart)
	protected.HandleFunc("GET /api/bots/bind/status/{sessionID}", s.handleBindStatus)
	protected.HandleFunc("POST /api/bots/{id}/reconnect", s.handleReconnect)
	protected.HandleFunc("DELETE /api/bots/{id}", s.handleDeleteBot)
	protected.HandleFunc("PUT /api/bots/{id}", s.handleUpdateBot)
	protected.HandleFunc("PUT /api/bots/{id}/ai", s.handleSetBotAI)
	protected.HandleFunc("PUT /api/bots/{id}/ai_model", s.handleSetBotAIModel)
	protected.HandleFunc("PUT /api/bots/{id}/ai-control", s.handleSetBotAIControl)
	protected.HandleFunc("POST /api/bots/{id}/send", s.handleBotSend)
	protected.HandleFunc("GET /api/bots/{id}/contacts", s.handleBotContacts)
	protected.HandleFunc("GET /api/bots/{id}/send-jobs", s.handleListSendJobs)
	protected.HandleFunc("GET /api/bots/{id}/diagnostics", s.handleBotDiagnostics)
	protected.HandleFunc("GET /api/bots/stats", s.handleStats)

	// Messages (under bots)
	protected.HandleFunc("GET /api/bots/{id}/messages", s.handleListMessages)
	protected.HandleFunc("POST /api/bots/{id}/messages/{msgId}/retry_media", s.handleRetryMedia)

	// --- Admin: user management ---
	protected.HandleFunc("GET /api/admin/users", s.requireAdmin(s.handleListUsers))
	protected.HandleFunc("POST /api/admin/users", s.requireAdmin(s.handleCreateUser))
	protected.HandleFunc("PUT /api/admin/users/{id}/role", s.requireAdmin(s.handleUpdateUserRole))
	protected.HandleFunc("PUT /api/admin/users/{id}/status", s.requireAdmin(s.handleUpdateUserStatus))
	protected.HandleFunc("PUT /api/admin/users/{id}/password", s.requireAdmin(s.handleResetUserPassword))
	protected.HandleFunc("DELETE /api/admin/users/{id}", s.requireAdmin(s.handleDeleteUser))

	// --- Admin: dashboard ---
	protected.HandleFunc("GET /api/admin/stats", s.requireAdmin(s.handleAdminStats))

	// --- Config: AI & registration ---
	protected.HandleFunc("GET /api/config/ai/available_models", s.handleGetAvailableModels)
	protected.HandleFunc("GET /api/admin/config/ai", s.requireAdmin(s.handleGetAIConfig))
	protected.HandleFunc("PUT /api/admin/config/ai", s.requireAdmin(s.handleSetAIConfig))
	protected.HandleFunc("POST /api/admin/config/ai/test", s.requireAdmin(s.handleTestAIConfig))
	protected.HandleFunc("DELETE /api/admin/config/ai", s.requireAdmin(s.handleDeleteAIConfig))
	protected.HandleFunc("GET /api/admin/config/registration", s.requireAdmin(s.handleGetRegistrationConfig))
	protected.HandleFunc("PUT /api/admin/config/registration", s.requireAdmin(s.handleSetRegistrationConfig))

	if s.ExtraProtectedRoutes != nil {
		s.ExtraProtectedRoutes(protected)
	}

	mux.Handle("/api/", auth.Middleware(s.Store)(protected))

	// Serve embedded frontend (production) or skip (dev mode uses vite)
	if handler := web.Handler(); handler != nil {
		mux.Handle("/", handler)
	}

	origin := ""
	if s.Config != nil {
		origin = s.Config.RPOrigin
	}
	return recovery(requestLogger(cors(limitRequestBody(mux), origin)))
}
