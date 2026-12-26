package workspace

import (
	"context"
	"errors"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type membershipKey struct{}

func (h *Handler) membershipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		workspaceID := chi.URLParam(r, "workspaceID")
		if !uuidPattern.MatchString(workspaceID) {
			respond.Error(w, 404, ErrWorkspaceNotFound.Code)
			return
		}
		user, _ := auth.CurrentUser(r.Context())
		var role string
		err := h.service.store.db.QueryRow(r.Context(), `SELECT wm.role FROM workspace_members wm JOIN users u ON u.id=wm.user_id WHERE wm.workspace_id=$1 AND wm.user_id=$2 AND u.status='active'`, workspaceID, user.ID).Scan(&role)
		if errors.Is(err, pgx.ErrNoRows) {
			respond.Error(w, 404, ErrWorkspaceNotFound.Code)
			return
		}
		if err != nil {
			h.writeError(w, err)
			return
		}
		ctx := context.WithValue(r.Context(), membershipKey{}, membership{WorkspaceID: workspaceID, UserID: user.ID, Role: role})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func currentMembership(r *http.Request) membership {
	return r.Context().Value(membershipKey{}).(membership)
}
