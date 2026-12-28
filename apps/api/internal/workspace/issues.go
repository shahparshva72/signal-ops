package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

type issueRequest struct {
	Provider    string `json:"provider"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Destination string `json:"destination"`
	Key         string `json:"key"`
	Approved    bool   `json:"approved"`
}

var repoName = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

func (in issueRequest) valid() bool {
	if !in.Approved || strings.TrimSpace(in.Title) == "" || strings.ContainsAny(in.Title, "\r\n") || len(in.Title) > 512 || strings.TrimSpace(in.Body) == "" || len(in.Body) > 12000 {
		return false
	}
	switch in.Provider {
	case "github":
		return repoName.MatchString(in.Destination) && in.Key == ""
	case "linear":
		return uuidPattern.MatchString(in.Destination) && strings.TrimSpace(in.Key) != "" && len(in.Key) <= 512 && !strings.ContainsAny(in.Key, "\r\n")
	}
	return false
}

type issueTarget struct {
	analysisJob
	subject, name string
}

func (h *Handler) publishIssue(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var input issueRequest
	if !decodeBody(w, r, &input) {
		return
	}
	run := chi.URLParam(r, "runID")
	if !uuidPattern.MatchString(run) || !input.valid() {
		respond.Error(w, 400, "issue_invalid")
		return
	}
	ctx := r.Context()
	db := h.service.store.db
	j := issueTarget{analysisJob: analysisJob{workspace: m.WorkspaceID, user: m.UserID, id: run}}
	err := db.QueryRow(ctx, `SELECT a.github_repository_id,a.installation_id,r.full_name,coalesce(i.incident_id,i.signal_id)::text
 FROM investigations i JOIN repository_analyses a ON a.id=i.analysis_id AND a.workspace_id=i.workspace_id
 JOIN workspace_repositories r ON r.workspace_id=i.workspace_id AND r.github_repository_id=a.github_repository_id
 WHERE i.workspace_id=$1 AND i.id=$2 AND i.requested_by=$3 AND i.status='completed'
 AND r.status='active' AND r.github_installation_id=a.installation_id`, j.workspace, run, j.user).Scan(&j.repo, &j.installation, &j.name, &j.subject)
	if errors.Is(err, pgx.ErrNoRows) {
		respond.Error(w, 404, "issue_missing")
		return
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	token, err := h.auth.GitHubToken(ctx, j.user)
	if err != nil {
		h.writeError(w, err)
		return
	}
	repos, err := h.auth.GitHub.Repositories(ctx, token, j.installation)
	if err != nil {
		h.writeError(w, err)
		return
	}
	allowed := false
	for _, repo := range repos {
		if repo.ID == j.repo && repo.FullName == j.name {
			allowed = true
		}
	}
	if !allowed || input.Provider == "github" && input.Destination != j.name {
		h.writeError(w, ErrRepositoryInaccessible)
		return
	}
	var link string
	args := []any{j.workspace, j.repo, j.subject, input.Provider, input.Destination}
	// Commit a unique reservation before network I/O. Never automatically retry
	// a create whose provider may have accepted it before disconnecting.
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		var valid bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM investigations i JOIN signals s ON s.id=i.signal_id AND s.workspace_id=i.workspace_id
 WHERE i.workspace_id=$1 AND i.id=$2 AND i.requested_by=$3 AND i.status='completed'
 AND coalesce(i.incident_id,i.signal_id)=$4 AND (i.incident_id IS NULL OR i.incident_id=s.incident_id))`, j.workspace, run, j.user, j.subject).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return &Error{409, "issue_missing"}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO issue_publications(workspace_id,repository_id,subject,provider,destination,requested_by,investigation_id)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, append(args, j.user, run)...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			err := tx.QueryRow(ctx, `SELECT coalesce(url,'') FROM issue_publications WHERE workspace_id=$1 AND repository_id=$2 AND subject=$3 AND provider=$4 AND destination=$5 AND requested_by=$6`, append(args, j.user)...).Scan(&link)
			if err != nil || link == "" {
				return &Error{409, "issue_reserved"}
			}
			return nil
		}
		return auditEvent(ctx, tx, j.workspace, j.user, "issue_requested", map[string]any{"provider": input.Provider, "run": run})
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	if link != "" {
		respond.JSON(w, 200, map[string]string{"url": link})
		return
	}
	link, rejected := input.create(ctx, h.auth.GitHub.HTTP, h.auth.GitHub.APIBase, token)
	if !rejected && link == "" {
		respond.Error(w, 502, "issue_uncertain")
		return
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = pgx.BeginFunc(cleanup, db, func(tx pgx.Tx) error {
		// Match admission lock order before touching the reservation and audit FKs.
		// Record the external outcome even if the manager lost access in flight.
		if _, err := tx.Exec(cleanup, "SELECT id FROM workspaces WHERE id=$1 FOR UPDATE", j.workspace); err != nil {
			return err
		}
		action := "issue_published"
		query := `UPDATE issue_publications SET url=$7 WHERE workspace_id=$1 AND repository_id=$2 AND subject=$3 AND provider=$4 AND destination=$5 AND investigation_id=$6`
		params := append(args, run)
		if rejected {
			action = "issue_rejected"
			query = `DELETE FROM issue_publications WHERE workspace_id=$1 AND repository_id=$2 AND subject=$3 AND provider=$4 AND destination=$5 AND investigation_id=$6`
		} else {
			params = append(params, link)
		}
		tag, err := tx.Exec(cleanup, query, params...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return auditEvent(cleanup, tx, j.workspace, j.user, action, map[string]any{"provider": input.Provider, "run": run})
	})
	if err != nil {
		respond.Error(w, 502, "issue_uncertain")
		return
	}
	if rejected {
		respond.Error(w, 422, "issue_rejected")
		return
	}
	respond.JSON(w, 201, map[string]string{"url": link})
}

func (in issueRequest) create(ctx context.Context, client *http.Client, base, token string) (string, bool) {
	endpoint := base + "/repos/" + in.Destination + "/issues"
	auth := "Bearer " + token
	body := map[string]any{"title": in.Title, "body": in.Body}
	if in.Provider == "linear" {
		endpoint = "https://api.linear.app/graphql"
		auth = in.Key
		body = map[string]any{"query": `mutation Create($input: IssueCreateInput!) { issueCreate(input: $input) { success issue { url } } }`, "variables": map[string]any{"input": map[string]string{"teamId": in.Destination, "title": in.Title, "description": in.Body}}}
	}
	data, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(data))
	if err != nil {
		return "", true
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 400, 401, 403, 404, 422, 429:
		return "", true
	}
	var result struct {
		Number int
		Errors []json.RawMessage
		Data   struct {
			IssueCreate struct {
				Success bool
				Issue   struct{ URL string }
			}
		}
	}
	if res.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result) != nil {
		return "", false
	}
	if in.Provider == "github" && res.StatusCode == 201 && result.Number > 0 {
		return fmt.Sprintf("https://github.com/%s/issues/%d", in.Destination, result.Number), false
	}
	if in.Provider == "linear" {
		issue := result.Data.IssueCreate
		u, err := url.Parse(issue.Issue.URL)
		if issue.Success && len(result.Errors) == 0 && err == nil && u.Scheme == "https" && u.Host == "linear.app" && u.User == nil && strings.Contains(u.Path, "/issue/") {
			return u.String(), false
		}
	}
	return "", false
}
