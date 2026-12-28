package workspace

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

type Handler struct {
	pineconeTransport http.RoundTripper
	execution         ExecutionProvider
	service           service
	auth              *auth.Handler
}

func New(db auth.Database, authentication *auth.Handler) *Handler {
	h := &Handler{execution: spriteProvider{}, service: service{store: store{db: db}}, auth: authentication}
	authentication.Store.OnLogin = func(ctx context.Context, tx pgx.Tx, user auth.User) error {
		return h.service.firstLogin(ctx, tx, user.ID, user.Login)
	}
	authentication.OnWebhook = h.webhookEvent
	return h
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/", h.list)
	r.Post("/", h.create)
	r.Route("/{workspaceID}", func(r chi.Router) {
		r.Use(h.membershipMiddleware)
		r.Get("/", h.get)
		r.Patch("/", h.update)
		r.Delete("/", h.deleteWorkspace)
		r.Get("/members", h.members)
		r.Post("/members", h.addMember)
		r.Patch("/members/{userID}", h.changeRole)
		r.Delete("/members/{userID}", h.removeMember)
		r.Post("/transfer-ownership", h.transferOwnership)
		r.Get("/repositories", h.repositories)
		r.Post("/repositories", h.connectRepository)
		r.Delete("/repositories/{repositoryID}", h.disconnectRepository)
		r.Get("/repositories/{repositoryID}/analysis", h.analysis)
		r.Post("/repositories/{repositoryID}/analysis", h.analysis)
		r.Get("/mcp-policy", h.executionPolicy)
		r.Put("/mcp-policy", h.executionPolicy)
		r.Post("/investigations/{runID}/issues", h.publishIssue)
		r.Delete("/investigations/{runID}/issues", h.releaseIssue)
		r.Get("/incidents", h.incidents)
		r.Post("/incidents", h.editIncident)
		r.Get("/signals", h.signals)
		r.Post("/signals/{signalID}/investigate", h.startInvestigation)
		r.Get("/signals/{signalID}/investigations", h.investigations)
		r.Put("/signals/{signalID}/investigations", h.investigations)
		r.Post("/signals/{signalID}/investigations", h.investigations)
		r.Post("/sources/sentry/projects", h.sentryProjects)
		r.Post("/sources", h.createSource)
		r.Get("/sources/{sourceID}/mcp", h.managedMCP)
		r.Post("/sources/{sourceID}/mcp", h.managedMCP)
		r.Post("/sources/{sourceID}/incident-defaults", h.sourceDefaults)
		r.Delete("/sources/{sourceID}", h.deleteSource)
		r.Get("/audit-events", h.auditEvents)
	})
	return r
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var workspaceErr *Error
	if errors.As(err, &workspaceErr) {
		respond.Error(w, workspaceErr.Status, workspaceErr.Code)
		return
	}
	if errors.Is(err, github.ErrReauthorize) || errors.Is(err, github.ErrForbidden) || errors.Is(err, github.ErrUnavailable) {
		auth.WriteGitHubError(w, err)
		return
	}
	slog.Error("workspace request failed", "error", err)
	respond.Error(w, 503, "database_unavailable")
}

func validName(value string) bool {
	if value != strings.TrimSpace(value) || value == "" || utf8.RuneCountInString(value) > 80 {
		return false
	}
	return !strings.ContainsFunc(value, unicode.IsControl)
}

func validDescription(value string) bool {
	if value != strings.TrimSpace(value) || utf8.RuneCountInString(value) > 500 {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' })
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if respond.Decode(w, r, dst) != nil {
		respond.Error(w, 400, ErrInvalidRequest.Code)
		return false
	}
	return true
}

func require(m membership, p permission) error {
	if !roleCan(m.Role, p) {
		return ErrInsufficientRole
	}
	return nil
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.CurrentUser(r.Context())
	workspaces, active, err := h.service.list(r.Context(), user.ID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	var activeID any
	if active != "" {
		activeID = active
	}
	respond.JSON(w, 200, map[string]any{"workspaces": workspaces, "active_workspace_id": activeID})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Description = strings.TrimSpace(body.Description)
	if !validName(body.Name) {
		respond.Error(w, 400, ErrInvalidName.Code)
		return
	}
	if !validDescription(body.Description) {
		respond.Error(w, 400, ErrInvalidDescription.Code)
		return
	}
	user, _ := auth.CurrentUser(r.Context())
	created, err := h.service.create(r.Context(), user.ID, body.Name, body.Description)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 201, created)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permViewWorkspace); err != nil {
		h.writeError(w, err)
		return
	}
	result, err := detail(r.Context(), h.service.store.db, member.WorkspaceID, member.Role)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, result)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permUpdateSettings); err != nil {
		h.writeError(w, err)
		return
	}
	var body struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Name == nil && body.Description == nil {
		respond.Error(w, 400, ErrInvalidRequest.Code)
		return
	}
	if body.Name != nil {
		*body.Name = strings.TrimSpace(*body.Name)
		if !validName(*body.Name) {
			respond.Error(w, 400, ErrInvalidName.Code)
			return
		}
	}
	if body.Description != nil {
		*body.Description = strings.TrimSpace(*body.Description)
		if !validDescription(*body.Description) {
			respond.Error(w, 400, ErrInvalidDescription.Code)
			return
		}
	}
	result, err := h.service.update(r.Context(), member.WorkspaceID, member.UserID, body.Name, body.Description)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, result)
}

func (h *Handler) deleteWorkspace(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permDeleteWorkspace); err != nil {
		h.writeError(w, err)
		return
	}
	var body struct {
		ConfirmSlug string `json:"confirm_slug"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	result, err := detail(r.Context(), h.service.store.db, member.WorkspaceID, member.Role)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if body.ConfirmSlug != result.Slug {
		respond.Error(w, 400, ErrConfirmationMismatch.Code)
		return
	}
	if err := h.service.deleteWorkspace(r.Context(), member.WorkspaceID, member.UserID); err != nil {
		h.writeError(w, err)
		return
	}
	slog.Info("workspace deleted", "workspace", member.WorkspaceID)
	w.WriteHeader(http.StatusNoContent)
}

func pagination(w http.ResponseWriter, r *http.Request, fallback, maximum int) (int, bool) {
	limit, err := paginationLimit(r.URL.Query().Get("limit"), fallback, maximum)
	if err != nil {
		respond.Error(w, 400, ErrInvalidPagination.Code)
		return 0, false
	}
	return limit, true
}

func (h *Handler) members(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permViewMembers); err != nil {
		h.writeError(w, err)
		return
	}
	limit, ok := pagination(w, r, 50, 100)
	if !ok {
		return
	}
	result, next, err := h.service.members(r.Context(), member.WorkspaceID, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	var nextValue any
	if next != "" {
		nextValue = next
	}
	respond.JSON(w, 200, map[string]any{"members": result, "next_cursor": nextValue})
}

func (h *Handler) addMember(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	var body struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Role == "" {
		body.Role = "member"
	}
	if !usernamePattern.MatchString(body.Username) {
		respond.Error(w, 400, ErrInvalidUsername.Code)
		return
	}
	if body.Role == "owner" {
		respond.Error(w, 400, ErrInvalidRole.Code)
		return
	}
	if body.Role != "member" && body.Role != "admin" {
		respond.Error(w, 400, ErrInvalidRole.Code)
		return
	}
	if err := require(member, permAddMembers); err != nil || (body.Role == "admin" && !roleCan(member.Role, permManageAdmins)) {
		if err == nil {
			err = ErrInsufficientRole
		}
		h.writeError(w, err)
		return
	}
	token, err := h.auth.GitHubToken(r.Context(), member.UserID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	githubUser, err := h.auth.GitHub.UserByLogin(r.Context(), token, body.Username)
	if errors.Is(err, github.ErrNotFound) {
		h.writeError(w, ErrUserNotFound)
		return
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	result, err := h.service.addMember(r.Context(), member.WorkspaceID, member.UserID, githubUser, body.Role)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 201, result)
}

func validUserPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	userID := chi.URLParam(r, "userID")
	if !uuidPattern.MatchString(userID) {
		respond.Error(w, 404, ErrMemberNotFound.Code)
		return "", false
	}
	return userID, true
}

func (h *Handler) changeRole(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permChangeRoles); err != nil {
		h.writeError(w, err)
		return
	}
	targetID, ok := validUserPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Role != "admin" && body.Role != "member" {
		respond.Error(w, 400, ErrInvalidRole.Code)
		return
	}
	result, err := h.service.changeRole(r.Context(), member.WorkspaceID, member.UserID, targetID, body.Role)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, result)
}

func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	targetID, ok := validUserPath(w, r)
	if !ok {
		return
	}
	if err := h.service.removeMember(r.Context(), member.WorkspaceID, member.UserID, targetID); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) transferOwnership(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permTransferOwnership); err != nil {
		h.writeError(w, err)
		return
	}
	var body struct {
		UserID string `json:"user_id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if !uuidPattern.MatchString(body.UserID) {
		respond.Error(w, 400, ErrInvalidRequest.Code)
		return
	}
	if err := h.service.transferOwnership(r.Context(), member.WorkspaceID, member.UserID, body.UserID); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) repositories(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permViewRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	result, err := h.service.repositories(r.Context(), member.WorkspaceID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, map[string]any{"repositories": result})
}

func (h *Handler) connectRepository(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var body struct {
		RepositoryID   int64 `json:"repository_id"`
		InstallationID int64 `json:"installation_id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.RepositoryID <= 0 || body.InstallationID <= 0 {
		respond.Error(w, 400, ErrInvalidRequest.Code)
		return
	}
	token, err := h.auth.GitHubToken(r.Context(), member.UserID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	repositories, err := h.auth.GitHub.Repositories(r.Context(), token, body.InstallationID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	for _, repository := range repositories {
		if repository.ID != body.RepositoryID {
			continue
		}
		result, err := h.service.connectRepository(r.Context(), member.WorkspaceID, member.UserID, repository)
		if err != nil {
			h.writeError(w, err)
			return
		}
		respond.JSON(w, 200, result)
		return
	}
	h.writeError(w, ErrRepositoryInaccessible)
}

func (h *Handler) disconnectRepository(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	if err := require(member, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	repositoryID, err := strconv.ParseInt(chi.URLParam(r, "repositoryID"), 10, 64)
	if err != nil || repositoryID <= 0 {
		respond.Error(w, 404, ErrRepositoryNotFound.Code)
		return
	}
	if err := h.service.disconnectRepository(r.Context(), member.WorkspaceID, member.UserID, repositoryID); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) auditEvents(w http.ResponseWriter, r *http.Request) {
	member := currentMembership(r)
	auditPermission := permViewFullAudit
	if member.Role == "member" {
		auditPermission = permViewFilteredAudit
	}
	if err := require(member, auditPermission); err != nil {
		h.writeError(w, err)
		return
	}
	limit, ok := pagination(w, r, 20, 100)
	if !ok {
		return
	}
	result, next, err := h.service.auditEvents(r.Context(), member.WorkspaceID, member.Role, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	var nextValue any
	if next != "" {
		nextValue = next
	}
	respond.JSON(w, 200, map[string]any{"events": result, "next_cursor": nextValue})
}

func (h *Handler) SetActive(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.CurrentUser(r.Context())
	var body struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if !uuidPattern.MatchString(body.WorkspaceID) {
		respond.Error(w, 404, ErrWorkspaceNotFound.Code)
		return
	}
	if err := h.service.setActive(r.Context(), user.ID, body.WorkspaceID); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
