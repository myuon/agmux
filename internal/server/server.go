package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/gorilla/websocket"
	"github.com/myuon/agmux/internal/artifact"
	"github.com/myuon/agmux/internal/automation"
	"github.com/myuon/agmux/internal/browser"
	"github.com/myuon/agmux/internal/config"
	"github.com/myuon/agmux/internal/db"
	"github.com/myuon/agmux/internal/learning"
	"github.com/myuon/agmux/internal/mcp"
	"github.com/myuon/agmux/internal/otel"
	"github.com/myuon/agmux/internal/redact"
	"github.com/myuon/agmux/internal/search"
	"github.com/myuon/agmux/internal/secret"
	"github.com/myuon/agmux/internal/session"
)

type Server struct {
	searchIndexer    *search.Indexer
	learning         *learning.Reviewer
	sessions         session.SessionService
	hub              *Hub
	router           chi.Router
	cancelRequests   context.CancelFunc // cancels request base context; see ShutdownHTTP
	devMode          bool
	port             int
	logger           *slog.Logger
	escalations      *EscalationStore
	choice           choiceState
	suggest          suggestState
	idleCompact      idleCompactState
	// claudeBridgeAfterDelay overrides claudeBridgeAfterDelay (tests).
	claudeBridgeAfterDelay time.Duration
	permissions     *PermissionStore
	otelReceiver     *otel.Receiver
	sqlDB            *sql.DB
	automations      *automation.Store
	externalDetector *session.ExternalDetector
	version          string
	commit           string
	buildDate        string
	startTime        time.Time
	remoteBrowser    RemoteBrowser
	allowedHosts     map[string]bool
	artifacts        *artifact.Store
	secrets          *secret.Store
	secretBackends   secret.Registry
	claudeAuth       *claudeAuth

	// Notices for project coordinators, buffered until the coordinator is idle
	// (in memory only; see project_status.go). noticeSend overrides delivery in
	// tests.
	noticeMu   sync.Mutex
	notices    map[string][]string
	noticeSend func(id, text string) error

	// Images handed out by the stream responses (see stream_images.go).
	streamImages streamImageCache
}

func New(sessions session.SessionService, hub *Hub, devMode bool, logger *slog.Logger, sqlDB *sql.DB, port int) *Server {
	extDetector := session.NewExternalDetector(logger, 10*time.Second)

	s := &Server{
		sessions:         sessions,
		hub:              hub,
		devMode:          devMode,
		port:             port,
		logger:           logger.With("component", "server"),
		escalations:      NewEscalationStore(),
		permissions:      NewPermissionStore(),
		otelReceiver:     otel.NewReceiver(sqlDB, logger),
		sqlDB:            sqlDB,
		automations:      automation.NewStore(sqlDB),
		externalDetector: extDetector,
		startTime:        time.Now(),
	}
	s.initSearch()
	s.initLearning()
	s.initSuggestions()
	s.initIdleCompact()

	// Wire real-time stream updates via WebSocket
	sessions.SetOnNewLines(func(sessionID string, newLines []string, total int) {
		// ApplyLine has already run for these lines, so subagent-owned tasks
		// started in this batch are known.
		newLines = sessions.AnnotateSubagentOwnedTaskLines(sessionID, newLines)
		// newLines are the last lines of the stream, so they start at
		// total-len(newLines). Inline images become URLs, as in /stream.
		rawLines := s.rewriteStreamLines(sessionID, total-len(newLines), newLines)
		hub.BroadcastToSubscribers(sessionID, Message{
			Type: "stream_update",
			Data: map[string]interface{}{
				"sessionId": sessionID,
				"lines":     rawLines,
				"total":     total,
			},
		})
	})

	// Wire real-time status change updates via WebSocket
	sessions.SetOnStatusChange(func(sessionID string, status session.Status, lastError string) {
		s.suggestStatusChange(sessionID, status)
		data := map[string]interface{}{
			"sessionId": sessionID,
			"status":    string(status),
			"unread":    s.sessions.IsUnread(sessionID),
		}
		if lastError != "" {
			data["lastError"] = lastError
		}
		hub.Broadcast(Message{
			Type: "status_change",
			Data: data,
		})
		// A coordinator that became idle receives the notices buffered while
		// it was busy (no-op unless something was buffered).
		if status == session.StatusIdle {
			go s.flushNotices(sessionID)
		}
	})

	// Session renames (manual or auto-title) refresh the session list.
	sessions.SetOnNameChange(func(sessionID, name string) {
		s.broadcastSessionUpdate()
	})

	// Wire real-time context usage updates via WebSocket
	sessions.SetOnContextUsage(func(sessionID string, contextTokens, contextWindow int64) {
		hub.Broadcast(Message{
			Type: "context_usage",
			Data: map[string]interface{}{
				"sessionId":     sessionID,
				"contextTokens": contextTokens,
				"contextWindow": contextWindow,
			},
		})
	})

	if dir, err := artifact.DefaultDir(); err != nil {
		s.logger.Error("artifacts disabled", "error", err)
	} else {
		s.artifacts = artifact.NewStore(sqlDB, dir)
	}

	s.secrets = secret.NewStore(sqlDB)
	if reg, err := secret.DefaultRegistry(); err != nil {
		s.logger.Error("secret backends disabled", "error", err)
	} else {
		s.secretBackends = reg
	}

	s.setupRoutes()
	return s
}

// ExternalDetector returns the server's external process detector.
func (s *Server) ExternalDetector() *session.ExternalDetector {
	return s.externalDetector
}

func (s *Server) setupRoutes() {
	r := chi.NewRouter()
	r.Use(slogRequestLogger(s.logger))
	r.Use(middleware.Recoverer)
	r.Use(s.requestGuard)
	r.Use(middleware.Compress(5))

	if s.devMode {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   []string{"http://localhost:5173"},
			AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Content-Type", clientHeader},
			AllowCredentials: true,
		}))
	}

	if s.hub != nil {
		s.hub.upgrader.CheckOrigin = s.checkWSOrigin
	}
	r.Get("/ws", s.hub.HandleWS)

	// MCP HTTP transport endpoint
	r.Post("/mcp/{sessionID}", s.handleMCP)

	// Sandboxed raw HTML artifacts
	s.mountArtifactRaw(r)

	// OTLP receiver endpoints
	r.Post("/v1/metrics", s.otelReceiver.HandleMetrics)
	r.Post("/v1/logs", s.otelReceiver.HandleLogs)

	r.Route("/api", func(r chi.Router) {
		r.Get("/sessions", s.listSessions)
		r.Post("/sessions", s.createSession)
		r.Get("/sessions/{id}", s.getSession)
		r.Patch("/sessions/{id}", s.updateSession)
		r.Delete("/sessions/{id}", s.deleteSession)
		r.Post("/sessions/{id}/stop", s.stopSession)
		r.Post("/sessions/{id}/archive", s.archiveSession)
		r.Post("/sessions/{id}/read", s.markSessionRead)
		r.Post("/sessions/{id}/send", s.sendToSession)
		r.Post("/sessions/{id}/exec", s.execInSession)
		r.Put("/sessions/{id}/context", s.updateSessionContext)
		r.Put("/sessions/{id}/model", s.updateSessionModel)
		r.Get("/sessions/{id}/goals", s.getGoals)
		r.Post("/sessions/{id}/goals", s.createGoal)
		r.Post("/sessions/{id}/goals/complete", s.completeGoal)
		r.Post("/sessions/{id}/duplicate", s.duplicateSession)
		r.Post("/sessions/{id}/fork", s.forkSession)
		r.Post("/sessions/{id}/reconnect", s.reconnectSession)
		r.Post("/sessions/{id}/restart", s.restartSession)
		r.Post("/sessions/{id}/clear", s.clearSession)
		r.Get("/sessions/{id}/stream", s.getSessionStream)
		r.Get("/sessions/{id}/stream/subagent", s.getSubagentStream)
		r.Get("/sessions/{id}/stream/image/{key}", s.getStreamImage)
		r.Get("/sessions/{id}/diff", s.getSessionDiff)
		r.Get("/sessions/{id}/claude-md", s.getClaudeMD)
		r.Get("/sessions/{id}/settings-json", s.getSettingsJSON)
		r.Get("/sessions/{id}/escalate", s.getPendingEscalation)
		r.Post("/sessions/{id}/escalate", s.createEscalation)
		r.Post("/sessions/{id}/escalate/respond", s.respondEscalation)
		r.Post("/sessions/{id}/escalate/secret", s.resolveSecretRequest)
		r.Get("/sessions/{id}/permission", s.getPendingPermission)
		r.Post("/sessions/{id}/permission", s.createPermission)
		r.Post("/sessions/{id}/permission/respond", s.respondPermission)
		r.Post("/sessions/{id}/tasks/{taskId}/dismiss", s.dismissTask)
		r.Get("/sessions/{id}/background-tasks", s.listBackgroundTasks)
		r.Delete("/sessions/{id}/background-tasks/{taskId}", s.dismissTask)
		r.Post("/sessions/{id}/notify", s.sendNotification)
		r.Post("/sessions/broadcast", s.broadcastToSessions)
		r.Post("/sessions/controller/restart", s.restartController)
		r.Get("/sessions/{id}/project-status", s.getSessionProjectStatus)
		r.Get("/projects", s.listProjects)
		r.Get("/projects/{path}", s.getProject)
		r.Put("/projects/{path}/coordinator", s.setProjectCoordinator)
		r.Get("/automations", s.listAutomations)
		r.Get("/automations/summary", s.listAutomationSummaries)
		r.Post("/automations", s.createAutomation)
		r.Get("/automations/{id}", s.getAutomation)
		r.Put("/automations/{id}", s.updateAutomation)
		r.Delete("/automations/{id}", s.deleteAutomation)
		r.Put("/automations/{id}/enabled", s.setAutomationEnabled)
		r.Get("/automations/{id}/runs", s.listAutomationRuns)
		r.Get("/automations/{id}/tasks", s.listAutomationTasks)
		r.Post("/automations/{id}/tasks", s.addAutomationTask)
		r.Put("/automations/{id}/tasks/{tid}", s.updateAutomationTask)
		r.Delete("/automations/{id}/tasks/{tid}", s.deleteAutomationTask)
		r.Post("/sessions/{id}/loop-tasks/add", s.loopTaskAdd)
		r.Post("/sessions/{id}/loop-tasks/next", s.loopTaskNext)
		r.Post("/sessions/{id}/loop-tasks/done", s.loopTaskDone)
		r.Get("/automations/{id}/reports", s.listAutomationReports)
		r.Get("/automations/{id}/timeline", s.getAutomationTimeline)
		r.Post("/sessions/{id}/loop-report", s.postLoopReport)
		r.Get("/projects/recent", s.getRecentProjects)
		r.Get("/claude/models", s.getClaudeModels)
		r.Get("/claude/version", s.getClaudeVersion)
		r.Get("/notifications", s.listNotifications)
		r.Get("/config", s.getConfig)
		r.Put("/config", s.updateConfig)
		r.Get("/prompt-templates", s.getPromptTemplates)
		r.Get("/codex/models", s.getCodexModels)
		r.Get("/codex/version", s.getCodexVersion)
		r.Get("/metrics", s.getMetrics)
		r.Get("/metrics/summary", s.getMetricsSummary)
		r.Get("/metrics/events", s.getMetricsEvents)
		r.Get("/version", s.getVersion)
		r.Get("/host-info", s.getHostInfo)
		r.Get("/experimental", s.listExperimental)
		r.Put("/experimental/{name}", s.setExperimental)
		r.Post("/claude-bridge/sessions/{id}/events", s.receiveClaudeBridgeEvent)
		r.Get("/claude-bridge/summary", s.claudeBridgeSummary)
		r.Get("/search", s.searchSessions)
		r.Get("/learning/proposals", s.listLearningProposals)
		r.Post("/learning/proposals/{pid}/accept", s.acceptLearningProposal)
		r.Post("/learning/proposals/{pid}/reject", s.rejectLearningProposal)
		r.Post("/sessions/{id}/learning/review", s.reviewSessionLearning)
		s.mountRemoteBrowser(r)
		s.mountArtifacts(r)
		s.mountSecrets(r)
		s.mountChoiceCards(r)
		r.Get("/suggestions/rules", s.listSuggestionRules)
		r.Get("/claude-auth/status", s.getClaudeAuthStatus)
		r.Post("/claude-auth/login/start", s.startClaudeLogin)
		r.Post("/claude-auth/login/code", s.submitClaudeLoginCode)
		r.Post("/claude-auth/login/cancel", s.cancelClaudeLogin)
		r.Post("/claude-auth/resume", s.resumeClaudeSession)
		r.Post("/claude-auth/dismiss", s.dismissClaudeSession)
		r.Post("/claude-auth/token/start", s.startClaudeToken)
		r.Post("/claude-auth/token/code", s.submitClaudeTokenCode)
		r.Post("/claude-auth/token/cancel", s.cancelClaudeToken)
		r.Delete("/claude-auth/token", s.deleteClaudeToken)

	})

	s.router = r
}

func (s *Server) MountFrontend(frontendFS fs.FS) {
	fileServer := http.FileServer(http.FS(frontendFS))
	s.router.(*chi.Mux).Handle("/*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Try to serve the file directly
		f, err := frontendFS.Open(r.URL.Path[1:]) // strip leading /
		if err != nil {
			// Fallback to index.html for SPA routing
			r.URL.Path = "/"
		} else {
			f.Close()
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	}))
}

func (s *Server) Handler() http.Handler {
	return s.router
}

func (s *Server) NewHTTPServer(addr string) *http.Server {
	// Requests derive their context from baseCtx so that ShutdownHTTP can
	// cancel long-poll handlers (escalation / permission waits). Without this,
	// http.Server.Shutdown waits for them until its deadline expires.
	baseCtx, cancel := context.WithCancel(context.Background())
	s.cancelRequests = cancel
	return &http.Server{
		Addr:    addr,
		Handler: s.router,
		BaseContext: func(net.Listener) context.Context {
			return baseCtx
		},
	}
}

// ShutdownHTTP stops httpSrv gracefully. In-flight request contexts are
// cancelled first so long-poll handlers return promptly. If connections are
// still open when timeout expires, they are closed forcibly and no error is
// returned: the daemon is stopping either way.
func (s *Server) ShutdownHTTP(httpSrv *http.Server, timeout time.Duration) error {
	if s.cancelRequests != nil {
		s.cancelRequests()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := httpSrv.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		slog.Warn("graceful HTTP shutdown timed out, closing remaining connections", "timeout", timeout)
		return httpSrv.Close()
	}
	return err
}

// API handlers

type createSessionRequest struct {
	Name                    string `json:"name"`
	ProjectPath             string `json:"projectPath"`
	Prompt                  string `json:"prompt,omitempty"`
	Worktree                bool   `json:"worktree,omitempty"`
	Provider                string `json:"provider,omitempty"`
	Model                   string `json:"model,omitempty"`
	AutoApprove             bool   `json:"autoApprove,omitempty"`
	SystemPrompt            string `json:"systemPrompt,omitempty"`
	ParentSessionID         string `json:"parentSessionId,omitempty"`
	RoleTemplate            string `json:"roleTemplate,omitempty"`
	Ephemeral               bool   `json:"ephemeral,omitempty"`
	EphemeralTimeoutSeconds *int   `json:"ephemeralTimeoutSeconds,omitempty"`
	// AutoName marks Name as a UI default: the session is auto-titled from its
	// first user message (#770).
	AutoName bool `json:"autoName,omitempty"`
	// CreatedBySessionID records the session that created this one (#805).
	CreatedBySessionID string `json:"createdBySessionId,omitempty"`
}

type sendImageData struct {
	Data      string `json:"data"`
	MediaType string `json:"mediaType"`
}

type sendRequest struct {
	Text   string          `json:"text"`
	Images []sendImageData `json:"images,omitempty"`
}

type execRequest struct {
	Command string `json:"command"`
}

type execResponse struct {
	ExitCode int `json:"exitCode"`
}

type updateContextRequest struct {
	CurrentTask string `json:"currentTask"`
	Goal        string `json:"goal"`
}

func (s *Server) getRecentProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.sessions.ListRecentProjects(10)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if projects == nil {
		projects = []session.RecentProject{}
	}
	writeJSON(w, http.StatusOK, projects)
}

// broadcastSessionUpdate fetches the current session list (including external sessions)
// and broadcasts it to all WebSocket clients as a "session_update" message.
func (s *Server) broadcastSessionUpdate() {
	sessions, err := s.sessions.List()
	if err != nil {
		s.logger.Error("broadcastSessionUpdate: failed to list sessions", "error", err)
		return
	}
	sessions = filterAutomationSessions(sessions)
	if s.externalDetector != nil {
		external := s.externalDetector.Sessions()
		sessions = append(sessions, external...)
	}
	s.hub.Broadcast(Message{
		Type: "session_update",
		Data: stripInitialPrompts(sessions),
	})
}

// filterAutomationSessions removes sessions created by automations from the
// default session list; they are reachable via the automation run history
// instead. Manual sessions may have automation_id stored as either NULL or ”
// (see #671 review), but both deserialize to an empty string, so a non-empty
// check covers both. Always returns a non-nil slice.
func filterAutomationSessions(sessions []session.Session) []session.Session {
	filtered := make([]session.Session, 0, len(sessions))
	for _, sess := range sessions {
		if sess.AutomationID == "" {
			filtered = append(filtered, sess)
		}
	}
	return filtered
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.sessions.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sessions = filterAutomationSessions(sessions)

	// Merge external (non-agmux) Claude sessions
	if s.externalDetector != nil {
		external := s.externalDetector.Sessions()
		sessions = append(sessions, external...)
	}

	if parent := r.URL.Query().Get("parent"); parent != "" {
		filtered := make([]session.Session, 0)
		for _, sess := range sessions {
			if sess.ParentSessionID == parent {
				filtered = append(filtered, sess)
			}
		}
		sessions = filtered
	}

	writeJSON(w, http.StatusOK, stripInitialPrompts(sessions))
}

// stripInitialPrompts blanks InitialPrompt (omitted from JSON via omitempty)
// on list responses; it dominates the payload size. The single-session
// endpoint keeps it.
func stripInitialPrompts(sessions []session.Session) []session.Session {
	out := make([]session.Session, len(sessions))
	copy(out, sessions)
	for i := range out {
		out[i].InitialPrompt = ""
	}
	return out
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	sess, err := s.sessions.Create(req.Name, req.ProjectPath, req.Prompt, req.Worktree, session.CreateOpts{Provider: session.ProviderName(req.Provider), Model: req.Model, FullAuto: req.AutoApprove, SystemPrompt: req.SystemPrompt, ParentSessionID: req.ParentSessionID, RoleTemplate: req.RoleTemplate, Ephemeral: req.Ephemeral, EphemeralTimeoutSeconds: req.EphemeralTimeoutSeconds, AutoName: req.AutoName, CreatedBySessionID: req.CreatedBySessionID})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(sess.ID, "session_create", "name: "+req.Name+", path: "+req.ProjectPath)
	s.broadcastSessionUpdate()
	writeJSON(w, http.StatusCreated, sess)
}

type sessionResponse struct {
	*session.Session
	GithubURL    string   `json:"githubUrl,omitempty"`
	Branch       string   `json:"branch,omitempty"`
	PullRequests []prInfo `json:"pullRequests,omitempty"`
}

type prInfo struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	State  string `json:"state"`
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	resp := sessionResponse{Session: sess, GithubURL: detectGithubURL(sess.ProjectPath)}
	resp.Branch = detectBranch(sess.ProjectPath)
	if resp.Branch != "" {
		resp.PullRequests = detectPullRequests(sess.ProjectPath, resp.Branch)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if sess.Type == session.TypeController {
		writeError(w, http.StatusForbidden, "controller session cannot be deleted")
		return
	}
	if err := s.sessions.Delete(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "session_delete", "")
	s.broadcastSessionUpdate()
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) duplicateSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	existing, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if existing.Type == session.TypeController {
		writeError(w, http.StatusForbidden, "controller session cannot be duplicated")
		return
	}
	sess, err := s.sessions.Duplicate(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(sess.ID, "session_duplicate", "duplicated from "+id)
	s.broadcastSessionUpdate()
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) forkSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	existing, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if existing.Type == session.TypeController {
		writeError(w, http.StatusForbidden, "controller session cannot be forked")
		return
	}

	// Parse request body for prompt (required) and preserveContext (default: true).
	preserveContext := true
	var prompt string
	if r.Body != nil {
		var body struct {
			PreserveContext *bool  `json:"preserveContext"`
			Prompt          string `json:"prompt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
		if body.PreserveContext != nil {
			preserveContext = *body.PreserveContext
		}
		prompt = body.Prompt
	}
	if strings.TrimSpace(prompt) == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
		return
	}

	sess, err := s.sessions.Fork(id, preserveContext, prompt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(sess.ID, "session_fork", "forked from "+id)
	s.broadcastSessionUpdate()
	writeJSON(w, http.StatusCreated, sess)
}

// markSessionRead records that the user opened the session screen (#859) and
// tells every client, so the unread lamp goes off on other devices too.
func (s *Server) markSessionRead(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.sessions.MarkRead(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.hub.Broadcast(Message{
		Type: "session_read",
		Data: map[string]interface{}{"sessionId": id, "unread": false},
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{"status": "ok", "unread": false})
}

func (s *Server) stopSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.sessions.Stop(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "session_stop", "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

func (s *Server) archiveSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.sessions.Archive(id); err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "session_archive", "")
	s.broadcastSessionUpdate()
	writeJSON(w, http.StatusOK, map[string]string{"status": "archived"})
}

func (s *Server) sendToSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req sendRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// Convert images if present
	var images []session.ImageData
	for _, img := range req.Images {
		images = append(images, session.ImageData{
			Data:      img.Data,
			MediaType: img.MediaType,
		})
	}
	s.noteHumanSend(r)
	if err := s.sessions.SendKeysWithImages(id, req.Text, images); err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		if errors.Is(err, session.ErrMessageTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.sessions.UpdateStatus(id, session.StatusWorking)
	s.recordSessionAction(id, "session_send_keys", req.Text)
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

// maxExecOutputBytes is the maximum number of bytes captured from stdout/stderr
// before the output is truncated when running a command via execInSession.
const maxExecOutputBytes = 65536

// truncateExecOutput truncates s to at most maxExecOutputBytes bytes, appending
// a truncation marker when the input was cut short.
func truncateExecOutput(s string) string {
	if len(s) <= maxExecOutputBytes {
		return s
	}
	return s[:maxExecOutputBytes] + "\n...(truncated)"
}

func (s *Server) execInSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req execRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if sess.ProjectPath == "" {
		writeError(w, http.StatusBadRequest, "session has no project path")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", "-c", req.Command)
	cmd.Dir = sess.ProjectPath

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()

	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	var msg strings.Builder
	msg.WriteString("<bash-input>")
	msg.WriteString(redact.Redact(req.Command))
	msg.WriteString("</bash-input>\n")
	msg.WriteString("<bash-stdout>")
	msg.WriteString(redact.Redact(truncateExecOutput(stdout.String())))
	msg.WriteString("</bash-stdout>")
	if stderrOut := truncateExecOutput(stderr.String()); stderrOut != "" {
		msg.WriteString("\n<bash-stderr>")
		msg.WriteString(redact.Redact(stderrOut))
		msg.WriteString("</bash-stderr>")
	}
	if exitCode != 0 {
		msg.WriteString("\n<bash-error>exit code: ")
		msg.WriteString(strconv.Itoa(exitCode))
		msg.WriteString("</bash-error>")
	}

	if err := s.sessions.SendKeysWithImages(id, msg.String(), nil); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.sessions.UpdateStatus(id, session.StatusWorking)
	s.recordSessionAction(id, "session_exec_command", redact.Redact(req.Command))
	writeJSON(w, http.StatusOK, execResponse{ExitCode: exitCode})
}

type broadcastRequest struct {
	Text       string   `json:"text"`
	SessionIDs []string `json:"sessionIds,omitempty"`
	Filter     string   `json:"filter,omitempty"` // "active" (default) | "all"
}

type broadcastResult struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
}

func (s *Server) broadcastToSessions(w http.ResponseWriter, r *http.Request) {
	var req broadcastRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}

	// Determine target sessions
	var targetIDs []string
	if len(req.SessionIDs) > 0 {
		targetIDs = req.SessionIDs
	} else {
		sessions, err := s.sessions.List()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		activeStatuses := map[session.Status]bool{
			session.StatusWorking:      true,
			session.StatusIdle:         true,
			session.StatusWaitingInput: true,
		}
		for _, sess := range sessions {
			// Skip external sessions
			if sess.Type == session.TypeExternal {
				continue
			}
			if req.Filter == "all" || activeStatuses[sess.Status] {
				targetIDs = append(targetIDs, sess.ID)
			}
		}
	}

	// Send to all targets in parallel
	results := make([]broadcastResult, len(targetIDs))
	var wg sync.WaitGroup
	for i, id := range targetIDs {
		wg.Add(1)
		go func(idx int, sessionID string) {
			defer wg.Done()
			if err := s.sessions.SendKeysWithImages(sessionID, req.Text, nil); err != nil {
				results[idx] = broadcastResult{SessionID: sessionID, Status: "error", Error: err.Error()}
				return
			}
			_ = s.sessions.UpdateStatus(sessionID, session.StatusWorking)
			s.recordSessionAction(sessionID, "session_send_keys", req.Text)
			results[idx] = broadcastResult{SessionID: sessionID, Status: "sent"}
		}(i, id)
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]interface{}{"results": results})
}

func (s *Server) updateSessionContext(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req updateContextRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.sessions.UpdateContext(id, req.CurrentTask, req.Goal); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type updateSessionRequest struct {
	Name *string `json:"name"`
}

// updateSession updates mutable session attributes. Currently only name.
func (s *Server) updateSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req updateSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == nil {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	name := strings.TrimSpace(*req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name must not be empty")
		return
	}
	if _, err := s.sessions.Get(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err := s.sessions.Rename(id, name); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "session_rename", "name: "+name)
	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

type updateModelRequest struct {
	Model string `json:"model"`
}

func (s *Server) updateSessionModel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req updateModelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Model == "" {
		writeError(w, http.StatusBadRequest, "model is required")
		return
	}
	if err := s.sessions.SwitchModel(id, req.Model); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "model_switch", req.Model)
	// While a turn is in progress the switch is only reserved (#715); return
	// the resulting model / pendingModel so the client can tell which happened.
	resp := map[string]string{"status": "ok"}
	if sess, err := s.sessions.Get(id); err == nil {
		resp["model"] = sess.Model
		resp["pendingModel"] = sess.PendingModel
	}
	writeJSON(w, http.StatusOK, resp)
}

type createGoalRequest struct {
	CurrentTask string `json:"currentTask"`
	Goal        string `json:"goal"`
	Subgoal     bool   `json:"subgoal"`
}

func (s *Server) getGoals(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"currentTask": sess.CurrentTask,
		"goal":        sess.Goal,
		"goals":       sess.Goals,
	})
}

func (s *Server) createGoal(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req createGoalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.sessions.CreateGoal(id, req.CurrentTask, req.Goal, req.Subgoal); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) completeGoal(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	var req struct {
		Report string `json:"report"`
	}
	// Body is optional; ignore decode errors (e.g. empty body)
	_ = json.NewDecoder(r.Body).Decode(&req)

	cgResult, err := s.sessions.CompleteGoal(id, req.Report)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	result := map[string]interface{}{"status": "ok"}
	if cgResult.ParentGoal != nil {
		result["parentGoal"] = cgResult.ParentGoal
	}
	if cgResult.ParentGoal == nil {
		s.maybeReviewLearning(id)
		s.suggestGoalCompleted(id, req.Report)
	}

	// Broadcast goal_completed notification via WebSocket
	if cgResult.CompletedGoal != nil && !cgResult.CompletedGoal.StartedAt.IsZero() {
		durationMs := time.Since(cgResult.CompletedGoal.StartedAt).Milliseconds()
		sess, _ := s.sessions.Get(id)
		sessionName := ""
		if sess != nil {
			sessionName = sess.Name
		}
		s.hub.Broadcast(Message{
			Type: "goal_completed",
			Data: map[string]interface{}{
				"sessionId":   id,
				"sessionName": sessionName,
				"currentTask": cgResult.CompletedGoal.CurrentTask,
				"goal":        cgResult.CompletedGoal.Goal,
				"durationMs":  durationMs,
			},
		})
	}

	// If auto-archived ephemeral session with parent, notify parent regardless of whether report is set
	if cgResult.AutoArchived && cgResult.ParentSessionID != "" {
		reportPart := req.Report
		if reportPart == "" {
			reportPart = "(report なし)"
		}
		notifyMsg := fmt.Sprintf("[ephemeral session %s completed] %s", cgResult.SessionName, reportPart)
		s.recordSessionAction(cgResult.ParentSessionID, "agent_notification", notifyMsg)
		if err := s.saveNotification(cgResult.ParentSessionID, "notification", notifyMsg); err != nil {
			slog.Error("failed to save completion notification", "error", err)
		}
		parentSess, _ := s.sessions.Get(cgResult.ParentSessionID)
		parentName := ""
		if parentSess != nil {
			parentName = parentSess.Name
		}
		s.hub.Broadcast(Message{
			Type: "agent_notification",
			Data: map[string]interface{}{
				"sessionId":   cgResult.ParentSessionID,
				"sessionName": parentName,
				"message":     notifyMsg,
			},
		})
	}

	writeJSON(w, http.StatusOK, result)
}

func (s *Server) getPendingEscalation(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	esc := s.escalations.GetBySession(sessionID)
	if esc == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"escalation": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"escalation": esc})
}

type createEscalationRequest struct {
	ID             string `json:"id"`
	Message        string `json:"message"`
	TimeoutSeconds *int   `json:"timeout_seconds,omitempty"`
	// LoginURL marks a browser-login request (request_browser_login).
	LoginURL string `json:"login_url,omitempty"`
	// SecretName marks a secret-registration request (request_secret).
	SecretName        string `json:"secret_name,omitempty"`
	SecretDescription string `json:"secret_description,omitempty"`
	// Handoff marks a browser-handoff request (request_browser_handoff). The
	// tab handed over is the session's agent tab, resolved here.
	Handoff bool `json:"handoff,omitempty"`
}

func (s *Server) createEscalation(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	var req createEscalationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Message == "" || req.ID == "" {
		writeError(w, http.StatusBadRequest, "id and message are required")
		return
	}
	if req.LoginURL != "" {
		if err := browser.ValidateLoginURL(req.LoginURL); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.SecretName != "" {
		if req.LoginURL != "" {
			writeError(w, http.StatusBadRequest, "login_url and secret_name are mutually exclusive")
			return
		}
		if err := secret.ValidateName(req.SecretName); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if req.Handoff && (req.LoginURL != "" || req.SecretName != "") {
		writeError(w, http.StatusBadRequest, "handoff cannot be combined with login_url or secret_name")
		return
	}

	// Get session name for notification
	sess, err := s.sessions.Get(sessionID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	var handoffTarget string
	if req.Handoff {
		handoffTarget, err = s.resolveHandoffTarget(r.Context(), sessionID)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
	}

	s.recordSessionAction(sessionID, "escalation", req.Message)
	if err := s.saveNotification(sessionID, "escalation", req.Message); err != nil {
		slog.Error("failed to save escalation notification", "error", err)
	}

	// Determine timeout duration
	timeoutSeconds := 300 // default 5 minutes
	if req.TimeoutSeconds != nil && *req.TimeoutSeconds > 0 {
		timeoutSeconds = *req.TimeoutSeconds
	}

	// Create escalation and get response channel
	var secretReq *SecretRequestInfo
	var ch chan string
	if req.SecretName != "" {
		secretReq = &SecretRequestInfo{Name: req.SecretName, Description: req.SecretDescription, ProjectPath: sess.ProjectPath}
		ch = s.escalations.CreateSecretRequest(req.ID, sessionID, req.Message, timeoutSeconds, *secretReq)
	} else if req.Handoff {
		ch = s.escalations.CreateHandoff(req.ID, sessionID, req.Message, timeoutSeconds, handoffTarget)
	} else {
		ch = s.escalations.CreateWithLoginURL(req.ID, sessionID, req.Message, timeoutSeconds, req.LoginURL)
	}

	// Update session status to waiting_input
	if err := s.sessions.UpdateStatus(sessionID, session.StatusWaitingInput); err != nil {
		slog.Error("failed to update session status to waiting_input", "error", err)
	}

	// Copy to the project's coordinator (projects feature only).
	s.noticeEscalation(sessionID, req.Message)

	// Broadcast WebSocket notification (after timeout is determined)
	s.hub.Broadcast(Message{
		Type: "escalation",
		Data: map[string]interface{}{
			"id":             req.ID,
			"sessionId":      sessionID,
			"sessionName":    sess.Name,
			"message":        req.Message,
			"timeoutSeconds": timeoutSeconds,
			"loginUrl":       req.LoginURL,
			"secretRequest":  secretReq,
			"handoff":        req.Handoff,
		},
	})
	timeout := time.Duration(timeoutSeconds) * time.Second

	// Block until user responds (with timeout)
	select {
	case response := <-ch:
		s.escalations.Cleanup(req.ID)
		if err := s.sessions.UpdateStatus(sessionID, session.StatusWorking); err != nil {
			slog.Error("failed to update session status to working after escalation response", "error", err)
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"status":    "responded",
			"response":  response,
			"timed_out": false,
		})
	case <-time.After(timeout):
		autoResponse := "ユーザーが未応答のため、あなたの判断で進めてください。判断が却下される可能性があるので、リバート可能な形（コミットを細かく打つなど）で作業を進めてください。"
		s.escalations.MarkTimedOut(req.ID, autoResponse)
		if err := s.sessions.UpdateStatus(sessionID, session.StatusWorking); err != nil {
			slog.Error("failed to update session status to working after escalation timeout", "error", err)
		}
		// Broadcast timeout notification
		s.hub.Broadcast(Message{
			Type: "escalation_timeout",
			Data: map[string]interface{}{
				"id":        req.ID,
				"sessionId": sessionID,
			},
		})
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"status":    "timed_out",
			"response":  autoResponse,
			"timed_out": true,
		})
	case <-r.Context().Done():
		s.escalations.Cleanup(req.ID)
		s.handleWaitCancelled(sessionID, req.ID, "escalation_cancelled")
		writeError(w, http.StatusGatewayTimeout, "request cancelled")
	}
}

type sendNotificationRequest struct {
	Message string `json:"message"`
}

func (s *Server) sendNotification(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	var req sendNotificationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Message == "" {
		writeError(w, http.StatusBadRequest, "message is required")
		return
	}

	sess, err := s.sessions.Get(sessionID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	s.recordSessionAction(sessionID, "agent_notification", req.Message)
	if err := s.saveNotification(sessionID, "notification", req.Message); err != nil {
		slog.Error("failed to save agent notification", "error", err)
	}

	// Broadcast WebSocket notification to all connected clients
	s.hub.Broadcast(Message{
		Type: "agent_notification",
		Data: map[string]interface{}{
			"sessionId":   sessionID,
			"sessionName": sess.Name,
			"message":     req.Message,
		},
	})

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type respondEscalationRequest struct {
	ID       string `json:"id"`
	Response string `json:"response"`
}

func (s *Server) respondEscalation(w http.ResponseWriter, r *http.Request) {
	var req respondEscalationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ID == "" || req.Response == "" {
		writeError(w, http.StatusBadRequest, "id and response are required")
		return
	}

	// A secret request is only resolved by storing the secret
	// (resolveSecretRequest) or by cancelling (optionally with a message the
	// user attaches, "secret_cancelled:<message>"). Other free text is refused
	// so the value is not typed into the generic answer field by mistake.
	if esc := s.escalations.Get(req.ID); esc != nil && esc.SecretRequest != nil && !isSecretCancelResponse(req.Response) {
		writeError(w, http.StatusBadRequest, "secret requests can only be cancelled here")
		return
	}

	if !s.escalations.Respond(req.ID, req.Response) {
		writeError(w, http.StatusNotFound, "escalation not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) getPendingPermission(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	perm := s.permissions.GetBySession(sessionID)
	if perm == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"permission": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"permission": perm})
}

type createPermissionRequest struct {
	ID             string          `json:"id"`
	ToolName       string          `json:"tool_name"`
	Input          json.RawMessage `json:"input"`
	ToolUseID      string          `json:"tool_use_id"`
	TimeoutSeconds *int            `json:"timeout_seconds,omitempty"`
}

func (s *Server) createPermission(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	var req createPermissionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ToolName == "" || req.ID == "" {
		writeError(w, http.StatusBadRequest, "id and tool_name are required")
		return
	}

	sess, err := s.sessions.Get(sessionID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	timeoutSeconds := 300
	if req.TimeoutSeconds != nil && *req.TimeoutSeconds > 0 {
		timeoutSeconds = *req.TimeoutSeconds
	}

	ch := s.permissions.Create(req.ID, sessionID, req.ToolName, req.Input, timeoutSeconds)

	// Update session status to waiting_input
	if err := s.sessions.UpdateStatus(sessionID, session.StatusWaitingInput); err != nil {
		slog.Error("failed to update session status to waiting_input", "error", err)
	}

	s.hub.Broadcast(Message{
		Type: "permission_prompt",
		Data: map[string]interface{}{
			"id":             req.ID,
			"sessionId":      sessionID,
			"sessionName":    sess.Name,
			"toolName":       req.ToolName,
			"input":          json.RawMessage(req.Input),
			"timeoutSeconds": timeoutSeconds,
		},
	})
	timeout := time.Duration(timeoutSeconds) * time.Second

	select {
	case response := <-ch:
		s.permissions.Cleanup(req.ID)
		if err := s.sessions.UpdateStatus(sessionID, session.StatusWorking); err != nil {
			slog.Error("failed to update session status to working after permission response", "error", err)
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"status":    "responded",
			"response":  response,
			"timed_out": false,
		})
	case <-time.After(timeout):
		autoResponse := "allow"
		s.permissions.MarkTimedOut(req.ID, autoResponse)
		if err := s.sessions.UpdateStatus(sessionID, session.StatusWorking); err != nil {
			slog.Error("failed to update session status to working after permission timeout", "error", err)
		}
		s.hub.Broadcast(Message{
			Type: "permission_timeout",
			Data: map[string]interface{}{
				"id":        req.ID,
				"sessionId": sessionID,
			},
		})
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"status":    "timed_out",
			"response":  autoResponse,
			"timed_out": true,
		})
	case <-r.Context().Done():
		s.permissions.Cleanup(req.ID)
		s.handleWaitCancelled(sessionID, req.ID, "permission_cancelled")
		writeError(w, http.StatusGatewayTimeout, "request cancelled")
	}
}

type respondPermissionRequest struct {
	ID       string `json:"id"`
	Response string `json:"response"`
}

func (s *Server) respondPermission(w http.ResponseWriter, r *http.Request) {
	var req respondPermissionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ID == "" || req.Response == "" {
		writeError(w, http.StatusBadRequest, "id and response are required")
		return
	}

	if !s.permissions.Respond(req.ID, req.Response) {
		writeError(w, http.StatusNotFound, "permission not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) reconnectSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.sessions.Reconnect(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "session_reconnect", "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "reconnected"})
}

func (s *Server) restartSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.sessions.Restart(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "session_restart", "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "restarted"})
}

func (s *Server) clearSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.sessions.Clear(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(id, "session_clear", "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "cleared"})
}

// readSubagentTranscript reads the Claude CLI's on-disk transcript of the
// subagent spawned by parentToolUseID. Returns nil when unavailable.
func (s *Server) readSubagentTranscript(id, parentToolUseID, agentID string) []string {
	sess, err := s.sessions.Get(id)
	if err != nil || sess == nil || sess.Provider != session.ProviderClaude || sess.CliSessionID == "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := session.ClaudeSubagentsDir(home, sess.ProjectPath, sess.CliSessionID)
	return session.ReadSubagentTranscriptLinesByAgent(dir, parentToolUseID, agentID)
}

// getSubagentStream returns the full (non-truncated) set of stream lines that
// belong to the subagent thread spawned by the given Agent/Task tool_use id,
// including nested subagents.
func (s *Server) getSubagentStream(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	parentToolUseID := r.URL.Query().Get("parentToolUseId")
	if parentToolUseID == "" {
		writeError(w, http.StatusBadRequest, "parentToolUseId is required")
		return
	}

	// limit=0 returns all lines (transient lines are already excluded).
	lines, _, err := s.sessions.GetStreamLines(id, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	indexes := session.FilterSubagentLineIndexes(lines, parentToolUseID)
	result := make([]json.RawMessage, 0, len(indexes))
	for _, i := range indexes {
		result = append(result, json.RawMessage(s.rewriteStreamLine(id, i, lines[i])))
	}
	if len(indexes) == 0 {
		// Background subagents do not emit their messages into the stream-json;
		// the Claude CLI writes them to a per-subagent transcript instead.
		// Transcript lines are not part of the session stream, so their images
		// have no stream index to refer to and stay inline.
		for _, line := range s.readSubagentTranscript(id, parentToolUseID, r.URL.Query().Get("agentId")) {
			result = append(result, json.RawMessage(line))
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"lines": result,
		"total": len(result),
	})
}

func (s *Server) getSessionStream(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	// Delta fetch: if "after" is specified, return only new lines since that index
	if q := r.URL.Query().Get("after"); q != "" {
		after, err := strconv.Atoi(q)
		if err != nil || after < 0 {
			writeError(w, http.StatusBadRequest, "invalid after parameter")
			return
		}
		lines, total, err := s.sessions.GetStreamLinesAfter(id, after)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		lines = s.sessions.AnnotateSubagentOwnedTaskLines(id, lines)
		// The lines run up to total, so the first one is at total-len(lines).
		result := s.rewriteStreamLines(id, total-len(lines), lines)
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"lines": result,
			"total": total,
		})
		return
	}

	// Legacy: return last N lines (for initial load / backward compatibility)
	limit := 200
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = n
		}
	}

	// Paging older history: "before" returns lines in [before-limit, before).
	if q := r.URL.Query().Get("before"); q != "" {
		before, err := strconv.Atoi(q)
		if err != nil || before < 0 {
			writeError(w, http.StatusBadRequest, "invalid before parameter")
			return
		}
		lines, start, total, err := s.sessions.GetStreamLinesBefore(id, before, limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		lines = s.sessions.AnnotateSubagentOwnedTaskLines(id, lines)
		result := s.rewriteStreamLines(id, start, lines)
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"lines": result,
			"total": total,
			"start": start,
		})
		return
	}

	lines, total, err := s.sessions.GetStreamLines(id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	lines = s.sessions.AnnotateSubagentOwnedTaskLines(id, lines)
	start := total - len(lines)
	if start < 0 {
		start = 0
	}

	result := s.rewriteStreamLines(id, start, lines)

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"lines": result,
		"total": total,
		"start": start,
	})
}

func (s *Server) saveNotification(sessionID, kind, message string) error {
	return SaveNotification(s.sqlDB, sessionID, kind, message)
}

// SaveNotification inserts a notification record into the database.
// Exported so that callers outside the server package (e.g. main) can record system notifications.
func SaveNotification(sqlDB *sql.DB, sessionID, kind, message string) error {
	_, err := sqlDB.Exec(
		`INSERT INTO notifications (session_id, kind, message) VALUES (?, ?, ?)`,
		sessionID, kind, message,
	)
	if err != nil {
		return fmt.Errorf("failed to save notification: %w", err)
	}
	return nil
}

type notificationRow struct {
	ID          int64  `json:"id"`
	SessionID   string `json:"sessionId"`
	SessionName string `json:"sessionName"`
	Kind        string `json:"kind"`
	Message     string `json:"message"`
	CreatedAt   string `json:"createdAt"`
}

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = n
		}
	}

	query := `
		SELECT n.id, n.session_id, COALESCE(s.name, ''), n.kind, n.message, n.created_at
		FROM notifications n
		LEFT JOIN sessions s ON n.session_id = s.id
	`
	args := []interface{}{}

	if since := r.URL.Query().Get("since"); since != "" {
		query += ` WHERE n.created_at >= ?`
		args = append(args, since)
	}

	query += ` ORDER BY n.created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.sqlDB.Query(query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	notifications := []notificationRow{}
	for rows.Next() {
		var n notificationRow
		if err := rows.Scan(&n.ID, &n.SessionID, &n.SessionName, &n.Kind, &n.Message, &n.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		notifications = append(notifications, n)
	}

	writeJSON(w, http.StatusOK, notifications)
}

type configTemplateJSON struct {
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	Model        string `json:"model,omitempty"`
	SystemPrompt string `json:"systemPrompt"`
}

type configJSON struct {
	Server          configServerJSON        `json:"server"`
	Daemon          configDaemonJSON        `json:"daemon"`
	Session         configSessionJSON       `json:"session"`
	Claude          configClaudeJSON        `json:"claude"`
	DevMode         bool                    `json:"devMode"`
	Prompts         *configPromptsJSON      `json:"prompts,omitempty"`
	Templates       []configTemplateJSON    `json:"templates"`
	PromptTemplates []config.PromptTemplate `json:"promptTemplates"`
	ConfigPath      string                  `json:"configPath,omitempty"`
}

type configPromptsJSON struct {
	SystemPrompt string `json:"systemPrompt"`
}

type configServerJSON struct {
	Port        int    `json:"port"`
	FrontendDir string `json:"frontendDir,omitempty"`
}
type configDaemonJSON struct {
	Interval                           string `json:"interval"`
	BackgroundTaskNotificationInterval string `json:"backgroundTaskNotificationInterval,omitempty"`
	BackgroundTaskNotificationEnabled  *bool  `json:"backgroundTaskNotificationEnabled,omitempty"`
}
type configSessionJSON struct {
	ClaudeCommand      string `json:"claudeCommand"`
	CursorCommand      string `json:"cursorCommand,omitempty"`
	DefaultRole        string `json:"defaultRole,omitempty"`
	DefaultModel       string `json:"defaultModel,omitempty"` // Deprecated: use ClaudeDefaultModel
	ClaudeDefaultModel string `json:"claudeDefaultModel,omitempty"`
	CodexDefaultModel  string `json:"codexDefaultModel,omitempty"`
	CursorDefaultModel string `json:"cursorDefaultModel,omitempty"`
}
type configClaudeJSON struct {
	PermissionMode string `json:"permissionMode"`
}

func configToJSON(cfg *config.Config) configJSON {
	templates := make([]configTemplateJSON, len(cfg.Templates))
	for i, t := range cfg.Templates {
		templates[i] = configTemplateJSON{
			Name:         t.Name,
			Provider:     t.Provider,
			Model:        t.Model,
			SystemPrompt: t.SystemPrompt,
		}
	}
	cfgPath, _ := config.ConfigPath()
	bgEnabled := cfg.Daemon.IsBackgroundTaskNotificationEnabled()
	return configJSON{
		Server: configServerJSON{Port: cfg.Server.Port, FrontendDir: cfg.Server.FrontendDir},
		Daemon: configDaemonJSON{
			Interval:                           cfg.Daemon.Interval,
			BackgroundTaskNotificationInterval: cfg.Daemon.BackgroundTaskNotificationInterval,
			BackgroundTaskNotificationEnabled:  &bgEnabled,
		},
		Session:         configSessionJSON{ClaudeCommand: cfg.Session.ClaudeCommand, CursorCommand: cfg.Session.CursorCommand, DefaultRole: cfg.Session.DefaultRole, DefaultModel: cfg.Session.DefaultModel, ClaudeDefaultModel: cfg.Session.ClaudeDefaultModel, CodexDefaultModel: cfg.Session.CodexDefaultModel, CursorDefaultModel: cfg.Session.CursorDefaultModel},
		Claude:          configClaudeJSON{PermissionMode: cfg.Claude.ClaudePermissionMode()},
		DevMode:         cfg.DevMode,
		Templates:       templates,
		PromptTemplates: cfg.PromptTemplates,
		ConfigPath:      cfgPath,
	}
}

func jsonToConfig(j configJSON) *config.Config {
	templates := make([]config.RoleTemplate, len(j.Templates))
	for i, t := range j.Templates {
		templates[i] = config.RoleTemplate{
			Name:         t.Name,
			Provider:     t.Provider,
			Model:        t.Model,
			SystemPrompt: t.SystemPrompt,
		}
	}
	return &config.Config{
		Server: config.ServerConfig{Port: j.Server.Port},
		Daemon: config.DaemonConfig{
			Interval:                           j.Daemon.Interval,
			BackgroundTaskNotificationInterval: j.Daemon.BackgroundTaskNotificationInterval,
			BackgroundTaskNotificationEnabled:  j.Daemon.BackgroundTaskNotificationEnabled,
		},
		Session:         config.SessionConfig{ClaudeCommand: j.Session.ClaudeCommand, CursorCommand: j.Session.CursorCommand, DefaultRole: j.Session.DefaultRole, DefaultModel: j.Session.DefaultModel, ClaudeDefaultModel: j.Session.ClaudeDefaultModel, CodexDefaultModel: j.Session.CodexDefaultModel, CursorDefaultModel: j.Session.CursorDefaultModel},
		Claude:          config.ClaudeConfig{PermissionMode: j.Claude.PermissionMode},
		DevMode:         j.DevMode,
		Templates:       templates,
		PromptTemplates: j.PromptTemplates,
	}
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	result := configToJSON(cfg)
	result.Prompts = &configPromptsJSON{
		SystemPrompt: s.sessions.SystemPrompt(),
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) updateConfig(w http.ResponseWriter, r *http.Request) {
	var req configJSON
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// Load current config to preserve fields not exposed in the UI (e.g. frontend_dir)
	current, err := config.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg := jsonToConfig(req)
	cfg.Server.FrontendDir = current.Server.FrontendDir
	// Not editable via the API: always carry over the on-disk values.
	cfg.Server.AllowedHosts = current.Server.AllowedHosts
	cfg.RemoteBrowser = current.RemoteBrowser
	cfg.Secret = current.Secret
	cfg.Experimental = current.Experimental
	cfg.Retention = current.Retention
	cfg.LearningInbox = current.LearningInbox
	cfg.IdleCompact = current.IdleCompact
	// Preserve background_task_notification_interval if the request omitted it
	// (older clients may not send the field).
	if cfg.Daemon.BackgroundTaskNotificationInterval == "" {
		cfg.Daemon.BackgroundTaskNotificationInterval = current.Daemon.BackgroundTaskNotificationInterval
	}
	if err := config.Save(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) getPromptTemplates(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	templates := configToJSON(cfg).PromptTemplates
	if templates == nil {
		templates = []config.PromptTemplate{}
	}
	writeJSON(w, http.StatusOK, templates)
}

func (s *Server) getCodexModels(w http.ResponseWriter, r *http.Request) {
	models, err := fetchCodexModels()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, models)
}

// codexModel represents a model returned by the Codex app-server model/list method.
type codexModel struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	IsDefault       bool   `json:"isDefault,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

// fetchCodexModels starts a codex app-server process in WebSocket mode and
// performs the JSON-RPC handshake to retrieve the model list.
// The stdio transport does not work reliably with codex-cli 0.111.0+, so we
// use the WebSocket transport instead.
func fetchCodexModels() ([]codexModel, error) {
	// Find a free port for the WebSocket server
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("find free port: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	listenAddr := fmt.Sprintf("ws://127.0.0.1:%d", port)
	cmd := exec.Command("codex", "app-server", "--listen", listenAddr)
	cmd.Stderr = nil
	cmd.Stdout = nil

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start codex app-server: %w", err)
	}

	// Ensure process is cleaned up
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()

	// Wait for the WebSocket server to be ready
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d", port)
	var conn *websocket.Conn
	for i := 0; i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		c, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err == nil {
			conn = c
			break
		}
	}
	if conn == nil {
		return nil, fmt.Errorf("could not connect to codex app-server WebSocket on port %d", port)
	}
	defer conn.Close()

	// Send initialize request
	initReq := map[string]interface{}{
		"method": "initialize",
		"id":     1,
		"params": map[string]interface{}{
			"clientInfo": map[string]interface{}{
				"name":    "agmux",
				"version": "0.1",
			},
		},
	}
	if err := conn.WriteJSON(initReq); err != nil {
		return nil, fmt.Errorf("send initialize: %w", err)
	}

	// Read initialize response
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err = conn.ReadMessage()
	if err != nil {
		return nil, fmt.Errorf("read initialize response: %w", err)
	}

	// Send initialized notification
	if err := conn.WriteJSON(map[string]interface{}{"method": "initialized"}); err != nil {
		return nil, fmt.Errorf("send initialized: %w", err)
	}

	// Send model/list request
	if err := conn.WriteJSON(map[string]interface{}{"method": "model/list", "id": 2, "params": map[string]interface{}{}}); err != nil {
		return nil, fmt.Errorf("send model/list: %w", err)
	}

	// Read responses until we get the model/list response (id: 2)
	for i := 0; i < 20; i++ {
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return nil, fmt.Errorf("read model/list response: %w", err)
		}
		var resp struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(msg, &resp) == nil && resp.ID == 2 && resp.Result != nil {
			// Parse the result which contains a data array
			var result struct {
				Data []struct {
					ID                     string `json:"id"`
					DisplayName            string `json:"displayName"`
					Description            string `json:"description"`
					IsDefault              bool   `json:"isDefault"`
					Hidden                 bool   `json:"hidden"`
					DefaultReasoningEffort string `json:"defaultReasoningEffort"`
				} `json:"data"`
			}
			if err := json.Unmarshal(resp.Result, &result); err != nil {
				return nil, fmt.Errorf("parse model/list result: %w", err)
			}
			var models []codexModel
			for _, m := range result.Data {
				if m.Hidden {
					continue
				}
				models = append(models, codexModel{
					ID:              m.ID,
					Name:            m.DisplayName,
					Description:     m.Description,
					IsDefault:       m.IsDefault,
					ReasoningEffort: m.DefaultReasoningEffort,
				})
			}
			if models == nil {
				models = []codexModel{}
			}
			return models, nil
		}
	}

	return nil, fmt.Errorf("no model/list response received from codex app-server")
}

func (s *Server) getMetrics(w http.ResponseWriter, r *http.Request) {
	store := otel.NewStore(s.sqlDB)
	name := r.URL.Query().Get("name")
	sessionID := r.URL.Query().Get("session_id")
	var since time.Time
	if sinceStr := r.URL.Query().Get("since"); sinceStr != "" {
		if t, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = t
		}
	}
	metrics, err := store.QueryMetrics(name, sessionID, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if metrics == nil {
		metrics = []otel.MetricRow{}
	}
	writeJSON(w, http.StatusOK, metrics)
}

func (s *Server) getMetricsSummary(w http.ResponseWriter, r *http.Request) {
	store := otel.NewStore(s.sqlDB)
	var since time.Time
	if sinceStr := r.URL.Query().Get("since"); sinceStr != "" {
		if t, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = t
		}
	}
	summary, err := store.GetSummary(since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) getMetricsEvents(w http.ResponseWriter, r *http.Request) {
	store := otel.NewStore(s.sqlDB)
	name := r.URL.Query().Get("name")
	sessionID := r.URL.Query().Get("session_id")
	var since time.Time
	if sinceStr := r.URL.Query().Get("since"); sinceStr != "" {
		if t, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = t
		}
	}
	events, err := store.QueryEvents(name, sessionID, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if events == nil {
		events = []otel.EventRow{}
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) restartController(w http.ResponseWriter, r *http.Request) {
	controllerDir, err := db.ControllerDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess, err := s.sessions.CreateController(controllerDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSessionAction(sess.ID, "controller_restart", "")
	writeJSON(w, http.StatusOK, sess)
}

// getClaudeModels returns a hardcoded list of available Claude models.
func (s *Server) getClaudeModels(w http.ResponseWriter, r *http.Request) {
	type modelInfo struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Default bool   `json:"default,omitempty"`
	}
	models := []modelInfo{
		{ID: "claude-sonnet-4-5", Name: "Claude Sonnet 4.5", Default: true},
		{ID: "claude-opus-4-6", Name: "Claude Opus 4.6"},
		{ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6"},
		{ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5"},
	}
	writeJSON(w, http.StatusOK, models)
}

// SetVersion stores the build-time version info so it can be served via /api/version.
func (s *Server) SetVersion(version, commit, buildDate string) {
	s.version = version
	s.commit = commit
	s.buildDate = buildDate
}

// getVersion returns the agmux build version info.
func (s *Server) getVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"version":   s.version,
		"commit":    s.commit,
		"buildDate": s.buildDate,
	})
}

// getClaudeVersion runs "claude --version" and returns the parsed version string.
func (s *Server) getClaudeVersion(w http.ResponseWriter, r *http.Request) {
	cmd := exec.Command("claude", "--version")
	out, err := cmd.Output()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get claude version: "+err.Error())
		return
	}
	version := strings.TrimSpace(string(out))
	writeJSON(w, http.StatusOK, map[string]string{"version": version})
}

// getCodexVersion runs "codex --version" and returns the parsed version string.
func (s *Server) getCodexVersion(w http.ResponseWriter, r *http.Request) {
	cmd := exec.Command("codex", "--version")
	out, err := cmd.Output()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get codex version: "+err.Error())
		return
	}
	version := strings.TrimSpace(string(out))
	writeJSON(w, http.StatusOK, map[string]string{"version": version})
}

// hostInfoResponse is the payload for GET /api/host-info.
type hostInfoResponse struct {
	Machine   hostMachineInfo    `json:"machine"`
	Providers []hostProviderInfo `json:"providers"`
	Skills    []string           `json:"skills"`
}

type hostMachineInfo struct {
	OS            string   `json:"os"`
	Arch          string   `json:"arch"`
	KernelVersion string   `json:"kernelVersion"`
	Hostname      string   `json:"hostname"`
	IPAddresses   []string `json:"ipAddresses"`
	PID           int      `json:"pid"`
	Uptime        string   `json:"uptime"`
	// MemoryBytes is the memory used by the agmux daemon (Go runtime) process,
	// taken from runtime.MemStats.Sys. It is NOT the host's total physical
	// memory; the frontend labels it as "Daemon memory" to avoid confusion.
	MemoryBytes uint64 `json:"memoryBytes"`
}

type hostProviderInfo struct {
	Name      string `json:"name"`
	Command   string `json:"command"`
	Available bool   `json:"available"`
}

// getHostInfo returns information about the host machine, registered providers
// and global skills. It is a one-shot snapshot (no live updates).
func (s *Server) getHostInfo(w http.ResponseWriter, r *http.Request) {
	resp := hostInfoResponse{
		Machine:   s.collectMachineInfo(),
		Providers: s.collectProviderInfo(),
		Skills:    collectGlobalSkills(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) collectMachineInfo() hostMachineInfo {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}

	// memStats reports memory used by this agmux daemon (Go runtime) process,
	// not the host's total physical memory.
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	return hostMachineInfo{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		KernelVersion: kernelVersion(),
		Hostname:      hostname,
		IPAddresses:   localIPAddresses(),
		PID:           os.Getpid(),
		Uptime:        time.Since(s.startTime).Round(time.Second).String(),
		// Daemon (Go runtime) memory usage, not host physical memory.
		MemoryBytes: memStats.Sys,
	}
}

// kernelVersion returns the OS kernel version via "uname -r".
func kernelVersion() string {
	out, err := exec.Command("uname", "-r").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// localIPAddresses returns the host's non-link-local unicast IPv4/IPv6
// addresses (including loopback) as strings.
func localIPAddresses() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return []string{}
	}
	result := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			continue
		}
		result = append(result, ip.String())
	}
	return result
}

func (s *Server) collectProviderInfo() []hostProviderInfo {
	cfg, err := config.Load()
	if err != nil {
		cfg = config.Default()
	}

	defaults := config.Default().Session
	resolve := func(configured, fallback string) string {
		if strings.TrimSpace(configured) != "" {
			return configured
		}
		return fallback
	}

	specs := []struct {
		name string
		cmd  string
	}{
		{"claude", resolve(cfg.Session.ClaudeCommand, defaults.ClaudeCommand)},
		{"codex", resolve(cfg.Session.CodexCommand, defaults.CodexCommand)},
		{"cursor", resolve(cfg.Session.CursorCommand, defaults.CursorCommand)},
	}

	providers := make([]hostProviderInfo, 0, len(specs))
	for _, spec := range specs {
		// The configured command may include flags (e.g.
		// "claude --dangerously-skip-permissions --model ..."), so resolve
		// availability using only the leading executable token.
		available := false
		if fields := strings.Fields(spec.cmd); len(fields) > 0 {
			_, lookErr := exec.LookPath(fields[0])
			available = lookErr == nil
		}
		providers = append(providers, hostProviderInfo{
			Name:      spec.name,
			Command:   spec.cmd,
			Available: available,
		})
	}
	return providers
}

// collectGlobalSkills lists global skills under ~/.claude/skills/ (directories
// that contain a SKILL.md file).
func collectGlobalSkills() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return []string{}
	}
	skillsDir := filepath.Join(home, ".claude", "skills")
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return []string{}
	}
	skills := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(skillsDir, entry.Name(), "SKILL.md")); statErr != nil {
			continue
		}
		skills = append(skills, entry.Name())
	}
	return skills
}

// helpers

// slogRequestLogger returns a chi middleware that logs HTTP requests via slog.
// largeResponseBytes is the response size (after compression) from which a
// request is logged at Info, to find what drives mobile data usage.
const largeResponseBytes = 100 << 10

// requestLogLevel: Debug normally (these lines were ~95% of agmux.log), Info
// for large responses, Warn for 5xx.
func requestLogLevel(status, bytes int) slog.Level {
	switch {
	case status >= 500:
		return slog.LevelWarn
	case bytes >= largeResponseBytes:
		return slog.LevelInfo
	default:
		return slog.LevelDebug
	}
}

func slogRequestLogger(logger *slog.Logger) func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			next.ServeHTTP(ww, r)
			logger.Log(r.Context(), requestLogLevel(ww.Status(), ww.BytesWritten()), "http request",
				"method", r.Method,
				"path", r.URL.Path,
				"query", r.URL.RawQuery,
				"status", ww.Status(),
				"bytes", ww.BytesWritten(),
				"duration", time.Since(start).String(),
				// Requests through the Cloudflare tunnel (phone etc.) carry Cf-Ray.
				"tunnel", r.Header.Get("Cf-Ray") != "",
			)
		})
	}
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func detectGithubURL(projectPath string) string {
	cmd := exec.Command("git", "remote", "get-url", "origin")
	cmd.Dir = projectPath
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	remote := strings.TrimSpace(string(out))

	// SSH format: git@github.com:user/repo.git
	if strings.HasPrefix(remote, "git@github.com:") {
		path := strings.TrimPrefix(remote, "git@github.com:")
		path = strings.TrimSuffix(path, ".git")
		return "https://github.com/" + path
	}
	// HTTPS format: https://github.com/user/repo.git
	if strings.Contains(remote, "github.com") && strings.HasPrefix(remote, "https://") {
		return strings.TrimSuffix(remote, ".git")
	}
	// SSH format: ssh://git@github.com/user/repo.git
	if strings.HasPrefix(remote, "ssh://") && strings.Contains(remote, "github.com") {
		path := remote
		path = strings.TrimPrefix(path, "ssh://git@github.com/")
		path = strings.TrimPrefix(path, "ssh://github.com/")
		path = strings.TrimSuffix(path, ".git")
		return "https://github.com/" + path
	}
	return ""
}

func detectBranch(projectPath string) string {
	cmd := exec.Command("git", "branch", "--show-current")
	cmd.Dir = projectPath
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func detectPullRequests(projectPath, branch string) []prInfo {
	cmd := exec.Command("gh", "pr", "list", "--state", "all", "--head", branch, "--json", "number,title,url,state", "--limit", "10")
	cmd.Dir = projectPath
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var prs []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		URL    string `json:"url"`
		State  string `json:"state"`
	}
	if err := json.Unmarshal(out, &prs); err != nil {
		return nil
	}
	result := make([]prInfo, len(prs))
	for i, pr := range prs {
		result[i] = prInfo{Number: pr.Number, Title: pr.Title, URL: pr.URL, State: pr.State}
	}
	return result
}

type diffFileEntry struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Diff   string `json:"diff"`
}

func (s *Server) getSessionDiff(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	// ?summary=1 returns only the changed file list (path + status, empty
	// diff). It runs just `git status` and is what the session header badge
	// polls; the full diff is fetched only while the diff view is open.
	summary := r.URL.Query().Get("summary") == "1"
	var files []diffFileEntry
	if summary {
		files, err = getWorkingTreeStatus(sess.ProjectPath)
	} else {
		files, err = getWorkingTreeDiff(sess.ProjectPath)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	body, err := json.Marshal(map[string]interface{}{"files": files})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	body = append(body, '\n')
	// The diff can be several MB; an unchanged one is answered with 304.
	w.Header().Set("Content-Type", "application/json")
	writeCachedBody(w, r, weakETag(body), body)
}

// parseAtReferences extracts file paths from @filename references in CLAUDE.md content.
// It looks for lines starting with @ followed by a filename (e.g., "@RTK.md").
func parseAtReferences(content string, baseDir string) []string {
	var refs []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "@") && len(line) > 1 {
			ref := strings.TrimPrefix(line, "@")
			// Remove any trailing whitespace or comments
			ref = strings.Fields(ref)[0]
			refPath := filepath.Join(baseDir, ref)
			if _, err := os.Stat(refPath); err == nil {
				refs = append(refs, refPath)
			}
		}
	}
	return refs
}

type claudeMDFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (s *Server) getClaudeMD(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	var files []claudeMDFile

	homeDir, _ := os.UserHomeDir()

	// Candidate paths for CLAUDE.md files (project-local)
	type candidateEntry struct {
		path        string
		displayPath string // if empty, compute relative path from project root
	}

	candidates := []candidateEntry{
		{path: filepath.Join(sess.ProjectPath, "CLAUDE.md")},
		{path: filepath.Join(sess.ProjectPath, ".claude", "CLAUDE.md")},
	}

	// Add global ~/.claude/CLAUDE.md
	if homeDir != "" {
		globalPath := filepath.Join(homeDir, ".claude", "CLAUDE.md")
		candidates = append(candidates, candidateEntry{
			path:        globalPath,
			displayPath: "~/.claude/CLAUDE.md",
		})
	}

	seen := map[string]bool{}

	for _, candidate := range candidates {
		if seen[candidate.path] {
			continue
		}
		content, err := os.ReadFile(candidate.path)
		if err != nil {
			continue
		}
		seen[candidate.path] = true

		// Compute display path
		displayPath := candidate.displayPath
		if displayPath == "" {
			displayPath, _ = filepath.Rel(sess.ProjectPath, candidate.path)
		}
		files = append(files, claudeMDFile{Path: displayPath, Content: string(content)})

		// Parse @references and include referenced files
		refs := parseAtReferences(string(content), filepath.Dir(candidate.path))
		for _, ref := range refs {
			if seen[ref] {
				continue
			}
			seen[ref] = true
			refContent, err := os.ReadFile(ref)
			if err != nil {
				continue
			}
			// For refs from global CLAUDE.md, use ~/... display path
			var refDisplayPath string
			if candidate.displayPath != "" && homeDir != "" && strings.HasPrefix(ref, homeDir+string(filepath.Separator)) {
				if rel, err := filepath.Rel(homeDir, ref); err == nil {
					refDisplayPath = "~/" + rel
				}
			}
			if refDisplayPath == "" {
				refDisplayPath, _ = filepath.Rel(sess.ProjectPath, ref)
			}
			files = append(files, claudeMDFile{Path: refDisplayPath, Content: string(refContent)})
		}
	}

	if len(files) == 0 {
		writeError(w, http.StatusNotFound, "CLAUDE.md not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{"files": files})
}

func (s *Server) getSettingsJSON(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.sessions.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	type settingsFile struct {
		Name    string `json:"name"`
		Content string `json:"content,omitempty"`
	}

	files := []settingsFile{}
	for _, name := range []string{"settings.json", "settings.local.json"} {
		p := filepath.Join(sess.ProjectPath, ".claude", name)
		content, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var parsed json.RawMessage
		if err := json.Unmarshal(content, &parsed); err != nil {
			continue
		}
		files = append(files, settingsFile{Name: name, Content: string(content)})
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"files": files,
	})
}

// gitStatusPorcelain returns the trimmed `git status --porcelain` output.
// A project directory that is not inside a git repository has no working-tree
// changes, so it yields "" rather than an error.
func gitStatusPorcelain(projectPath string) (string, error) {
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = projectPath
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && strings.Contains(string(exitErr.Stderr), "not a git repository") {
			return "", nil
		}
		return "", err
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// parseStatusLine splits a `git status --porcelain` line into the raw XY
// status code and the (post-rename) path. ok is false for malformed lines.
func parseStatusLine(line string) (statusCode, filePath string, ok bool) {
	if len(line) < 4 {
		return "", "", false
	}
	// git status --porcelain format: XY filename (XY is 2 chars, then 1 space)
	statusCode = strings.TrimSpace(line[:2])
	filePath = line[3:]
	// Handle renamed files: "R  old -> new"
	if idx := strings.Index(filePath, " -> "); idx >= 0 {
		filePath = filePath[idx+4:]
	}
	return statusCode, filePath, true
}

// getWorkingTreeStatus returns the changed files with their status but no
// diff text. It is much cheaper than getWorkingTreeDiff.
func getWorkingTreeStatus(projectPath string) ([]diffFileEntry, error) {
	statusOutput, err := gitStatusPorcelain(projectPath)
	if err != nil {
		return nil, err
	}
	files := []diffFileEntry{}
	if statusOutput == "" {
		return files, nil
	}
	for _, line := range strings.Split(statusOutput, "\n") {
		statusCode, filePath, ok := parseStatusLine(line)
		if !ok {
			continue
		}
		files = append(files, diffFileEntry{Path: filePath, Status: mapGitStatus(statusCode)})
	}
	return files, nil
}

func getWorkingTreeDiff(projectPath string) ([]diffFileEntry, error) {
	// Get file list with status
	statusOutput, err := gitStatusPorcelain(projectPath)
	if err != nil {
		return nil, err
	}
	if statusOutput == "" {
		return []diffFileEntry{}, nil
	}

	// Get combined diff (staged + unstaged) against HEAD
	diffCmd := exec.Command("git", "diff", "HEAD")
	diffCmd.Dir = projectPath
	diffOut, err := diffCmd.Output()
	if err != nil {
		// If HEAD doesn't exist (new repo), try without HEAD
		diffCmd = exec.Command("git", "diff")
		diffCmd.Dir = projectPath
		diffOut, _ = diffCmd.Output()
	}

	// Parse per-file diffs
	diffMap := parseDiffPerFile(string(diffOut))

	// Parse status lines
	var files []diffFileEntry
	for _, line := range strings.Split(statusOutput, "\n") {
		statusCode, filePath, ok := parseStatusLine(line)
		if !ok {
			continue
		}

		// Map status codes to single letter
		displayStatus := mapGitStatus(statusCode)

		diff := diffMap[filePath]

		// For untracked/new files not in diffMap, generate diff
		if diff == "" && (statusCode == "??" || strings.Contains(statusCode, "A")) {
			untrackedDiff, err := generateNewFileDiff(projectPath, filePath)
			if err == nil {
				diff = untrackedDiff
			}
		}

		files = append(files, diffFileEntry{
			Path:   filePath,
			Status: displayStatus,
			Diff:   diff,
		})
	}

	return files, nil
}

func mapGitStatus(code string) string {
	switch {
	case code == "??":
		return "?"
	case code == "!!":
		return "!"
	case strings.Contains(code, "A"):
		return "A"
	case strings.Contains(code, "D"):
		return "D"
	case strings.Contains(code, "R"):
		return "R"
	case strings.Contains(code, "M"):
		return "M"
	default:
		return code
	}
}

func parseDiffPerFile(diffOutput string) map[string]string {
	result := make(map[string]string)
	if diffOutput == "" {
		return result
	}

	// Split by "diff --git" boundaries
	parts := strings.Split(diffOutput, "diff --git ")
	for _, part := range parts[1:] { // skip first empty element
		fullDiff := "diff --git " + part

		// Extract filename from "diff --git a/path b/path"
		firstLine := strings.SplitN(part, "\n", 2)[0]
		tokens := strings.Fields(firstLine)
		if len(tokens) >= 2 {
			filePath := strings.TrimPrefix(tokens[1], "b/")
			result[filePath] = strings.TrimRight(fullDiff, "\n")
		}
	}

	return result
}

func generateNewFileDiff(projectPath, filePath string) (string, error) {
	// git diff --no-index returns exit code 1 when files differ, which is expected.
	// Output() still returns stdout content even with non-zero exit code.
	cmd := exec.Command("git", "diff", "--no-index", "--", "/dev/null", filePath)
	cmd.Dir = projectPath
	out, _ := cmd.Output()
	if len(out) == 0 {
		return "", nil
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "sessionID")

	if _, err := s.sessions.Get(sessionID); err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	apiURL := fmt.Sprintf("http://localhost:%d", s.port)

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	mcpServer := mcp.NewServerForHTTP(sessionID, apiURL)
	if acceptsEventStream(r) && isMCPToolCall(body) {
		// Tool calls such as escalate and permission_prompt block until the
		// user answers. Claude Code aborts an HTTP MCP request when no
		// response headers arrive within 60s (unless the server entry has a
		// larger timeout, which CLI processes started with an older config
		// lack), so reply as SSE: headers now, keep-alives, result last.
		writeMCPEventStream(w, func() []byte {
			return mcpServer.HandleJSONRPCContext(r.Context(), body)
		}, mcpKeepAliveInterval)
		return
	}
	respBody := mcpServer.HandleJSONRPCContext(r.Context(), body)
	if respBody == nil {
		// Notification — no response needed
		w.WriteHeader(http.StatusNoContent)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(respBody); err != nil {
		slog.Error("failed to write MCP response", "error", err)
	}
}

func (s *Server) recordSessionAction(sessionID, actionType, detail string) {
	s.logger.Info("[action] "+actionType,
		"category", "action",
		"sessionId", sessionID,
		"detail", detail,
	)

	s.hub.Broadcast(Message{
		Type: "action_log",
		Data: map[string]interface{}{
			"sessionId":  sessionID,
			"actionType": actionType,
			"detail":     detail,
			"timestamp":  time.Now(),
		},
	})
}

func (s *Server) dismissTask(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	taskID := chi.URLParam(r, "taskId")
	if err := s.sessions.DismissTask(id, taskID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "dismissed"})
}

// listBackgroundTasks returns the persisted background-task list for the session.
func (s *Server) listBackgroundTasks(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	tasks, err := s.sessions.ListBackgroundTasks(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"tasks": tasks})
}

// handleWaitCancelled is called when the client waiting on an escalation or
// permission prompt went away. It returns the session to working when nothing
// else is pending (and it is still waiting_input), and tells the UI to close
// the dialog.
func (s *Server) handleWaitCancelled(sessionID, id, msgType string) {
	if s.escalations.GetBySession(sessionID) == nil && s.permissions.GetBySession(sessionID) == nil {
		if _, err := s.sessions.MarkWorkingIfWaitingInput(sessionID); err != nil {
			slog.Error("failed to reset session status after cancelled wait", "type", msgType, "error", err)
		}
	}
	s.hub.Broadcast(Message{
		Type: msgType,
		Data: map[string]interface{}{
			"id":        id,
			"sessionId": sessionID,
		},
	})
}
